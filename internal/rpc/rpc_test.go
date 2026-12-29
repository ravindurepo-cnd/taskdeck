package rpc

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"taskdeck/internal/app"
	"taskdeck/internal/store"
)

var now = time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)

// fakeEngine answers with a fixed board and records what it was asked to do.
type fakeEngine struct {
	mutex     sync.Mutex
	board     app.Board
	refreshes int
	opened    [][2]string
	calls     []string
}

func (engine *fakeEngine) Refresh(context.Context) (app.Board, error) {
	engine.mutex.Lock()
	defer engine.mutex.Unlock()
	engine.refreshes++
	return engine.board, nil
}

func (engine *fakeEngine) setBoard(board app.Board) {
	engine.mutex.Lock()
	defer engine.mutex.Unlock()
	engine.board = board
}

func (engine *fakeEngine) refreshCount() int {
	engine.mutex.Lock()
	defer engine.mutex.Unlock()
	return engine.refreshes
}

func (engine *fakeEngine) Now() time.Time { return now }
func (engine *fakeEngine) OpenChat(_ context.Context, taskID, chatID string) (string, error) {
	engine.mutex.Lock()
	defer engine.mutex.Unlock()
	engine.opened = append(engine.opened, [2]string{taskID, chatID})
	return "opened", nil
}
func (engine *fakeEngine) NewChat(context.Context, string, string, bool, string) (string, error) {
	return "", nil
}
func (engine *fakeEngine) RetireChat(context.Context, string, string) error           { return nil }
func (engine *fakeEngine) RestoreChat(context.Context, string, string) error          { return nil }
func (engine *fakeEngine) ToggleChatNeed(context.Context, string, string) error       { return nil }
func (engine *fakeEngine) NewTask(context.Context, app.AddRequest) (string, error)    { return "", nil }
func (engine *fakeEngine) UpdateTask(context.Context, string, string) (string, error) { return "", nil }
func (engine *fakeEngine) ParkTask(context.Context, string, string) (string, error)   { return "", nil }
func (engine *fakeEngine) DoneTask(context.Context, string) (string, error)           { return "", nil }
func (engine *fakeEngine) EditTask(context.Context, string, app.EditRequest) (string, error) {
	return "", nil
}
func (engine *fakeEngine) Handoff(context.Context, string, string, string) (string, error) {
	return "", nil
}
func (engine *fakeEngine) TaskCard(context.Context, string) (CardView, error) { return CardView{}, nil }
func (engine *fakeEngine) OpenAssistant(context.Context) error                { return nil }
func (engine *fakeEngine) OpenTask(_ context.Context, taskID string) (string, error) {
	engine.record("task.open", taskID, "")
	return "opened", nil
}
func (engine *fakeEngine) OpenHome(context.Context) (string, error) {
	engine.record("home.open", "", "")
	return "term_home", nil
}

func (engine *fakeEngine) WalkHere(_ context.Context, path string) (app.WalkOpened, error) {
	engine.record("walk.here", path, "")
	return app.WalkOpened{Message: "walking through Track 860", Terminal: "term_walk"}, nil
}

func (engine *fakeEngine) OpenWalk(_ context.Context, taskID, chatID string) (string, error) {
	engine.record("walk.open", taskID, chatID)
	return "walking through", nil
}

func (engine *fakeEngine) MoveChat(_ context.Context, taskID, chatID string) (string, error) {
	engine.record("chat.move", taskID, chatID)
	return "moved", nil
}
func (engine *fakeEngine) ToggleTaskNeed(_ context.Context, taskID string) (string, error) {
	engine.record("task.toggleNeed", taskID, "")
	return "toggled", nil
}

func (engine *fakeEngine) record(method, taskID, chatID string) {
	engine.mutex.Lock()
	defer engine.mutex.Unlock()
	engine.calls = append(engine.calls, method+" "+taskID+" "+chatID)
}
func (engine *fakeEngine) ClearAssistant(context.Context) error { return nil }

func boardWithChatRows() app.Board {
	task := store.Task{ID: "t1", Title: "Delivery day", Kind: store.KindCode, NextAction: "Release the hold"}
	chats := []store.Chat{
		{ID: "c1", Name: "main", Main: true},
		{ID: "c2", Name: "api fix", NeedsMe: true, NextAction: "Run the one-off"},
		{ID: "c3", Name: "backfill", State: store.ChatBlocked, StatusLine: "asks about UAT"},
	}
	return app.Board{Sections: []store.Section{
		{Group: store.GroupNeedsYou, Tasks: []store.RankedTask{{Task: task, Group: store.GroupNeedsYou, Reason: "2 of 3 chats need you",
			Chats: chats, ChatRows: []store.RankedChat{{Chat: chats[2], Reason: "asks you"}, {Chat: chats[1], Reason: "your move"}}}}},
		{Group: store.GroupInProgress}, {Group: store.GroupParked},
	}}
}

