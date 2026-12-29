package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"taskdeck/internal/config"
	"taskdeck/internal/store"
)

// Surface is where chats run and how one is brought to the front: an Orca terminal, or a
// window of taskdeck's own tmux workspace. Holds reports whether the surface has a window or
// terminal for the chat; IsOpen whether its agent still runs there. The rest of taskdeck is the
// same on every surface.
type Surface interface {
	Name() string
	Holds(ctx context.Context, task store.Task, chat store.Chat) bool
	IsOpen(ctx context.Context, task store.Task, chat store.Chat) bool
	Open(ctx context.Context, task store.Task, chat store.Chat, startCommand []string, focus bool) (OpenedChat, error)
	Close(ctx context.Context, task store.Task, chat store.Chat) error
}

// OpenedChat says how a surface opened a chat: Description for the person, the tmux window or
// Orca terminal it runs in, and the Orca workspace holding that terminal.
type OpenedChat struct {
	Description string
	WindowID    string
	Terminal    string
	OrcaHome    string
	// Existing is set when the chat was already open and was only brought to the front.
	Existing bool
	// OrcaPane, OrcaSession and OrcaKind are where Orca holds the chat; SessionPending says Orca
	// started a new conversation whose Claude session is linked later.
	OrcaPane       string
	OrcaSession    string
	OrcaKind       string
	SessionPending bool
}

// orcaCheckInterval is how long one answer about whether Orca is running is trusted.
const orcaCheckInterval = 30 * time.Second

// orcaAvailable reports whether Orca's runtime answers, asking at most every 30 seconds and
// waiting at most stateSourceTimeout for the answer; nothing waits on the question meanwhile.
func (app *App) orcaAvailable(ctx context.Context) bool {
	if app.Orca.Path == "" {
		return false
	}
	app.orcaCheck.mutex.Lock()
	if !app.orcaCheck.at.IsZero() && app.Now().Sub(app.orcaCheck.at) < orcaCheckInterval && app.Now().After(app.orcaCheck.at) {
		up := app.orcaCheck.up
		app.orcaCheck.mutex.Unlock()
		return up
	}
	app.orcaCheck.mutex.Unlock()
	checkContext, cancel := context.WithTimeout(ctx, stateSourceTimeout)
	defer cancel()
	up := app.Orca.Reachable(checkContext)
	app.orcaCheck.mutex.Lock()
	app.orcaCheck.up, app.orcaCheck.at = up, app.Now()
	app.orcaCheck.mutex.Unlock()
	return up
}

// surfaceFor is the surface a chat runs on; a chat in Orca opens in tmux while Orca is not
// running.
func (app *App) surfaceFor(ctx context.Context, chat store.Chat) Surface {
	if chat.Surface == store.SurfaceOrca && app.orcaAvailable(ctx) {
		return orcaSurface{app: app}
	}
	return tmuxSurface{app: app}
}

// wantedPlace is where chats open from this process: the place config.json forces, else where
// this process runs (see App.Here).
func (app *App) wantedPlace() string {
	if app.Config.Surface == config.SurfaceTmux || app.Config.Surface == config.SurfaceOrca {
		return app.Config.Surface
	}
	return valueOr(app.Here, store.SurfaceTmux)
}

// placeIsForced reports whether config.json forces one place for every chat.
func (app *App) placeIsForced() bool {
	return app.Config.Surface == config.SurfaceTmux || app.Config.Surface == config.SurfaceOrca
}

// chosenSurface is where chats open and start from this process (see wantedPlace); Orca only
// while it answers, else tmux.
func (app *App) chosenSurface(ctx context.Context) Surface {
	if app.wantedPlace() == store.SurfaceOrca && app.orcaAvailable(ctx) {
		return orcaSurface{app: app}
	}
	return tmuxSurface{app: app}
}

// startingSurface is where a chat asked for by another chat starts: where that chat runs, unless
// config.json forces a place or no chat asked.
func (app *App) startingSurface(ctx context.Context, caller store.Chat) Surface {
	if caller.ID != "" && !app.placeIsForced() {
		return app.surfaceFor(ctx, caller)
	}
	return app.chosenSurface(ctx)
}

// runningElsewhere says where a chat already runs, for a chat opened from the other place.
func runningElsewhere(chat store.Chat, place Surface) error {
	if place.Name() == store.SurfaceOrca {
		return fmt.Errorf("%q is running in Orca; press m to move it here", chat.Name)
	}
	return fmt.Errorf("%q is running in taskdeck's terminal window; press m to move it here", chat.Name)
}

// surfaceProblem is the BROKEN-line note when chats should open in Orca and Orca is not running.
func (app *App) surfaceProblem(ctx context.Context) string {
	if app.wantedPlace() == store.SurfaceOrca && !app.orcaAvailable(ctx) {
		return "Orca not reachable; using tmux"
	}
	return ""
}

