package app

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"taskdeck/internal/claude"
	"taskdeck/internal/store"
)

// Done marks the task done and moves its folder to archive/. Its worktree and sessions are
// left in place; doctor lists worktrees of archived tasks for manual removal.
func (app *App) Done(id string) (*store.Task, error) {
	task, err := app.Store.Load(id)
	if err != nil {
		return nil, err
	}
	task.Done = true
	task.LastTouched = app.Now()
	if err := app.Store.Save(task); err != nil {
		return nil, err
	}
	app.logEvent(task.ID, "done", nil)
	if err := app.Store.Archive(task.ID); err != nil {
		return nil, err
	}
	return task, nil
}

// DescribeDone is the one-line confirmation shown after done.
func DescribeDone(task store.Task) string {
	text := "archived " + task.Title
	if task.Worktree != nil {
		text += "; worktree left at " + *task.Worktree
	}
	return text
}

// SyncResult says what a sync changed; NowWaiting are tasks whose agent has just finished
// its turn and now waits on the user.
type SyncResult struct {
	Changed    int
	NowWaiting []store.Task
}

// Sync refreshes tasks from their linked sessions. For each open task whose newest
// transcript has activity after last_touched, the status line becomes the last agent
// message, needs-me follows whether the agent is waiting on the user, and last_touched moves
// to that activity.
func (app *App) Sync() (SyncResult, error) {
	tasks, _, err := app.Store.List()
	if err != nil {
		return SyncResult{}, err
	}
	var result SyncResult
	for index := range tasks {
		wasWaiting := tasks[index].NeedsMe
		if !app.syncTask(&tasks[index]) {
			continue
		}
		result.Changed++
		if tasks[index].NeedsMe && !wasWaiting {
			result.NowWaiting = append(result.NowWaiting, tasks[index])
		}
	}
	return result, nil
}

func (app *App) syncTask(task *store.Task) bool {
	app.LinkNewSessions(*task)
	session, ok := app.currentSession(*task)
	if !ok || !session.hasTranscript || !session.summary.LastActivity.After(task.LastTouched) {
		return false
	}
	if status := StatusLineFrom(session.summary.LastAgentText); status != "" {
		task.StatusLine = status
	}
	task.NeedsMe = session.summary.WaitingOnUser
	task.LastTouched = session.summary.LastActivity.In(app.Now().Location())
	if app.Store.Save(task) != nil {
		return false
	}
	app.logEvent(task.ID, "sync", map[string]any{"status": task.StatusLine, "needs_me": task.NeedsMe,
		"session_id": session.link.SessionID})
	return true
}

// ToggleNeedsMe flips the needs-me flag, for when the user says a task is blocked on them.
func (app *App) ToggleNeedsMe(id string) (*store.Task, error) {
	task, err := app.Store.Load(id)
	if err != nil {
		return nil, err
	}
	task.NeedsMe = !task.NeedsMe
	task.LastTouched = app.Now()
	if err := app.Store.Save(task); err != nil {
		return nil, err
	}
	app.logEvent(task.ID, "needs_me", map[string]any{"needs_me": task.NeedsMe})
	return task, nil
}

// DoctorReport is what the startup check found.
type DoctorReport struct {
	MissingTools       []string
	ConfigProblem      string
	Broken             []store.Broken
	MissingTranscripts map[string][]string
	Woken              []store.Task
	StaleWorktrees     []string
}

// Doctor checks the tools on PATH, unreadable tasks, linked sessions with no transcript,
// parked tasks whose wake time has passed, and worktrees left behind by archived tasks.
func (app *App) Doctor() DoctorReport {
	report := DoctorReport{
		MissingTools:       app.missingTools(),
		ConfigProblem:      app.ConfigProblem,
		MissingTranscripts: map[string][]string{},
	}
	tasks, broken, _ := app.Store.List()
	report.Broken = broken
	now := app.Now()
	for _, task := range tasks {
		if missing := app.sessionsWithoutTranscript(task); len(missing) > 0 {
			report.MissingTranscripts[task.ID] = missing
		}
		if task.Parked && task.WakeAt != nil && !task.WakeAt.After(now) {
			report.Woken = append(report.Woken, task)
		}
	}
	for _, archived := range app.Store.ListArchived() {
		if archived.Worktree == nil {
			continue
		}
		if info, err := os.Stat(*archived.Worktree); err == nil && info.IsDir() {
			report.StaleWorktrees = append(report.StaleWorktrees,
				*archived.Worktree+" (archived: "+archived.Title+")")
		}
	}
	sort.Strings(report.StaleWorktrees)
	return report
}

func (app *App) missingTools() []string {
	var missing []string
	for _, tool := range []string{"tmux", app.Config.ClaudeBin, "git"} {
		if _, err := app.LookPath(tool); err != nil {
			missing = append(missing, tool)
		}
	}
	return missing
}

// sessionsWithoutTranscript only looks for the files; it never reads them.
func (app *App) sessionsWithoutTranscript(task store.Task) []string {
	links, _ := app.Store.Sessions(task.ID)
	var missing []string
	for _, link := range links {
		if _, found := claude.TranscriptPath(app.ClaudeProjectsRoot, sessionDir(task, link), link.SessionID); !found {
			missing = append(missing, link.SessionID)
		}
	}
	return missing
}

// HasProblems reports whether anything needs fixing (woken tasks and leftover worktrees are
// reminders, not problems).
func (report DoctorReport) HasProblems() bool {
	return len(report.MissingTools) > 0 || report.ConfigProblem != "" || len(report.Broken) > 0
}

// Format renders the report as plain text.
func (report DoctorReport) Format() string {
	var lines []string
	if len(report.MissingTools) == 0 {
		lines = append(lines, "ok    tmux, claude and git are on PATH")
	} else {
		lines = append(lines, "FAIL  missing on PATH: "+strings.Join(report.MissingTools, ", "))
	}
	if report.ConfigProblem != "" {
		lines = append(lines, "FAIL  "+report.ConfigProblem+" (using defaults)")
	}
	for _, broken := range report.Broken {
		lines = append(lines, fmt.Sprintf("FAIL  broken task %s: %s", broken.ID, broken.Reason))
	}
	for _, taskID := range sortedKeys(report.MissingTranscripts) {
		lines = append(lines, fmt.Sprintf("note  %s: no transcript for session %s", taskID,
			strings.Join(report.MissingTranscripts[taskID], ", ")))
	}
	for _, task := range report.Woken {
		lines = append(lines, fmt.Sprintf("note  %s woke up: %s", task.ID, task.Title))
	}
	for _, worktree := range report.StaleWorktrees {
		lines = append(lines, "note  worktree can be removed: "+worktree)
	}
	return strings.Join(lines, "\n") + "\n"
}

func sortedKeys(values map[string][]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// TranscriptNote is the row note for a task with sessions that have no transcript.
func TranscriptNote(sessionIDs []string) string {
	if len(sessionIDs) == 1 {
		return "no transcript for session " + shortSessionID(sessionIDs[0])
	}
	return fmt.Sprintf("no transcript for %d sessions", len(sessionIDs))
}