// serve runs Serve over pipes and returns a way to send a line and read the next output line.
func serve(t *testing.T, engine Engine, refreshEvery time.Duration) (func(string), func() map[string]any, func()) {
	t.Helper()
	inputReader, inputWriter := io.Pipe()
	outputReader, outputWriter := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		_ = Serve(ctx, engine, inputReader, outputWriter, refreshEvery)
		_ = outputWriter.Close()
	}()
	lines := bufio.NewScanner(outputReader)
	lines.Buffer(make([]byte, 1024*1024), 4*1024*1024)
	send := func(line string) { _, _ = inputWriter.Write([]byte(line + "\n")) }
	next := func() map[string]any {
		if !lines.Scan() {
			t.Fatal("no more output")
		}
		var message map[string]any
		if err := json.Unmarshal(lines.Bytes(), &message); err != nil {
			t.Fatalf("output %q: %v", lines.Text(), err)
		}
		return message
	}
	stop := func() { cancel(); _ = inputWriter.Close() }
	return send, next, stop
}

// nextResponse skips pushed notifications until the response with id arrives.
func nextResponse(next func() map[string]any, id float64) map[string]any {
	for {
		message := next()
		if message["id"] == id {
			return message
		}
	}
}

func TestBoardGetReturnsRowsWithNumbers(t *testing.T) {
	engine := &fakeEngine{board: boardWithChatRows()}
	send, next, stop := serve(t, engine, time.Hour)
	defer stop()
	send(`{"id":1,"method":"board.get"}`)
	response := nextResponse(next, 1)
	encoded, _ := json.Marshal(response["result"])
	var view BoardView
	_ = json.Unmarshal(encoded, &view)
	if view.NeedsYou != 1 || len(view.Sections) != 1 || len(view.Sections[0].Rows) != 3 {
		t.Fatalf("view = %+v", view)
	}
	rows := view.Sections[0].Rows
	if rows[0].Kind != "task" || rows[0].Number != 1 || rows[0].Title != "Delivery day" || rows[0].Reason != "2 of 3 chats need you" ||
		rows[1].Kind != "chat" || rows[1].Number != 2 || rows[1].ChatID != "c3" || rows[1].Title != "backfill" || rows[1].Hint != "asks about UAT" ||
		rows[2].Number != 3 || rows[2].ChatID != "c2" || rows[2].Hint != "Run the one-off" || rows[2].TaskID != "t1" {
		t.Errorf("rows = %+v", rows)
	}
}

func TestUnknownMethodIsAnError(t *testing.T) {
	send, next, stop := serve(t, &fakeEngine{board: boardWithChatRows()}, time.Hour)
	defer stop()
	send(`{"id":1,"method":"nope"}`)
	response := nextResponse(next, 1)
	failure, _ := response["error"].(map[string]any)
	if failure["message"] != "unknown method nope" {
		t.Errorf("response = %+v", response)
	}
}

func TestBoardChangedIsPushedOnlyOnChange(t *testing.T) {
	engine := &fakeEngine{board: boardWithChatRows()}
	send, next, stop := serve(t, engine, 20*time.Millisecond)
	defer stop()
	first := next()
	if first["method"] != "board.changed" {
		t.Fatalf("first message = %+v", first)
	}
	for engine.refreshCount() < 3 {
		time.Sleep(10 * time.Millisecond)
	}
	send(`{"id":7,"method":"board.get"}`)
	if response := next(); response["id"] != float64(7) {
		t.Errorf("an unchanged board was pushed again: %+v", response)
	}
	changed := boardWithChatRows()
	changed.Sections[0].Tasks[0].Reason = "3 of 3 chats need you"
	engine.setBoard(changed)
	if pushed := next(); pushed["method"] != "board.changed" {
		t.Errorf("a changed board was not pushed: %+v", pushed)
	}
}

