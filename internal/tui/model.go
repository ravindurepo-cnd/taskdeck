// Package tui is taskdeck's home screen, built on bubbletea and lipgloss. Every action has a
// key and a clickable button.
package tui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	zone "github.com/lrstanley/bubblezone"

	"taskdeck/internal/app"
	"taskdeck/internal/store"
	"taskdeck/internal/timeutil"
)

// refreshInterval is how often the home screen syncs sessions; unchanged transcripts are
// not re-read, so it can be short enough for timely notifications.
const refreshInterval = 5 * time.Second

const doubleClickWindow = 400 * time.Millisecond

const recentActivityCount = 3

// Model is the home screen's state.
type Model struct {
	application    *app.App
	zones          *zone.Manager
	board          app.Board
	rows           []homeRow
	chatBusy       bool
	showRetired    bool
	cursor         int
	selectedID     string
	activity       []app.Activity
	width          int
	height         int
	message        string
	messageIsError bool
	form           *form
	search         lineEditor
	searching      bool
	filter         string
	lastClickID    string
	lastClickAt    time.Time
	hoverID        string
	assistantOpen  bool
	exitMessage    string
}

// New builds the home screen and loads the board straight away, so keys pressed before the
// first refresh land on real rows.
func New(application *app.App) Model {
	model := Model{application: application, zones: zone.New(), width: 100, height: 30}
	if board, err := application.LoadBoard(); err == nil {
		model.board = board
		model.rebuildRows()
	}
	return model
}

// ExitMessage is what to print after the home screen closes, such as the tmux command to
// run when a task was resumed from outside the workspace.
func (model Model) ExitMessage() string {
	return model.exitMessage
}

type boardLoadedMessage struct {
	board app.Board
	err   error
}

type refreshTickMessage struct{}

// chatsListedMessage carries the chats that can be linked to a task.
type chatsListedMessage struct {
	taskID  string
	choices []app.ChatChoice
	err     error
}

// worktreesScannedMessage carries the worktrees of repo that can be imported.
type worktreesScannedMessage struct {
	repo       string
	candidates []app.AdoptCandidate
	err        error
}

// operationFinishedMessage reports a finished flow; selectID moves the cursor to a task, quit
// closes the home screen and prints text, and assistant reports the assistant pane's state.
type operationFinishedMessage struct {
	text      string
	selectID  string
	quit      bool
	assistant *bool
	err       error
	// followUp is a question to ask once the operation is done.
	followUp *form
}

// orcaChecklistMessage carries Orca's worktrees no task holds, to sort in the checklist;
// fromKey says the person pressed o, so an empty list is worth a word.
type orcaChecklistMessage struct {
	worktrees []app.OrcaWorktree
	unsaved   map[string]string
	fromKey   bool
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
	return tea.Batch(model.syncAndLoadBoard(), scheduleRefresh(), model.firstOrcaChecklist())
}

// firstOrcaChecklist shows the checklist of Orca's worktrees the first time the home runs in Orca.
func (model Model) firstOrcaChecklist() tea.Cmd {
	application := model.application
	return func() tea.Msg {
		if !application.OrcaChecklistNeeded(context.Background()) {
			return nil
		}
		return listOrcaWorktrees(application, false)
	}
}

// openOrcaChecklist lists Orca's worktrees no task holds, for o.
func (model Model) openOrcaChecklist() tea.Cmd {
	application := model.application
	return func() tea.Msg { return listOrcaWorktrees(application, true) }
}

func listOrcaWorktrees(application *app.App, fromKey bool) tea.Msg {
	worktrees, err := application.UnlinkedWorktrees(context.Background())
	if err != nil {
		return operationFinishedMessage{err: err}
	}
	unsaved := map[string]string{}
	for _, worktree := range worktrees {
		unsaved[worktree.Path] = application.UnsavedWork(context.Background(), worktree.Path)
	}
	return orcaChecklistMessage{worktrees: worktrees, unsaved: unsaved, fromKey: fromKey}
}

// loadBoard re-reads the task folders, after something changed state.
func (model Model) loadBoard() tea.Cmd {
	application := model.application
	return func() tea.Msg {
		board, err := application.LoadBoard()
		return boardLoadedMessage{board: board, err: err}
	}
}

// syncAndLoadBoard also refreshes status lines from linked sessions, sends notifications
// and updates the status bar's count.
func (model Model) syncAndLoadBoard() tea.Cmd {
	application := model.application
	return func() tea.Msg {
		board, err := application.RefreshHome(context.Background())
		return boardLoadedMessage{board: board, err: err}
	}
}

func scheduleRefresh() tea.Cmd {
	return tea.Tick(refreshInterval, func(time.Time) tea.Msg { return refreshTickMessage{} })
}

