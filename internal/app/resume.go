package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"taskdeck/internal/runner"
	"taskdeck/internal/store"
	"taskdeck/internal/tmux"
)

// ResumeResult says where the task's window is and how to reach it.
type ResumeResult struct {
	Task          *store.Task
	WindowID      string
	Started       string
	Message       string
	AttachCommand string
}

// windowPlan is what a new task window runs, and where; newSessionID is set when the window
// starts a session that must be linked once the window is open, and resumedPath is the
// transcript of a chat being resumed.
type windowPlan struct {
	dir            string
	command        []string
	description    string
	newSessionID   string
	resumedPath    string
	resumedSession string
}

// Resume brings a task back. A code task opens its main chat on the chat's surface (a code task
// with a folder but no chat yet gets a main chat started there); any other task opens its tmux
// window, a shell in its folder.
func (app *App) Resume(ctx context.Context, id string) (ResumeResult, error) {
	task, err := app.Store.Load(id)
	if err != nil {
		return ResumeResult{}, err
	}
	if task.Kind == store.KindCode {
		chats, err := app.loadChats(task.ID)
		if err != nil {
			return ResumeResult{}, err
		}
		if main, found := store.MainChat(chats); found {
			return app.OpenChat(ctx, task.ID, main.ID, true)
		}
		if len(store.LiveChats(chats)) == 0 && task.WorkDir() != "" {
			chat, opened, err := app.startChat(ctx, *task, store.Chat{Name: "main", Directory: task.WorkDir(),
				Surface: app.defaultSurface(ctx).Name(), State: store.ChatIdle, LastActivity: app.Now()}, "", true)
			if err != nil {
				return ResumeResult{}, err
			}
			return app.finishOpening(ctx, *task, chat, app.surfaceFor(ctx, chat), opened, "new chat")
		}
	}
	return app.resumeTaskWindow(ctx, id)
}

// resumeTaskWindow opens a task's tmux window (or selects it when it is already open), clears a
// passed wake time and unparks the task. Outside tmux the window is still prepared, and the
// result carries the command that shows it.
func (app *App) resumeTaskWindow(ctx context.Context, id string) (ResumeResult, error) {
	task, err := app.Store.Load(id)
	if err != nil {
		return ResumeResult{}, err
	}
	now := app.Now()
	if task.WakeAt != nil && !task.WakeAt.After(now) {
		task.WakeAt = nil
	}
	result := ResumeResult{Task: task, Started: "existing window"}
	windowID, found, err := app.Tmux.FindWindow(ctx, task.ID)
	if err != nil {
		return result, err
	}
	if found && app.chatHasEnded(ctx, *task, windowID) {
		app.LinkNewSessions(*task)
		plan := app.planWindow(*task)
		if len(plan.command) > 0 {
			if err := app.Tmux.RespawnWindow(ctx, windowID, plan.dir, plan.command); err != nil {
				return result, err
			}
			result.Started = plan.description
			if plan.newSessionID != "" {
				app.linkStartedSession(task.ID, plan.newSessionID, plan.dir)
			}
		}
	}
	if !found {
		app.LinkNewSessions(*task)
		plan := app.planWindow(*task)
		if len(plan.command) > 0 && app.chatOpenElsewhere(ctx, plan) {
			return result, fmt.Errorf("%s's chat is open outside this workspace (another terminal or "+
				"Orca); finish or close it there first, then open it here", task.Title)
		}
		if windowID, err = app.openTaskWindow(ctx, *task, plan.dir, plan.command); err != nil {
			return result, err
		}
		result.Started = plan.description
		if plan.newSessionID != "" {
			app.linkStartedSession(task.ID, plan.newSessionID, plan.dir)
		}
	}
	if err := app.Tmux.Select(ctx, windowID); err != nil {
		return result, err
	}
	result.WindowID = windowID
	task.Parked = false
	task.LastTouched = now
	if err := app.Store.Save(task); err != nil {
		return result, err
	}
	app.logEvent(task.ID, "resume", map[string]any{"window": windowID, "started": result.Started})
	result.Message = fmt.Sprintf("opened %s (%s)", task.Title, result.Started)
	if !app.Tmux.Inside() {
		result.AttachCommand = app.Tmux.AttachCommand()
		result.Message = fmt.Sprintf("Not inside tmux. %s is ready in window %s:%s; run: %s",
			task.Title, app.Config.TmuxSession, task.ID, result.AttachCommand)
	}
	return result, nil
}

// chatHasEnded reports whether a code task's window is open but no claude runs in it any more
// (after /exit or a crash), so only a shell is left. It looks at the window's own process
// tree, because the chat may run from a folder other than the worktree.
func (app *App) chatHasEnded(ctx context.Context, task store.Task, windowID string) bool {
	if task.Kind != store.KindCode {
		return false
	}
	panePID, err := app.Tmux.PanePID(ctx, windowID)
	if err != nil {
		return false
	}
	return !app.hasClaudeUnder(ctx, panePID)
}

// recentlyActive is how long after its last write a transcript counts as an open chat.
const recentlyActive = 3 * time.Minute

// chatOpenElsewhere reports whether resuming would put a second agent on the same chat: a
// running process carries the chat's session id (a terminal, Orca, an older taskdeck window,
// or a Claude Code background session), or its transcript was written moments ago. Other
// chats running in the same folder do not count.
func (app *App) chatOpenElsewhere(ctx context.Context, plan windowPlan) bool {
	if plan.resumedSession == "" {
		return false
	}
	return app.isSessionRunning(ctx, plan.resumedSession) || app.isTranscriptRecent(plan.resumedPath)
}