func TestHintRefreshRefreshesAtOnce(t *testing.T) {
	engine := &fakeEngine{board: boardWithChatRows()}
	send, next, stop := serve(t, engine, time.Hour)
	defer stop()
	_ = next()
	before := engine.refreshCount()
	send(`{"id":2,"method":"hint.refresh"}`)
	_ = nextResponse(next, 2)
	if engine.refreshCount() <= before {
		t.Errorf("hint.refresh did not refresh: %d -> %d", before, engine.refreshCount())
	}
}

func TestChatOpenCallsTheEngine(t *testing.T) {
	engine := &fakeEngine{board: boardWithChatRows()}
	send, next, stop := serve(t, engine, time.Hour)
	defer stop()
	send(`{"id":3,"method":"chat.open","params":{"task":"t","chat":"c2"}}`)
	response := nextResponse(next, 3)
	if response["error"] != nil || len(engine.opened) != 1 || engine.opened[0] != [2]string{"t", "c2"} {
		t.Errorf("response = %+v, opened = %v", response, engine.opened)
	}
	if !strings.Contains(string(mustJSON(response["result"])), "opened") {
		t.Errorf("result = %+v", response["result"])
	}
}

func mustJSON(value any) []byte {
	data, _ := json.Marshal(value)
	return data
}

func TestServerPushesNotify(t *testing.T) {
	var output strings.Builder
	server := NewServer(&fakeEngine{board: boardWithChatRows()}, &output)
	server.Push("notify", map[string]string{"title": "Track 860: your move", "body": "Release the hold"})
	if got := strings.TrimSpace(output.String()); got != `{"method":"notify","params":{"body":"Release the hold","title":"Track 860: your move"}}` {
		t.Errorf("output = %s", got)
	}
}

func TestNewMethodsReachTheEngine(t *testing.T) {
	engine := &fakeEngine{board: boardWithChatRows()}
	send, next, stop := serve(t, engine, time.Hour)
	defer stop()
	send(`{"id":1,"method":"task.open","params":{"task":"t1"}}`)
	_ = nextResponse(next, 1)
	send(`{"id":2,"method":"chat.move","params":{"task":"t1","chat":"c2"}}`)
	_ = nextResponse(next, 2)
	send(`{"id":3,"method":"task.toggleNeed","params":{"task":"t1"}}`)
	_ = nextResponse(next, 3)
	engine.mutex.Lock()
	defer engine.mutex.Unlock()
	want := []string{"task.open t1 ", "chat.move t1 c2", "task.toggleNeed t1 "}
	if strings.Join(engine.calls, "|") != strings.Join(want, "|") {
		t.Errorf("calls = %q", engine.calls)
	}
}

func TestHomeOpenAndWalkHereReachTheEngine(t *testing.T) {
	engine := &fakeEngine{board: boardWithChatRows()}
	send, next, stop := serve(t, engine, time.Hour)
	defer stop()
	send(`{"id":1,"method":"home.open","params":{}}`)
	if response := nextResponse(next, 1); fmt.Sprint(response["result"]) != "map[terminal:term_home]" {
		t.Errorf("home.open = %v", response)
	}
	send(`{"id":2,"method":"walk.here","params":{"path":"/w/track"}}`)
	if response := nextResponse(next, 2); fmt.Sprint(response["result"]) != "map[message:walking through Track 860 terminal:term_walk]" {
		t.Errorf("walk.here = %v", response)
	}
	engine.mutex.Lock()
	defer engine.mutex.Unlock()
	if strings.Join(engine.calls, "|") != "home.open  |walk.here /w/track " {
		t.Errorf("calls = %q", engine.calls)
	}
}

func TestWalkOpenReachesTheEngine(t *testing.T) {
	engine := &fakeEngine{board: boardWithChatRows()}
	send, next, stop := serve(t, engine, time.Hour)
	defer stop()
	send(`{"id":1,"method":"walk.open","params":{"task":"t1","chat":"c2"}}`)
	if response := nextResponse(next, 1); !strings.Contains(fmt.Sprint(response["result"]), "walking through") {
		t.Errorf("response = %v", response)
	}
	engine.mutex.Lock()
	defer engine.mutex.Unlock()
	if strings.Join(engine.calls, "|") != "walk.open t1 c2" {
		t.Errorf("calls = %q", engine.calls)
	}
}

func TestCardChatsSayWhereTheyRun(t *testing.T) {
	if view := chatViewOf(store.Chat{ID: "c1", Surface: store.SurfaceOrca}, now); view.Surface != "orca" {
		t.Errorf("view = %+v", view)
	}
	if view := chatViewOf(store.Chat{ID: "c2"}, now); view.Surface != "tmux" {
		t.Errorf("view = %+v", view)
	}
}