// Update handles keys, clicks, window size changes, refresh ticks and finished flows.
func (model Model) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	switch message := message.(type) {
	case tea.WindowSizeMsg:
		model.width, model.height = message.Width, message.Height
		return model, nil
	case boardLoadedMessage:
		if message.err != nil {
			model.setError(message.err)
			return model, nil
		}
		model.board = message.board
		model.assistantOpen = message.board.AssistantOpen
		model.rebuildRows()
		return model, nil
	case refreshTickMessage:
		return model, tea.Batch(model.syncAndLoadBoard(), scheduleRefresh())
	case operationFinishedMessage:
		return model.finishOperation(message)
	case orcaChecklistMessage:
		switch {
		case len(message.worktrees) > 0 && model.form == nil:
			model.form = checklistForm(message.worktrees, message.unsaved)
		case message.fromKey && len(message.worktrees) == 0:
			model.message = "every Orca worktree is in taskdeck"
		}
		return model, nil
	case worktreesScannedMessage:
		model.showScannedWorktrees(message)
		return model, nil
	case chatsListedMessage:
		model.showLinkableChats(message)
		return model, nil
	case tea.MouseMsg:
		return model.handleMouse(message)
	case tea.KeyMsg:
		model.message = ""
		switch {
		case model.form != nil:
			return model.handleFormKey(message)
		case model.searching:
			return model.handleSearchKey(message)
		}
		return model.handleListKey(message)
	}
	return model, nil
}

func (model Model) finishOperation(message operationFinishedMessage) (tea.Model, tea.Cmd) {
	model.chatBusy = false
	if message.err != nil {
		model.setError(message.err)
		return model, model.loadBoard()
	}
	model.message, model.messageIsError = message.text, false
	if message.followUp != nil {
		model.form = message.followUp
	}
	if message.selectID != "" {
		model.selectedID = message.selectID
	}
	if message.assistant != nil {
		model.assistantOpen = *message.assistant
	}
	if message.quit {
		model.exitMessage = message.text
		return model, tea.Quit
	}
	return model, model.loadBoard()
}

func (model *Model) setError(err error) {
	model.message, model.messageIsError = err.Error(), true
}

func (model Model) handleListKey(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "ctrl+c":
		return model, tea.Quit
	case "q":
		if model.application.Here == store.SurfaceOrca {
			model.message = "this is taskdeck's home in Orca and it stays open: ⌘⇧H brings you back here from anywhere"
			return model, nil
		}
		return model.leave()
	case "j", "down":
		model.moveCursor(1)
	case "k", "up":
		model.moveCursor(-1)
	case "1", "2", "3", "4", "5", "6", "7", "8", "9":
		if position, _ := strconv.Atoi(key.String()); position <= len(model.rows) {
			model.moveCursorTo(position - 1)
		}
	case "g", "home":
		model.moveCursorTo(0)
	case "G", "end":
		model.moveCursorTo(len(model.rows) - 1)
	case "r":
		model.message = "refreshing…"
		return model, model.syncAndLoadBoard()
	case "/":
		model.searching = true
		model.search = newLineEditor(model.filter, "type to filter by title or next action")
	case "esc":
		model.filter = ""
		model.rebuildRows()
	case "a":
		model.form = newTaskForm(model.application.RememberedRepo())
	case "i":
		return model.openImport()
	case "O":
		if model.application.Here != store.SurfaceOrca {
			model.message = "O sorts Orca's worktrees: open the home in Orca (⌘⇧H)"
			return model, nil
		}
		return model, model.openOrcaChecklist()
	case "c":
		return model, model.toggleAssistant()
	case "C":
		return model, model.clearAssistant()
	default:
		return model.runTaskAction(key.String())
	}
	return model, nil
}

// runTaskAction handles the keys that act on the selected task; buttons call it too.
func (model Model) runTaskAction(action string) (tea.Model, tea.Cmd) {
	task, ok := model.selected()
	if !ok {
		return model, nil
	}
	if chat, isChatRow := model.selectedChat(); isChatRow {
		switch action {
		case "enter", "o":
			return model.openChat(task, chat)
		case "n":
			return model, model.toggleChatNeed(task, chat)
		case "x":
			model.form = retireChatForm(task, chat)
			return model, nil
		case "m":
			return model.moveChat(task, chat.ID, chat.Name)
		case "w":
			return model.openWalk(task, chat.ID)
		}
	}
	switch action {
	case "m":
		return model.moveChat(task, "", "the main chat")
	case "w":
		return model.openWalk(task, "")
	case "s":
		model.form = newChatForm(task)
		return model, nil
	case "h":
		chat, isChatRow := model.selectedChat()
		if !isChatRow {
			main, found := store.MainChat(model.rows[model.cursor].Ranked.Chats)
			if !found {
				model.setError(errorText("this task has no chat to hand off"))
				return model, nil
			}
			chat = main
		}
		model.form = handoffForm(task, chat)
		return model, nil
	case "v":
		model.showRetired = !model.showRetired
		return model, nil
	}
	switch action {
	case "enter", "o":
		return model.open(task)
	case "u":
		model.form = updateForm(task)
	case "e":
		model.form = editForm(task)
	case "p":
		model.form = parkForm(task)
	case "d":
		model.form = doneForm(task)
	case "X":
		unsaved := ""
		if task.Worktree != nil {
			unsaved = model.application.UnsavedWork(context.Background(), *task.Worktree)
		}
		model.form = deleteForm(task, unsaved)
	case "n":
		return model, model.toggleNeedsMe(task.ID)
	case "l":
		return model.openLinkChat(task)
	}
	return model, nil
}

