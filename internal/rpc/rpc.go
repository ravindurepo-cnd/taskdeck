// Package rpc serves taskdeck's board and actions to a face (such as the Orca panel) as JSON
// lines on stdin and stdout: requests {"id", "method", "params"}, responses {"id", "result"} or
// {"id", "error": {"message"}}, and pushed {"method": "board.changed", "params": BoardView}.
package rpc

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"sync"
	"time"

	"taskdeck/internal/app"
)

// Engine is what the protocol needs from taskdeck; NewEngine backs it with the app.
type Engine interface {
	Refresh(ctx context.Context) (app.Board, error)
	Now() time.Time
	OpenChat(ctx context.Context, taskID, chatID string) (string, error)
	OpenHome(ctx context.Context) (string, error)
	WalkHere(ctx context.Context, path string) (app.WalkOpened, error)
	OpenTask(ctx context.Context, taskID string) (string, error)
	MoveChat(ctx context.Context, taskID, chatID string) (string, error)
	OpenWalk(ctx context.Context, taskID, chatID string) (string, error)
	ToggleTaskNeed(ctx context.Context, taskID string) (string, error)
	NewChat(ctx context.Context, taskID, name string, sameWorktree bool, brief string) (string, error)
	RetireChat(ctx context.Context, taskID, chatID string) error
	RestoreChat(ctx context.Context, taskID, chatID string) error
	ToggleChatNeed(ctx context.Context, taskID, chatID string) error
	NewTask(ctx context.Context, request app.AddRequest) (string, error)
	UpdateTask(ctx context.Context, taskID, words string) (string, error)
	ParkTask(ctx context.Context, taskID, note string) (string, error)
	DoneTask(ctx context.Context, taskID string) (string, error)
	EditTask(ctx context.Context, taskID string, request app.EditRequest) (string, error)
	Handoff(ctx context.Context, taskID, chatID, brief string) (string, error)
	TaskCard(ctx context.Context, taskID string) (CardView, error)
	OpenAssistant(ctx context.Context) error
	ClearAssistant(ctx context.Context) error
}

type request struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type params struct {
	Task         string  `json:"task"`
	Chat         string  `json:"chat"`
	Name         string  `json:"name"`
	SameWorktree bool    `json:"sameWorktree"`
	Brief        string  `json:"brief"`
	Words        string  `json:"words"`
	Note         string  `json:"note"`
	Title        string  `json:"title"`
	Kind         string  `json:"kind"`
	Ticket       string  `json:"ticket"`
	Repo         string  `json:"repo"`
	Base         string  `json:"base"`
	Next         *string `json:"next"`
	Due          string  `json:"due"`
	Priority     int     `json:"priority"`
	Path         string  `json:"path"`
}

// Server answers one face over JSON lines and pushes it messages; see Serve.
type Server struct {
	engine     Engine
	output     io.Writer
	writeMutex sync.Mutex
	stateMutex sync.Mutex
	lastSent   string
}

// NewServer prepares a server that writes to output.
func NewServer(engine Engine, output io.Writer) *Server {
	return &Server{engine: engine, output: output}
}

// Push sends the face a message it did not ask for, such as {"method": "notify"}.
func (served *Server) Push(method string, params any) {
	served.write(map[string]any{"method": method, "params": params})
}

// Serve answers requests from input until it ends, refreshing the board every refreshEvery and
// on hint.refresh, and pushing board.changed whenever the board a face would draw changed.
func Serve(ctx context.Context, engine Engine, input io.Reader, output io.Writer, refreshEvery time.Duration) error {
	return NewServer(engine, output).Serve(ctx, input, refreshEvery)
}

// Serve answers requests from input until it ends; see the package-level Serve.
func (served *Server) Serve(ctx context.Context, input io.Reader, refreshEvery time.Duration) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go served.refreshLoop(ctx, refreshEvery)
	lines := bufio.NewScanner(input)
	lines.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for lines.Scan() {
		if len(lines.Bytes()) == 0 {
			continue
		}
		served.handle(ctx, append([]byte(nil), lines.Bytes()...))
	}
	return lines.Err()
}

func (served *Server) refreshLoop(ctx context.Context, every time.Duration) {
	served.refresh(ctx)
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			served.refresh(ctx)
		}
	}
}

// refresh loads the board and pushes it when it differs from the last one sent.
func (served *Server) refresh(ctx context.Context) (BoardView, error) {
	board, err := served.engine.Refresh(ctx)
	if err != nil {
		return BoardView{}, err
	}
	view := BoardViewOf(board, served.engine.Now())
	encoded, _ := json.Marshal(view)
	served.stateMutex.Lock()
	changed := string(encoded) != served.lastSent
	served.lastSent = string(encoded)
	served.stateMutex.Unlock()
	if changed {
		served.Push("board.changed", view)
	}
	return view, nil
}

