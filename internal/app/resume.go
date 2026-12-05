package app

import (
	"context"
	"fmt"
	"os"
	"strings"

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
// starts a session that must be linked once the window is open.
type windowPlan struct {
	dir          string
	command      []string
	description  string
	newSessionID string
}

// Resume brings a task back: it clears a passed wake time, opens the task's tmux window (or
// selects it when it is already open) and unparks the task. Outside tmux the window is still
// prepared, and the result carries the command that shows it. It refuses to start a chat in
// a folder where claude is already running (another terminal, or an older taskdeck), since
// two agents writing one session would corrupt it.
func (app *App) Resume(ctx context.Context, id string) (ResumeResult, error) {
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
	if found && app.chatHasEnded(ctx, *task) {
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
		if len(plan.command) > 0 && app.isClaudeRunningIn(ctx, plan.dir) {
			return result, fmt.Errorf("%s already has a claude running in %s, outside this workspace; "+
				"finish or close that chat first, then open it here", task.Title, tildePath(plan.dir))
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

// chatHasEnded reports whether a code task's window is open but no claude runs in its
// folder any more (after /exit or a crash), so only a shell is left in it.
func (app *App) chatHasEnded(ctx context.Context, task store.Task) bool {
	return task.Kind == store.KindCode && task.WorkDir() != "" && !app.isClaudeRunningIn(ctx, task.WorkDir())
}

// planWindow decides what a new task window runs: a shell when no session is linked,
// claude --resume for a short and recent session, and otherwise a new session seeded with
// the brief.
func (app *App) planWindow(task store.Task) windowPlan {
	session, found := app.currentSession(task)
	if !found {
		return windowPlan{dir: app.workDirOrHome(task), description: "shell"}
	}
	dir := sessionDir(task, session.link)
	if dir == "" {
		dir = app.workDirOrHome(task)
	}
	if app.isResumable(session) {
		return windowPlan{
			dir:         dir,
			command:     app.claudeCommand("--resume", session.link.SessionID),
			description: "claude --resume " + shortSessionID(session.link.SessionID),
		}
	}
	newSessionID := NewSessionID()
	return windowPlan{
		dir:          dir,
		command:      app.claudeCommand("--session-id", newSessionID, "--", app.seedPrompt(task, session)),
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

// linkStartedSession records a session taskdeck has just started in dir.
func (app *App) linkStartedSession(taskID, sessionID, dir string) {
	link := store.SessionLink{SessionID: sessionID, Created: app.Now(), Worktree: dir}
	if app.Store.LinkSession(taskID, link) == nil {
		app.logEvent(taskID, "link_session", map[string]any{"session_id": sessionID,
			"found": "started"})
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
