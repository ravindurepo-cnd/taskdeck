// Package tui is taskdeck's home screen, built on bubbletea.
package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"taskdeck/internal/app"
	"taskdeck/internal/store"
)

const refreshInterval = 30 * time.Second

const headerLine = "taskdeck   j/k move  enter resume  p park  a add  / search  d done  q quit"

type inputMode int

const (
	modeList inputMode = iota
	modePark
	modeAddKind
	modeAddTitle
	modeAddTicket
	modeAddNextAction
	modeAddRepo
	modeAddStart
	modeFilter
	modeConfirmDone
)

// Model is the home screen's state.
type Model struct {
	application *app.App
	board       app.Board
	rows        []store.RankedTask
	cursor      int
	selectedID  string
	width       int
	height      int
	message     string
	mode        inputMode
	editor      lineEditor
	choiceLabel string
	targetID    string
	draft       app.AddRequest
	filter      string
	exitMessage string
}

// ExitMessage is what to print after the home screen closes, such as the tmux command to
// run when a task was resumed from outside tmux.
func (model Model) ExitMessage() string {
	return model.exitMessage
}

// New builds the home screen for an opened app.
func New(application *app.App) Model {
	return Model{application: application}
}

type boardLoadedMessage struct {
	board app.Board
	err   error
}

type refreshTickMessage struct{}

// operationFinishedMessage reports a finished flow; selectID moves the cursor to a task, and
// quit closes the home screen and prints text.
type operationFinishedMessage struct {
	text     string
	selectID string
	quit     bool
	err      error
}

// runOperation runs a flow off the UI goroutine and reports its outcome on the message line.
func runOperation(operation func() (operationFinishedMessage, error)) tea.Cmd {
	return func() tea.Msg {
		finished, err := operation()
		finished.err = err
		return finished
	}
}

// Init syncs and loads the board and starts the refresh timer.
func (model Model) Init() tea.Cmd {
	return tea.Batch(model.syncAndLoadBoard(), scheduleRefresh())
}

// loadBoard re-reads the task folders, after a key that changed state.
func (model Model) loadBoard() tea.Cmd {
	application := model.application
	return func() tea.Msg {
		board, err := application.LoadBoard()
		return boardLoadedMessage{board: board, err: err}
	}
}

// syncAndLoadBoard also refreshes status lines from linked sessions, on start, every
// refresh and on r.
func (model Model) syncAndLoadBoard() tea.Cmd {
	application := model.application
	return func() tea.Msg {
		board, err := application.SyncAndLoadBoard()
		return boardLoadedMessage{board: board, err: err}
	}
}

func scheduleRefresh() tea.Cmd {
	return tea.Tick(refreshInterval, func(time.Time) tea.Msg { return refreshTickMessage{} })
}

// Update handles keys, window size changes, refresh ticks and finished background work.
func (model Model) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	switch message := message.(type) {
	case tea.WindowSizeMsg:
		model.width, model.height = message.Width, message.Height
		return model, nil
	case boardLoadedMessage:
		if message.err != nil {
			model.message = "error: " + message.err.Error()
			return model, nil
		}
		model.board = message.board
		model.rebuildRows()
		return model, nil
	case refreshTickMessage:
		return model, tea.Batch(model.syncAndLoadBoard(), scheduleRefresh())
	case operationFinishedMessage:
		model.message = message.text
		if message.err != nil {
			model.message = "error: " + message.err.Error()
		}
		if message.selectID != "" {
			model.selectedID = message.selectID
		}
		if message.quit && message.err == nil {
			model.exitMessage = message.text
			return model, tea.Quit
		}
		return model, model.loadBoard()
	case tea.KeyMsg:
		if model.mode != modeList {
			return model.handlePromptKey(message)
		}
		return model.handleListKey(message)
	}
	return model, nil
}

func (model Model) handleListKey(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "ctrl+c":
		return model, tea.Quit
	case "q":
		if model.application.Tmux.Inside() {
			model.message = "left taskdeck; agents keep running. Run taskdeck to come back."
			return model, model.detach()
		}
		return model, tea.Quit
	case "j", "down":
		model.moveCursor(1)
	case "k", "up":
		model.moveCursor(-1)
	case "r":
		model.message = "refreshing…"
		return model, model.syncAndLoadBoard()
	case "/":
		model.openPromptWithValue(modeFilter, "", "search: ", model.filter)
	case "esc":
		if model.filter != "" {
			model.filter = ""
			model.rebuildRows()
		}
	case "d":
		if task, ok := model.selected(); ok {
			model.targetID = task.ID
			model.openChoice(modeConfirmDone, "done: archive \""+task.Title+"\"? [y]es / [n]o")
		}
	case "n":
		if task, ok := model.selected(); ok {
			return model, model.toggleNeedsMe(task.ID)
		}
	case "p":
		if task, ok := model.selected(); ok {
			model.openPrompt(modePark, task.ID, app.ParkPromptLabel)
		}
	case "a":
		model.draft = app.AddRequest{}
		model.openChoice(modeAddKind, addKindLabel)
	case "enter":
		if task, ok := model.selected(); ok {
			model.message = "opening " + task.Title + "…"
			return model, model.resume(task.ID)
		}
	}
	return model, nil
}