// openChat opens one chat of a task on its surface.
func (model Model) openChat(task store.Task, chat store.Chat) (tea.Model, tea.Cmd) {
	if model.chatBusy {
		model.message = "still on the last one…"
		return model, nil
	}
	model.chatBusy = true
	model.message = "opening " + chat.Name + "…"
	application := model.application
	return model, runOperation(func() (operationFinishedMessage, error) {
		result, err := application.OpenChat(context.Background(), task.ID, chat.ID, true)
		if err != nil {
			return operationFinishedMessage{}, err
		}
		return operationFinishedMessage{text: result.Message, quit: result.AttachCommand != ""}, nil
	})
}

// moveChat brings a chat (chatID "" is the task's main chat) to the terminal: it stops it where
// it runs and resumes it here. Opening and moving wait for the one before to finish, so two
// presses never start two agents on one chat.
func (model Model) moveChat(task store.Task, chatID, name string) (tea.Model, tea.Cmd) {
	if model.chatBusy {
		model.message = "still on the last one…"
		return model, nil
	}
	model.chatBusy = true
	model.message = "moving " + name + " here…"
	application := model.application
	return model, runOperation(func() (operationFinishedMessage, error) {
		result, err := application.MoveChatHere(context.Background(), task.ID, chatID)
		if err != nil {
			return operationFinishedMessage{}, err
		}
		return operationFinishedMessage{text: result.Message, quit: result.AttachCommand != ""}, nil
	})
}

// openWalk opens a walkthrough of a chat's changes (chatID "" is the task's main chat).
func (model Model) openWalk(task store.Task, chatID string) (tea.Model, tea.Cmd) {
	model.message = "opening a walkthrough…"
	application := model.application
	return model, runOperation(func() (operationFinishedMessage, error) {
		message, err := application.OpenWalk(context.Background(), task.ID, chatID)
		return operationFinishedMessage{text: message}, err
	})
}

// toggleChatNeed flips whether a chat waits on the person.
func (model Model) toggleChatNeed(task store.Task, chat store.Chat) tea.Cmd {
	application := model.application
	return runOperation(func() (operationFinishedMessage, error) {
		updated, err := application.ToggleChatNeed(task.ID, chat.ID)
		if err != nil {
			return operationFinishedMessage{}, err
		}
		text := chat.Name + " no longer needs you"
		if updated.NeedsMe {
			text = chat.Name + " needs you"
		}
		return operationFinishedMessage{text: text, selectID: task.ID}, nil
	})
}

// openLinkChat opens the Link chat dialog and lists candidate chats in the background.
func (model Model) openLinkChat(task store.Task) (tea.Model, tea.Cmd) {
	model.form = linkChatForm(task, model.height)
	application := model.application
	return model, func() tea.Msg {
		choices, err := application.ChatsForTask(task.ID)
		return chatsListedMessage{taskID: task.ID, choices: choices, err: err}
	}
}

func (model *Model) showLinkableChats(message chatsListedMessage) {
	current := model.form
	if current == nil || current.kind != formLinkChat || current.targetID != message.taskID {
		return
	}
	list := current.field("chat").list
	if message.err != nil {
		list.setItems(nil, "Could not list chats.")
		current.err = message.err.Error()
		return
	}
	var items []listItem
	for _, choice := range message.choices {
		title := choice.Chat.Title
		if title == "" {
			title = "untitled chat " + shortSessionID(choice.Chat.SessionID)
		}
		detail := choice.Chat.ModTime.Local().Format("01/02/06 15:04")
		switch {
		case choice.Current:
			detail = "● current · " + detail
		case choice.Linked:
			detail = "linked · " + detail
		case choice.Mentions > 0:
			detail = fmt.Sprintf("★ %d · %s", choice.Mentions, choice.Chat.ModTime.Local().Format("01/02/06"))
		}
		items = append(items, listItem{value: choice.Chat.SessionID, label: title, detail: detail,
			footnote: "in " + tildePath(choice.Chat.ResumeDir) + mentionNote(choice.Mentions)})
	}
	list.setItems(items, "No chats found.")
}

func mentionNote(mentions int) string {
	if mentions == 0 {
		return ""
	}
	return fmt.Sprintf(" · mentions this task's folder %d times", mentions)
}

func shortSessionID(sessionID string) string {
	if len(sessionID) > 8 {
		return sessionID[:8]
	}
	return sessionID
}

// submitLinkChat makes the chosen chat the task's chat and opens it.
func (model Model) submitLinkChat(current *form) (tea.Model, tea.Cmd) {
	item, ok := current.field("chat").list.selectedItem()
	if !ok {
		current.err = "pick a chat from the list"
		return model, nil
	}
	model.form = nil
	model.message = "opening “" + item.label + "”…"
	application := model.application
	targetID := current.targetID
	return model, runOperation(func() (operationFinishedMessage, error) {
		result, err := application.OpenPickedChat(context.Background(), targetID, item.value)
		if err != nil {
			return operationFinishedMessage{}, err
		}
		text := "opened “" + item.label + "”"
		if result.AttachCommand != "" {
			text = result.Message
		}
		return operationFinishedMessage{text: text, selectID: targetID, quit: result.AttachCommand != ""}, nil
	})
}