func (served *Server) write(message any) {
	encoded, err := json.Marshal(message)
	if err != nil {
		return
	}
	served.writeMutex.Lock()
	defer served.writeMutex.Unlock()
	_, _ = served.output.Write(append(encoded, '\n'))
}

func (served *Server) handle(ctx context.Context, line []byte) {
	var incoming request
	if err := json.Unmarshal(line, &incoming); err != nil {
		served.write(map[string]any{"id": nil, "error": map[string]string{"message": "unreadable request: " + err.Error()}})
		return
	}
	var given params
	if len(incoming.Params) > 0 {
		if err := json.Unmarshal(incoming.Params, &given); err != nil {
			served.reply(incoming.ID, nil, err)
			return
		}
	}
	result, err := served.dispatch(ctx, incoming.Method, given)
	served.reply(incoming.ID, result, err)
}

func (served *Server) reply(id json.RawMessage, result any, err error) {
	if err != nil {
		served.write(map[string]any{"id": id, "error": map[string]string{"message": err.Error()}})
		return
	}
	if result == nil {
		result = map[string]any{}
	}
	served.write(map[string]any{"id": id, "result": result})
}

func messageResult(message string, err error) (any, error) {
	return map[string]string{"message": message}, err
}

func (served *Server) dispatch(ctx context.Context, method string, given params) (any, error) {
	engine := served.engine
	switch method {
	case "board.get", "hint.refresh":
		view, err := served.refresh(ctx)
		if method == "hint.refresh" {
			return nil, err
		}
		return view, err
	case "task.get":
		return engine.TaskCard(ctx, given.Task)
	case "chat.open":
		return messageResult(engine.OpenChat(ctx, given.Task, given.Chat))
	case "task.open":
		return messageResult(engine.OpenTask(ctx, given.Task))
	case "chat.move":
		return messageResult(engine.MoveChat(ctx, given.Task, given.Chat))
	case "walk.open":
		return messageResult(engine.OpenWalk(ctx, given.Task, given.Chat))
	case "home.open":
		handle, err := engine.OpenHome(ctx)
		return map[string]string{"terminal": handle}, err
	case "walk.here":
		opened, err := engine.WalkHere(ctx, given.Path)
		return map[string]string{"message": opened.Message, "terminal": opened.Terminal}, err
	case "task.toggleNeed":
		return messageResult(engine.ToggleTaskNeed(ctx, given.Task))
	case "chat.new":
		return messageResult(engine.NewChat(ctx, given.Task, given.Name, given.SameWorktree, given.Brief))
	case "chat.retire":
		return nil, engine.RetireChat(ctx, given.Task, given.Chat)
	case "chat.restore":
		return nil, engine.RestoreChat(ctx, given.Task, given.Chat)
	case "chat.toggleNeed":
		return nil, engine.ToggleChatNeed(ctx, given.Task, given.Chat)
	case "task.new":
		return messageResult(engine.NewTask(ctx, app.AddRequest{Title: given.Title, Kind: given.Kind, TicketKey: given.Ticket,
			Repo: given.Repo, Base: given.Base, Brief: given.Brief}))
	case "task.update":
		return messageResult(engine.UpdateTask(ctx, given.Task, given.Words))
	case "task.park":
		return messageResult(engine.ParkTask(ctx, given.Task, given.Note))
	case "task.done":
		return messageResult(engine.DoneTask(ctx, given.Task))
	case "task.edit":
		request := app.EditRequest{NextAction: given.Next, Priority: given.Priority, ClearDue: given.Due == "none"}
		if given.Title != "" {
			request.Title = &given.Title
		}
		if given.Due != "" && given.Due != "none" {
			due, err := app.ParseWakeTime(given.Due, engine.Now())
			if err != nil {
				return nil, err
			}
			request.Due = &due
		}
		return messageResult(engine.EditTask(ctx, given.Task, request))
	case "handoff":
		return messageResult(engine.Handoff(ctx, given.Task, given.Chat, given.Brief))
	case "assistant.open":
		return nil, engine.OpenAssistant(ctx)
	case "assistant.clear":
		return nil, engine.ClearAssistant(ctx)
	}
	return nil, &unknownMethod{method: method}
}

type unknownMethod struct{ method string }

func (err *unknownMethod) Error() string { return "unknown method " + err.method }