// detach leaves the workspace without stopping the home screen or any agent.
func (model Model) detach() tea.Cmd {
	client := model.application.Tmux
	return func() tea.Msg {
		_ = client.DetachClients(context.Background())
		return nil
	}
}

func (model *Model) moveCursor(step int) {
	if len(model.rows) == 0 {
		return
	}
	model.cursor = (model.cursor + step + len(model.rows)) % len(model.rows)
	model.selectedID = model.rows[model.cursor].Task.ID
}

// rebuildRows flattens the visible sections into selectable rows, keeping the cursor on the
// same task across refreshes when it is still there.
func (model *Model) rebuildRows() {
	model.rows = nil
	for _, section := range model.visibleSections() {
		model.rows = append(model.rows, section.Tasks...)
	}
	model.cursor = 0
	for index, ranked := range model.rows {
		if ranked.Task.ID == model.selectedID {
			model.cursor = index
		}
	}
	if len(model.rows) > 0 {
		model.selectedID = model.rows[model.cursor].Task.ID
	}
}

func (model Model) visibleSections() []store.Section {
	return store.Filter(model.board.Sections, model.filter)
}

func (model Model) selected() (store.Task, bool) {
	if len(model.rows) == 0 {
		return store.Task{}, false
	}
	return model.rows[model.cursor].Task, true
}

// View renders the header, the grouped list, the BROKEN section, the selected task's
// details and the message line. The list scrolls to keep the cursor visible.
func (model Model) View() string {
	listLines, cursorLine := model.listLines()
	footer := model.footerLines()
	available := len(listLines)
	if model.height > 0 {
		available = model.height - 2 - len(footer)
	}
	listLines = scrollWindow(listLines, cursorLine, available)
	var builder strings.Builder
	builder.WriteString(headerLine + "\n")
	if model.filter != "" {
		builder.WriteString("search: " + model.filter + "   (esc clears)")
	}
	builder.WriteString("\n")
	for _, line := range listLines {
		builder.WriteString(model.clip(line) + "\n")
	}
	for _, line := range footer {
		builder.WriteString(model.clip(line) + "\n")
	}
	return builder.String()
}

func (model Model) listLines() ([]string, int) {
	var lines []string
	cursorLine := 0
	rowIndex := 0
	for _, section := range model.visibleSections() {
		if len(section.Tasks) == 0 {
			continue
		}
		lines = append(lines, section.Group.Title())
		for _, ranked := range section.Tasks {
			marker := "  "
			if rowIndex == model.cursor {
				marker = "> "
				cursorLine = len(lines)
			}
			lines = append(lines, marker+FormatRow(ranked, model.board.Notes[ranked.Task.ID]))
			rowIndex++
		}
	}
	if len(model.rows) == 0 && model.filter != "" {
		lines = append(lines, "no tasks match the search")
	} else if len(model.rows) == 0 {
		lines = append(lines, "no open tasks: press a to add one")
	}
	if brokenLines := FormatBrokenLines(model.board); len(brokenLines) > 0 {
		lines = append(lines, "BROKEN")
		for _, line := range brokenLines {
			lines = append(lines, "  "+line)
		}
	}
	return lines, cursorLine
}

func (model Model) footerLines() []string {
	lines := []string{""}
	if task, ok := model.selected(); ok {
		due := "-"
		if task.Due != nil {
			due = task.Due.Format("01/02/06 15:04")
		}
		lines = append(lines,
			"status: "+valueOrDash(task.StatusLine),
			"next:   "+valueOrDash(task.NextAction),
			fmt.Sprintf("due:    %s   priority: %d", due, task.Priority),
			fmt.Sprintf("id:     %s   kind: %s   dir: %s", task.ID, task.Kind,
				valueOrDash(task.WorkDir())))
	}
	lines = append(lines, model.message)
	if model.mode != modeList {
		lines = append(lines, model.promptLine())
	}
	return lines
}

func scrollWindow(lines []string, cursorLine, available int) []string {
	if available <= 0 || len(lines) <= available {
		return lines
	}
	start := cursorLine - available/2
	if start < 0 {
		start = 0
	}
	if start+available > len(lines) {
		start = len(lines) - available
	}
	return lines[start : start+available]
}

func (model Model) clip(line string) string {
	if model.width <= 0 {
		return line
	}
	return truncateRaw(line, model.width)
}

func truncateRaw(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit])
}

func valueOrDash(value string) string {
	if value == "" {
		return "-"
	}
	return value
}