// open is what Enter does: a code task's chat opens; any other task opens its Update
// dialog, since there is nothing to run for it.
func (model Model) open(task store.Task) (tea.Model, tea.Cmd) {
	if task.Kind != store.KindCode {
		model.form = updateForm(task)
		return model, nil
	}
	if model.chatBusy {
		model.message = "still on the last one…"
		return model, nil
	}
	model.chatBusy = true
	model.message = "opening " + task.Title + "…"
	application := model.application
	return model, runOperation(func() (operationFinishedMessage, error) {
		result, err := application.Resume(context.Background(), task.ID)
		if err != nil {
			return operationFinishedMessage{}, err
		}
		return operationFinishedMessage{text: result.Message, quit: result.AttachCommand != ""}, nil
	})
}

// leave detaches inside the workspace, so the home screen and agents keep running, and
// quits otherwise.
func (model Model) leave() (tea.Model, tea.Cmd) {
	if !model.application.Tmux.Inside() {
		return model, tea.Quit
	}
	client := model.application.Tmux
	return model, func() tea.Msg {
		_ = client.DetachClients(context.Background())
		return nil
	}
}

func (model Model) handleSearchKey(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "esc":
		model.searching, model.filter = false, ""
	case "enter", "tab":
		model.searching = false
	case "down", "up":
		model.searching = false
		return model.handleListKey(key)
	default:
		model.search.handleKey(key)
		model.filter = model.search.value()
	}
	model.rebuildRows()
	return model, nil
}

func (model Model) handleFormKey(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch model.form.handleKey(key) {
	case formCancelled:
		model.form = nil
	case formSubmitted:
		return model.submitForm()
	}
	return model, nil
}

// toggleAssistant opens or closes the assistant chat beside the list.
func (model Model) toggleAssistant() tea.Cmd {
	application := model.application
	return runOperation(func() (operationFinishedMessage, error) {
		open, err := application.ToggleAssistant(context.Background())
		if err != nil {
			return operationFinishedMessage{}, err
		}
		text := "assistant closed"
		if open {
			text = "assistant open on the right: ask it to change how summaries or updates are read"
		}
		return operationFinishedMessage{text: text, assistant: &open}, nil
	})
}

// clearAssistant starts the assistant over with an empty chat.
func (model Model) clearAssistant() tea.Cmd {
	application := model.application
	return runOperation(func() (operationFinishedMessage, error) {
		if err := application.ClearAssistant(context.Background()); err != nil {
			return operationFinishedMessage{}, err
		}
		open := true
		return operationFinishedMessage{text: "assistant cleared: a fresh chat with no earlier context", assistant: &open}, nil
	})
}

// openImport opens the import dialog and starts looking for worktrees in the suggested repo.
func (model Model) openImport() (tea.Model, tea.Cmd) {
	repo := model.application.SuggestedRepo()
	model.form = importForm(repo, model.height)
	if repo == "" {
		return model, nil
	}
	return model, model.scanWorktrees(model.form, repo)
}

// scanWorktrees lists repo's importable worktrees in the background; only the latest scan's
// answer is shown.
func (model Model) scanWorktrees(current *form, repo string) tea.Cmd {
	current.listedRepo = repo
	current.err = ""
	current.field("worktree").list.setItems(nil, "Looking for worktrees in "+tildePath(repo)+"…")
	application := model.application
	return func() tea.Msg {
		candidates, err := application.ScanAdoptable(context.Background(), repo)
		return worktreesScannedMessage{repo: repo, candidates: app.SortedCandidates(candidates), err: err}
	}
}

func (model *Model) showScannedWorktrees(message worktreesScannedMessage) {
	current := model.form
	if current == nil || current.kind != formImport || current.listedRepo != message.repo {
		return
	}
	list := current.field("worktree").list
	if message.err != nil {
		list.setItems(nil, "Could not list worktrees here.")
		current.err = message.err.Error()
		return
	}
	var items []listItem
	for _, candidate := range message.candidates {
		item := listItem{value: candidate.Worktree.Path, label: candidate.Worktree.BranchName(),
			detail: describeCandidate(candidate)}
		if candidate.Missing {
			item.disabledReason = "missing on disk"
		}
		items = append(items, item)
	}
	list.setItems(items, "Every worktree here is already a task.")
	current.focusField("worktree")
}

func describeCandidate(candidate app.AdoptCandidate) string {
	chats := "no chats"
	switch {
	case candidate.Sessions == 1:
		chats = "1 chat"
	case candidate.Sessions > 1:
		chats = strconv.Itoa(candidate.Sessions) + " chats"
	}
	if candidate.LastCommit.IsZero() {
		return chats
	}
	return chats + " · " + candidate.LastCommit.Local().Format("01/02/06")
}