// chatWindowTitle names a chat's window or terminal: the task's title for its main chat, and
// "<task> · <chat>" for the others.
func chatWindowTitle(task store.Task, chat store.Chat) string {
	if chat.Main || chat.Name == "" {
		return task.Title
	}
	return task.Title + " · " + chat.Name
}

// chatCommand is what brings the chat back: its agent resuming the chat's session, or, when the
// session left no transcript, a new session in the chat seeded with the brief.
func (app *App) chatCommand(task store.Task, chat *store.Chat) ([]string, string, error) {
	agent, err := app.agentFor(chat.Agent)
	if err != nil {
		return nil, "", err
	}
	session := app.describeSession(task, linkFromChat(*chat))
	if session.hasTranscript {
		return WithChatEnvironment(task.ID, chat.ID, agent.ResumeCommand(chat.SessionID)),
			agent.Kind() + " --resume " + shortSessionID(chat.SessionID), nil
	}
	prompt := app.seedPrompt(task, session)
	if chat.SessionID != "" {
		chat.PreviousSessions = append(chat.PreviousSessions, chat.SessionID)
	}
	chat.SessionID = NewSessionID()
	return WithChatEnvironment(task.ID, chat.ID, agent.StartCommand(chat.SessionID, prompt)),
		"new " + agent.Kind() + " session seeded with the brief", nil
}

// OpenChat brings one chat of a task to the front where chats open from this process (see
// chosenSurface), resuming it when it is not running there; it then belongs to that place. It
// refuses a chat still running in the other place (m moves it) or whose session runs somewhere
// else (another terminal, a background session), since two agents writing one session would
// corrupt it. Opening a chat unparks its task and clears a passed wake time.
func (app *App) OpenChat(ctx context.Context, taskID, chatID string, focus bool) (ResumeResult, error) {
	return app.openChat(ctx, taskID, chatID, focus, false)
}

// openChat is OpenChat; afterMove skips the checks for a chat running elsewhere, since a move has
// just stopped it there and seen its agent exit.
func (app *App) openChat(ctx context.Context, taskID, chatID string, focus, afterMove bool) (ResumeResult, error) {
	task, chat, err := app.chatByID(taskID, chatID)
	if err != nil {
		return ResumeResult{}, err
	}
	if chat.Retired {
		return ResumeResult{}, fmt.Errorf("%q is retired; restore it first", chat.Name)
	}
	surface, own := app.chosenSurface(ctx), app.surfaceFor(ctx, chat)
	if !afterMove && own.Name() != surface.Name() && own.IsOpen(ctx, task, chat) {
		return ResumeResult{}, runningElsewhere(chat, own)
	}
	if !afterMove && !surface.IsOpen(ctx, task, chat) && app.chatRunsElsewhere(ctx, task, chat, surface.Holds(ctx, task, chat)) {
		return ResumeResult{}, fmt.Errorf("%s's chat %q is open outside this workspace (another terminal or "+
			"Orca); finish or close it there first, then open it here", task.Title, chat.Name)
	}
	planned := chat
	command, started, err := app.chatCommand(task, &planned)
	if err != nil {
		return ResumeResult{}, err
	}
	opened, err := surface.Open(ctx, task, planned, command, focus)
	if err != nil {
		return ResumeResult{}, err
	}
	description := started
	if opened.Existing || opened.Description == "existing window" {
		description, planned = opened.Description, chat
	}
	chat, err = app.changeChat(task.ID, chat.ID, func(current *store.Chat) error {
		current.SessionID, current.PreviousSessions = planned.SessionID, planned.PreviousSessions
		current.Surface = surface.Name()
		saveOrcaPlace(current, opened)
		return nil
	})
	if err != nil {
		return ResumeResult{}, err
	}
	return app.finishOpening(ctx, task, chat, surface, opened, description)
}

// saveOrcaPlace records where Orca holds a chat it just opened.
func saveOrcaPlace(chat *store.Chat, opened OpenedChat) {
	chat.OrcaTerminal = valueOr(opened.Terminal, chat.OrcaTerminal)
	chat.OrcaHome = valueOr(opened.OrcaHome, chat.OrcaHome)
	chat.OrcaPane = valueOr(opened.OrcaPane, chat.OrcaPane)
	chat.OrcaSession = valueOr(opened.OrcaSession, chat.OrcaSession)
	chat.OrcaKind = valueOr(opened.OrcaKind, chat.OrcaKind)
	if opened.SessionPending {
		chat.SessionPending = true
	}
}