// isSessionRunning looks for the session id in the arguments of running processes: claude
// --resume <id> or --session-id <id>, or a background session's <short id>.sock.
func (app *App) isSessionRunning(ctx context.Context, sessionID string) bool {
	output, err := app.Runner.Run(ctx, runner.Command{Name: "ps", Arguments: []string{"-A", "-o", "args="}})
	if err != nil {
		return false
	}
	backgroundSocket := "/" + shortSessionID(sessionID) + ".sock"
	for _, line := range strings.Split(output, "\n") {
		if !strings.Contains(line, "claude") {
			continue
		}
		if strings.Contains(line, sessionID) || strings.Contains(line, backgroundSocket) {
			return true
		}
	}
	return false
}

func (app *App) isTranscriptRecent(path string) bool {
	info, err := os.Stat(path)
	return err == nil && time.Since(info.ModTime()) < recentlyActive
}

// hasClaudeUnder reports whether a process named claude descends from pid.
func (app *App) hasClaudeUnder(ctx context.Context, pid int) bool {
	output, err := app.Runner.Run(ctx, runner.Command{Name: "ps", Arguments: []string{"-A", "-o", "pid=,ppid=,comm="}})
	if err != nil {
		return false
	}
	children := map[int][]int{}
	names := map[int]string{}
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		child, childErr := strconv.Atoi(fields[0])
		parent, parentErr := strconv.Atoi(fields[1])
		if childErr != nil || parentErr != nil {
			continue
		}
		children[parent] = append(children[parent], child)
		names[child] = filepath.Base(strings.Join(fields[2:], " "))
	}
	pending := []int{pid}
	for len(pending) > 0 {
		current := pending[0]
		pending = pending[1:]
		if names[current] == "claude" {
			return true
		}
		pending = append(pending, children[current]...)
	}
	return false
}

// planWindow decides what a new task window runs: a shell for a task with no folder, claude
// --resume for the current chat whenever its transcript exists (however long or old it is),
// and otherwise a new session seeded with the brief.
func (app *App) planWindow(task store.Task) windowPlan {
	session, found := app.currentSession(task)
	if !found {
		if task.Kind == store.KindCode && task.WorkDir() != "" {
			return app.freshChatPlan(task, linkedSession{})
		}
		return windowPlan{dir: app.workDirOrHome(task), description: "shell"}
	}
	if session.hasTranscript {
		dir := sessionDir(task, session.link)
		if dir == "" {
			dir = app.workDirOrHome(task)
		}
		return windowPlan{
			dir:            dir,
			command:        app.claudeCommand("--resume", session.link.SessionID),
			description:    "claude --resume " + shortSessionID(session.link.SessionID),
			resumedPath:    session.transcriptPath,
			resumedSession: session.link.SessionID,
		}
	}
	return app.freshChatPlan(task, session)
}

// freshChatPlan starts a new chat in the task's own folder, seeded with the brief and, when
// there was one, the previous chat's transcript path.
func (app *App) freshChatPlan(task store.Task, previous linkedSession) windowPlan {
	newSessionID := NewSessionID()
	prompt := app.seedPrompt(task, previous)
	return windowPlan{
		dir:          app.workDirOrHome(task),
		command:      app.claudeCommand("--session-id", newSessionID, "--", prompt),
		description:  "new claude session seeded with the brief",
		newSessionID: newSessionID,
	}
}

// openTaskWindow opens the task's window inside a running workspace, so it always has the
// home window and the status bar beside it.
func (app *App) openTaskWindow(ctx context.Context, task store.Task, dir string, command []string) (string, error) {
	if err := app.PrepareWorkspace(ctx); err != nil {
		return "", err
	}
	return app.Tmux.OpenWindow(ctx, tmux.WindowSpec{
		TaskID: task.ID, Title: task.Title, Kind: task.Kind, Dir: dir, Command: command,
	})
}

// linkStartedSession records a session taskdeck has just started in dir: it continues the
// task's main chat when there is one, and becomes the main chat otherwise.
func (app *App) linkStartedSession(taskID, sessionID, dir string) {
	chats, err := app.loadChats(taskID)
	if err != nil {
		return
	}
	for index := range chats {
		if chats[index].Main && !chats[index].Retired {
			chats[index].PreviousSessions = append(chats[index].PreviousSessions, chats[index].SessionID)
			chats[index].SessionID, chats[index].Directory = sessionID, dir
			if app.Store.SaveChats(taskID, chats) == nil {
				app.logEvent(taskID, "link_session", map[string]any{"session_id": sessionID, "chat": chats[index].ID,
					"found": "started"})
			}
			return
		}
	}
	added, err := app.addChat(taskID, store.Chat{SessionID: sessionID, Directory: dir, Surface: store.SurfaceTmux,
		State: store.ChatIdle, LastActivity: app.Now()})
	if err == nil {
		app.logEvent(taskID, "link_session", map[string]any{"session_id": sessionID, "chat": added.ID, "found": "started"})
	}
}

func tildePath(path string) string {
	if userHome, err := os.UserHomeDir(); err == nil && strings.HasPrefix(path, userHome) {
		return "~" + strings.TrimPrefix(path, userHome)
	}
	return path
}

func shortSessionID(sessionID string) string {
	if len(sessionID) > 8 {
		return sessionID[:8]
	}
	return sessionID
}

func (app *App) workDirOrHome(task store.Task) string {
	if dir := task.WorkDir(); dir != "" {
		return dir
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		return "/"
	}
	return userHome
}