// submitImport looks again when the repo was changed, and otherwise imports the chosen
// worktree in the background (writing its brief takes a while).
func (model Model) submitImport(current *form) (tea.Model, tea.Cmd) {
	repo := current.text("repo")
	if repo == "" {
		current.focusField("repo")
		current.err = "type the repo folder to look in"
		return model, nil
	}
	if repo != current.listedRepo {
		return model, model.scanWorktrees(current, repo)
	}
	item, ok := current.field("worktree").list.selectedItem()
	if !ok {
		current.err = "pick a worktree from the list"
		return model, nil
	}
	if item.disabledReason != "" {
		current.err = item.label + " is missing on disk; run `git worktree prune` in the repo"
		return model, nil
	}
	model.form = nil
	model.message = "importing " + item.label + "… writing its brief from its chats"
	application := model.application
	return model, runOperation(func() (operationFinishedMessage, error) {
		result, err := application.Adopt(context.Background(), app.AdoptRequest{Path: item.value})
		if err != nil {
			return operationFinishedMessage{}, err
		}
		text := fmt.Sprintf("imported %s (%d chat(s) linked); it is parked until you open it",
			result.Task.Title, result.SessionsLinked)
		if result.AlreadyAdopted {
			text = result.Task.Title + " is already a task"
		}
		return operationFinishedMessage{text: text, selectID: result.Task.ID}, nil
	})
}

// submitForm validates the dialog and starts its flow; a validation error keeps it open.
func (model Model) submitForm() (tea.Model, tea.Cmd) {
	current := model.form
	if current.kind == formImport {
		return model.submitImport(current)
	}
	if current.kind == formLinkChat {
		return model.submitLinkChat(current)
	}
	command, err := model.formCommand(current)
	if err != nil {
		current.err = err.Error()
		return model, nil
	}
	model.form = nil
	if current.kind == formNewTask && current.choice("kind") == store.KindCode {
		model.message = "creating the worktree and starting claude…"
	}
	return model, command
}

func (model Model) formCommand(current *form) (tea.Cmd, error) {
	switch current.kind {
	case formNewTask:
		return model.addCommand(current)
	case formPark:
		return model.parkCommand(current)
	case formDone:
		return model.doneCommand(current), nil
	case formUpdate:
		return model.updateCommand(current)
	case formNewChat:
		return model.newChatCommand(current)
	case formHandoff:
		return model.handoffCommand(current), nil
	case formRetireChat:
		return model.retireChatCommand(current), nil
	case formOrcaChecklist:
		return model.checklistCommand(current), nil
	case formDelete:
		return model.deleteCommand(current), nil
	case formRemoveWorktree:
		return model.removeWorktreeCommand(current), nil
	default:
		return model.editCommand(current)
	}
}

// newChatCommand starts a sub-chat of the task from the dialog's name and brief.
func (model Model) newChatCommand(current *form) (tea.Cmd, error) {
	name, brief := current.text("name"), current.text("brief")
	if name == "" {
		current.focusField("name")
		return nil, errorText("give the new chat a name")
	}
	if brief == "" {
		current.focusField("brief")
		return nil, errorText("write a short brief: goal, what's done, the next action")
	}
	application, taskID, same := model.application, current.targetID, current.choice("where") == "same"
	return runOperation(func() (operationFinishedMessage, error) {
		caller, err := application.ResolveCaller("", "", taskID)
		if err != nil {
			return operationFinishedMessage{}, err
		}
		_, message, err := application.NewChat(context.Background(), app.NewChatRequest{Caller: caller, Name: name,
			SameWorktree: same, Brief: brief, Focus: true, Here: true})
		if err != nil {
			return operationFinishedMessage{}, err
		}
		return operationFinishedMessage{text: message, selectID: taskID}, nil
	}), nil
}

// handoffCommand replaces the chat with a fresh one; an empty brief is written by taskdeck.
func (model Model) handoffCommand(current *form) tea.Cmd {
	application, taskID, chatID, brief := model.application, current.targetID, current.chatID, current.text("brief")
	return runOperation(func() (operationFinishedMessage, error) {
		caller, err := application.ResolveCaller(taskID+"/"+chatID, "", "")
		if err != nil {
			return operationFinishedMessage{}, err
		}
		_, message, err := application.Handoff(context.Background(), app.HandoffRequest{Caller: caller, Brief: brief,
			CloseOldChat: true})
		if err != nil {
			return operationFinishedMessage{}, err
		}
		return operationFinishedMessage{text: message, selectID: taskID}, nil
	})
}

// retireChatCommand retires the chat and closes its window or terminal.
func (model Model) retireChatCommand(current *form) tea.Cmd {
	application, taskID, chatID := model.application, current.targetID, current.chatID
	return runOperation(func() (operationFinishedMessage, error) {
		if err := application.RetireChat(context.Background(), taskID, chatID, true); err != nil {
			return operationFinishedMessage{}, err
		}
		return operationFinishedMessage{text: "retired the chat; its transcript and worktree stay", selectID: taskID}, nil
	})
}

func (model Model) addCommand(current *form) (tea.Cmd, error) {
	application := model.application
	request := app.AddRequest{
		Kind: current.choice("kind"), Title: current.text("title"), Ticket: current.text("ticket"),
		NextAction: current.text("next"), Repo: current.text("repo"),
		StartInvestigation: current.choice("start") == "start",
	}
	if request.Title == "" {
		current.focusField("title")
		return nil, errorText("a task needs a title")
	}
	if request.Kind == store.KindCode && request.Repo == "" {
		current.focusField("repo")
		return nil, errorText("a code task needs a repo folder")
	}
	return runOperation(func() (operationFinishedMessage, error) {
		result, err := application.Add(context.Background(), request)
		if result.Task == nil || err != nil {
			return operationFinishedMessage{}, err
		}
		return operationFinishedMessage{text: result.Message, selectID: result.Task.ID}, nil
	}), nil
}