// finishOpening unparks the task and reports where the chat is.
func (app *App) finishOpening(_ context.Context, task store.Task, chat store.Chat, surface Surface, opened OpenedChat,
	description string) (ResumeResult, error) {
	now := app.Now()
	updated, err := app.Store.UpdateTask(task.ID, func(current *store.Task) error {
		if current.WakeAt != nil && !current.WakeAt.After(now) {
			current.WakeAt = nil
		}
		current.Parked = false
		current.LastTouched = now
		return nil
	})
	if err != nil {
		return ResumeResult{}, err
	}
	task = *updated
	app.logEvent(task.ID, "open_chat", map[string]any{"chat": chat.ID, "surface": surface.Name(), "started": description})
	result := ResumeResult{Task: &task, WindowID: opened.WindowID, Started: description,
		Message: fmt.Sprintf("opened %s (%s)", chatWindowTitle(task, chat), description)}
	if surface.Name() == store.SurfaceTmux && !app.Tmux.Inside() {
		result.AttachCommand = app.Tmux.AttachCommand()
		result.Message = fmt.Sprintf("Not inside tmux. %s is ready in window %s:%s; run: %s",
			chatWindowTitle(task, chat), app.Config.TmuxSession, task.ID, result.AttachCommand)
	}
	return result, nil
}

// chatRunsElsewhere reports whether a process carries the chat's session, or, when taskdeck has
// no window for the chat, its transcript was written moments ago. A chat that just exited in its
// own window also has a fresh transcript, so that alone does not count there.
func (app *App) chatRunsElsewhere(ctx context.Context, task store.Task, chat store.Chat, surfaceHoldsIt bool) bool {
	if chat.SessionID == "" {
		return false
	}
	if app.isSessionRunning(ctx, chat.SessionID) {
		return true
	}
	session := app.describeSession(task, linkFromChat(chat))
	return !surfaceHoldsIt && session.hasTranscript && app.isTranscriptRecent(session.transcriptPath)
}

// startChat saves a new chat (giving it a session id when it has none) and starts its agent on
// its surface with firstPrompt.
func (app *App) startChat(ctx context.Context, task store.Task, chat store.Chat, firstPrompt string, focus bool) (store.Chat, OpenedChat, error) {
	agent, err := app.agentFor(chat.Agent)
	if err != nil {
		return chat, OpenedChat{}, err
	}
	chat.Agent = agent.Kind()
	if chat.SessionID == "" {
		chat.SessionID = NewSessionID()
	}
	if chat.ID == "" {
		chat, err = app.addChat(task.ID, chat)
	} else {
		chat, err = app.storeStartedChat(task.ID, chat)
	}
	if err != nil {
		return chat, OpenedChat{}, err
	}
	surface := app.surfaceFor(ctx, chat)
	opened, err := surface.Open(ctx, task, chat, WithChatEnvironment(task.ID, chat.ID,
		agent.StartCommand(chat.SessionID, firstPrompt)), focus)
	if err != nil {
		return chat, opened, err
	}
	if opened.Terminal != "" || opened.OrcaHome != "" || opened.OrcaPane != "" || opened.OrcaSession != "" {
		if chat, err = app.changeChat(task.ID, chat.ID, func(current *store.Chat) error {
			saveOrcaPlace(current, opened)
			return nil
		}); err != nil {
			return chat, opened, err
		}
	}
	app.logEvent(task.ID, "chat_started", map[string]any{"chat": chat.ID, "surface": surface.Name(),
		"session_id": chat.SessionID})
	return chat, opened, nil
}

// OpenPickedChat opens a chat the person picked from the list: one of the task's chats is
// opened; any other chat is first filed under the task as a sub-chat.
func (app *App) OpenPickedChat(ctx context.Context, taskID, sessionID string) (ResumeResult, error) {
	info, found := app.refreshedChatIndex().Get(sessionID)
	if !found {
		return ResumeResult{}, errors.New("that chat is no longer on disk")
	}
	if err := app.linkChat(taskID, info, "picked"); err != nil {
		return ResumeResult{}, err
	}
	chats, err := app.loadChats(taskID)
	if err != nil {
		return ResumeResult{}, err
	}
	for _, chat := range chats {
		if chat.SessionID == sessionID {
			if chat.Retired {
				if err := app.RestoreChat(taskID, chat.ID); err != nil {
					return ResumeResult{}, err
				}
			}
			return app.OpenChat(ctx, taskID, chat.ID, true)
		}
	}
	return ResumeResult{}, errors.New("that chat could not be filed under the task")
}

// RestoreChat brings a retired chat back to the task's live chats; it does not make it main.
func (app *App) RestoreChat(taskID, chatID string) error {
	if _, err := app.changeChat(taskID, chatID, func(chat *store.Chat) error {
		chat.Retired, chat.RetiredAt = false, nil
		return nil
	}); err != nil {
		return err
	}
	app.logEvent(taskID, "chat_restored", map[string]any{"chat": chatID})
	return nil
}