func (model Model) parkCommand(current *form) (tea.Cmd, error) {
	application := model.application
	request := app.ParkRequest{Note: current.text("note")}
	if wakeText := current.text("wake"); wakeText != "" {
		wakeAt, err := app.ParseWakeTime(wakeText, application.Now())
		if err != nil {
			current.focusField("wake")
			return nil, err
		}
		request.WakeAt = &wakeAt
	}
	targetID := current.targetID
	return runOperation(func() (operationFinishedMessage, error) {
		task, err := application.Park(targetID, request)
		if err != nil {
			return operationFinishedMessage{}, err
		}
		return operationFinishedMessage{text: app.DescribePark(*task, application.Now())}, nil
	}), nil
}

func (model Model) doneCommand(current *form) tea.Cmd {
	application := model.application
	targetID := current.targetID
	return runOperation(func() (operationFinishedMessage, error) {
		task, err := application.Done(targetID)
		if err != nil {
			return operationFinishedMessage{}, err
		}
		finished := operationFinishedMessage{text: app.DescribeDone(*task)}
		unsaved, err := application.RemoveTaskWorktree(context.Background(), *task, false)
		if err != nil {
			finished.text += "; " + err.Error()
		} else if unsaved != "" {
			finished.followUp = removeWorktreeForm(*task, unsaved)
		}
		return finished, nil
	})
}

// checklistCommand brings in, deletes or ignores each Orca worktree as chosen, and remembers
// that the first sort is done.
func (model Model) checklistCommand(current *form) tea.Cmd {
	application := model.application
	choices := map[string]string{}
	for _, worktree := range current.orcaWorktrees {
		choices[worktree.Path] = current.choice(worktree.Path)
	}
	worktrees := current.orcaWorktrees
	return runOperation(func() (operationFinishedMessage, error) {
		counts := map[string]int{}
		var problems []string
		for _, worktree := range worktrees {
			var err error
			switch choices[worktree.Path] {
			case "bring":
				_, err = application.BringIn(context.Background(), worktree)
			case "delete":
				err = application.DeleteOrcaWorktree(context.Background(), worktree.Path)
			case "ignore":
				err = application.IgnoreWorktree(worktree.Path)
			}
			if err != nil {
				problems = append(problems, worktree.Name+": "+err.Error())
				continue
			}
			counts[choices[worktree.Path]]++
		}
		_ = application.SetOrcaChecklistDone()
		text := fmt.Sprintf("brought in %d · deleted %d · ignored %d", counts["bring"], counts["delete"], counts["ignore"])
		if len(problems) > 0 {
			text += " · " + strings.Join(problems, "; ")
		}
		return operationFinishedMessage{text: text}, nil
	})
}

// deleteCommand throws the task away after the person confirmed it.
func (model Model) deleteCommand(current *form) tea.Cmd {
	application, targetID := model.application, current.targetID
	return runOperation(func() (operationFinishedMessage, error) {
		task, err := application.Delete(context.Background(), targetID)
		switch {
		case task == nil:
			return operationFinishedMessage{}, err
		case err != nil:
			return operationFinishedMessage{text: "deleted " + task.Title + "; " + err.Error()}, nil
		}
		return operationFinishedMessage{text: "deleted " + task.Title}, nil
	})
}

// removeWorktreeCommand removes a finished task's worktree although it has unsaved work.
func (model Model) removeWorktreeCommand(current *form) tea.Cmd {
	application, task := model.application, *current.task
	return runOperation(func() (operationFinishedMessage, error) {
		if _, err := application.RemoveTaskWorktree(context.Background(), task, true); err != nil {
			return operationFinishedMessage{}, err
		}
		return operationFinishedMessage{text: "removed the worktree of " + task.Title}, nil
	})
}

// updateCommand reads typed words in the background (it can take a few seconds), or applies
// a quick choice straight away.
func (model Model) updateCommand(current *form) (tea.Cmd, error) {
	application := model.application
	text, quick, targetID := current.text("text"), current.choice("quick"), current.targetID
	if quick == "words" {
		if text == "" {
			current.focusField("text")
			return nil, errorText("say what happened, or pick one of the quick choices")
		}
		return runOperation(func() (operationFinishedMessage, error) {
			outcome, err := application.UpdateFromWords(context.Background(), targetID, text)
			if err != nil {
				return operationFinishedMessage{}, err
			}
			return operationFinishedMessage{text: app.DescribeUpdateOutcome(outcome, application.Now()),
				selectID: targetID}, nil
		}), nil
	}
	request := quickUpdate(quick, text, application.Now())
	return runOperation(func() (operationFinishedMessage, error) {
		task, err := application.LogUpdate(targetID, request)
		if err != nil {
			return operationFinishedMessage{}, err
		}
		return operationFinishedMessage{text: app.DescribeUpdate(*task, application.Now()), selectID: task.ID}, nil
	}), nil
}

// quickUpdate turns a quick choice (and any typed note) into an update.
func quickUpdate(quick, text string, now time.Time) app.UpdateRequest {
	checkBackIn := func(duration time.Duration) *time.Time {
		moment := now.Add(duration)
		return &moment
	}
	switch quick {
	case "mine":
		return app.UpdateRequest{Text: valueOr(text, "My move"), Turn: app.TurnMine}
	case "wait15":
		return app.UpdateRequest{Text: valueOr(text, "Waiting; checking back in 15 minutes"), Turn: app.TurnOthers,
			CheckBack: checkBackIn(15 * time.Minute)}
	case "wait60":
		return app.UpdateRequest{Text: valueOr(text, "Waiting; checking back in an hour"), Turn: app.TurnOthers,
			CheckBack: checkBackIn(time.Hour)}
	default:
		tomorrow, _ := timeutil.ParseTime("tomorrow 09:00", now)
		return app.UpdateRequest{Text: valueOr(text, "Back to it tomorrow"), Turn: app.TurnOthers, CheckBack: &tomorrow}
	}
}

func valueOr(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

func (model Model) editCommand(current *form) (tea.Cmd, error) {
	application := model.application
	title, next := current.text("title"), current.text("next")
	if title == "" {
		current.focusField("title")
		return nil, errorText("a task needs a title")
	}
	priority, _ := strconv.Atoi(current.choice("priority"))
	request := app.EditRequest{Title: &title, NextAction: &next, Priority: priority}
	if dueText := current.text("due"); dueText == "" {
		request.ClearDue = true
	} else {
		due, err := timeutil.ParseTime(dueText, application.Now())
		if err != nil {
			current.focusField("due")
			return nil, err
		}
		request.Due = &due
	}
	targetID := current.targetID
	return runOperation(func() (operationFinishedMessage, error) {
		task, err := application.EditTask(targetID, request)
		if err != nil {
			return operationFinishedMessage{}, err
		}
		return operationFinishedMessage{text: "saved " + task.Title, selectID: task.ID}, nil
	}), nil
}

func (model Model) toggleNeedsMe(id string) tea.Cmd {
	application := model.application
	return runOperation(func() (operationFinishedMessage, error) {
		task, err := application.ToggleNeedsMe(id)
		if err != nil {
			return operationFinishedMessage{}, err
		}
		state := "is no longer flagged as your move"
		if task.NeedsMe {
			state = "is now flagged as your move"
		}
		return operationFinishedMessage{text: task.Title + " " + state}, nil
	})
}

// handleMouse maps a click to the zone under it: dialog parts while a dialog is open, else
// header buttons, card buttons and rows. The wheel moves the selection.
func (model Model) handleMouse(mouse tea.MouseMsg) (tea.Model, tea.Cmd) {
	if mouse.Action == tea.MouseActionMotion {
		model.hoverID = model.rowUnder(mouse)
		return model, nil
	}
	if mouse.Action != tea.MouseActionPress {
		return model, nil
	}
	switch mouse.Button {
	case tea.MouseButtonWheelDown:
		if model.form == nil {
			model.moveCursor(1)
		}
		return model, nil
	case tea.MouseButtonWheelUp:
		if model.form == nil {
			model.moveCursor(-1)
		}
		return model, nil
	case tea.MouseButtonLeft:
	default:
		return model, nil
	}
	model.message = ""
	if model.form != nil {
		return model.clickForm(mouse)
	}
	for _, action := range append(append([]string(nil), headerActions...), cardActions...) {
		if model.zones.Get("btn:" + action).InBounds(mouse) {
			return model.clickAction(action)
		}
	}
	for index, row := range model.rows {
		if model.zones.Get("row:" + row.key()).InBounds(mouse) {
			return model.clickRow(index, row)
		}
	}
	return model, nil
}

// headerActions and cardActions are the button zones; actionKeys is the key each stands for.
var (
	headerActions = []string{"new", "import", "search", "ask", "clear"}
	cardActions   = []string{"open", "update", "edit", "park", "done", "needs", "link", "chat", "handoff"}
	actionKeys    = map[string]string{
		"new": "a", "import": "i", "search": "/", "ask": "c", "clear": "C", "open": "enter", "update": "u", "edit": "e", "park": "p",
		"done": "d", "needs": "n", "link": "l", "chat": "s", "handoff": "h",
	}
)

// rowUnder is the id of the task row under the pointer, or "" (nothing is hovered while a
// dialog is open).
func (model Model) rowUnder(mouse tea.MouseMsg) string {
	if model.form != nil {
		return ""
	}
	for _, row := range model.rows {
		if model.zones.Get("row:" + row.key()).InBounds(mouse) {
			return row.key()
		}
	}
	return ""
}

func (model Model) clickAction(action string) (tea.Model, tea.Cmd) {
	if action == "new" || action == "import" || action == "search" || action == "ask" || action == "clear" {
		return model.handleListKey(keyFor(actionKeys[action]))
	}
	return model.runTaskAction(actionKeys[action])
}

// clickRow selects a row; clicking the selected row again, or double-clicking, opens it (a
// chat row opens that chat).
func (model Model) clickRow(index int, row homeRow) (tea.Model, tea.Cmd) {
	now := time.Now()
	isRepeat := row.key() == model.lastClickID && now.Sub(model.lastClickAt) < doubleClickWindow
	wasSelected := row.key() == model.selectedID
	model.lastClickID, model.lastClickAt = row.key(), now
	model.searching = false
	model.moveCursorTo(index)
	if wasSelected || isRepeat {
		return model.runTaskAction("enter")
	}
	return model, nil
}

func (model Model) clickForm(mouse tea.MouseMsg) (tea.Model, tea.Cmd) {
	current := model.form
	if model.zones.Get("form:cancel").InBounds(mouse) {
		model.form = nil
		return model, nil
	}
	if model.zones.Get("form:submit").InBounds(mouse) {
		return model.submitForm()
	}
	for _, field := range current.visibleFields() {
		if field.kind == fieldList {
			for index := range field.list.filtered() {
				if model.zones.Get("item:" + field.key + ":" + strconv.Itoa(index)).InBounds(mouse) {
					field.list.selected = index
					current.focusField(field.key)
					current.err = ""
					return model, nil
				}
			}
		}
		for index, option := range field.options {
			if model.zones.Get("chip:" + field.key + ":" + option.value).InBounds(mouse) {
				field.chosen = index
				current.focusField(field.key)
				return model, nil
			}
		}
		if model.zones.Get("field:" + field.key).InBounds(mouse) {
			current.focusField(field.key)
			return model, nil
		}
	}
	return model, nil
}

func keyFor(name string) tea.KeyMsg {
	if name == "enter" {
		return tea.KeyMsg{Type: tea.KeyEnter}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(name)}
}

func (model *Model) moveCursor(step int) {
	if len(model.rows) == 0 {
		return
	}
	model.moveCursorTo((model.cursor + step + len(model.rows)) % len(model.rows))
}

func (model *Model) moveCursorTo(index int) {
	if len(model.rows) == 0 || index < 0 {
		return
	}
	model.cursor = min(index, len(model.rows)-1)
	model.selectedID = model.rows[model.cursor].key()
	model.loadActivity()
}

// homeRow is one selectable line of the list: a task, or a chat that needs the person shown
// under its task.
type homeRow struct {
	Ranked store.RankedTask
	Chat   *store.RankedChat
}

// rowIndex is the index of the row named key, or -1.
func (model Model) rowIndex(key string) int {
	for index, row := range model.rows {
		if row.key() == key {
			return index
		}
	}
	return -1
}

// key names the row: the task id, or "<task id>/<chat id>" for a chat row.
func (row homeRow) key() string {
	if row.Chat != nil {
		return row.Ranked.Task.ID + "/" + row.Chat.Chat.ID
	}
	return row.Ranked.Task.ID
}

// rebuildRows flattens the visible sections into selectable rows, each task followed by its
// chats that need the person, keeping the cursor on the same row across refreshes when it is
// still there (or on its task when the chat row went away).
func (model *Model) rebuildRows() {
	model.rows = nil
	for _, section := range model.visibleSections() {
		for _, ranked := range section.Tasks {
			model.rows = append(model.rows, homeRow{Ranked: ranked})
			for index := range ranked.ChatRows {
				model.rows = append(model.rows, homeRow{Ranked: ranked, Chat: &ranked.ChatRows[index]})
			}
		}
	}
	model.cursor = model.rowIndex(model.selectedID)
	if model.cursor < 0 {
		selectedTask, _, _ := strings.Cut(model.selectedID, "/")
		model.cursor = max(0, model.rowIndex(selectedTask))
	}
	if len(model.rows) > 0 {
		model.selectedID = model.rows[model.cursor].key()
	}
	model.loadActivity()
}

func (model *Model) loadActivity() {
	model.activity = nil
	if task, ok := model.selected(); ok {
		model.activity = model.application.RecentActivity(task.ID, recentActivityCount)
	}
}

func (model Model) visibleSections() []store.Section {
	return store.Filter(model.board.Sections, model.filter)
}

func (model Model) selected() (store.Task, bool) {
	if len(model.rows) == 0 {
		return store.Task{}, false
	}
	return model.rows[model.cursor].Ranked.Task, true
}

// selectedChat is the chat of the selected row, when it is a chat row.
func (model Model) selectedChat() (store.Chat, bool) {
	if len(model.rows) == 0 || model.rows[model.cursor].Chat == nil {
		return store.Chat{}, false
	}
	return model.rows[model.cursor].Chat.Chat, true
}

// cardRanked is the task the card shows: the hovered row's task while the pointer is over one,
// else the selection's.
func (model Model) cardRanked() (store.RankedTask, bool) {
	for _, row := range model.rows {
		if model.hoverID != "" && row.key() == model.hoverID {
			return row.Ranked, true
		}
	}
	return model.selectedRanked()
}

func (model Model) selectedRanked() (store.RankedTask, bool) {
	if len(model.rows) == 0 {
		return store.RankedTask{}, false
	}
	return model.rows[model.cursor].Ranked, true
}

// errorText is a validation message shown in a dialog.
type errorText string

func (text errorText) Error() string { return string(text) }
