package app

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"taskdeck/internal/claude"
	"taskdeck/internal/orca"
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
	if chats, err := app.loadChats(task.ID); err == nil {
		app.markOrcaWorkspacesCompleted(context.Background(), chats)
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

// SyncResult says what a sync changed. FinishedTurns are chats whose agent finished a turn
// since the last sync; NowWaiting are chats that just became the person's move without a
// reading (readings turned off).
type SyncResult struct {
	Changed       int
	NowWaiting    []ChatTurn
	FinishedTurns []ChatTurn
}

// agentWorkingWindow is how recently a chat must have been written, mid-turn, for its agent
// to count as working rather than idle.
const agentWorkingWindow = 10 * time.Minute

// Sync refreshes every open task's chats from what Claude Code, Orca and the transcripts say.
func (app *App) Sync() (SyncResult, error) {
	tasks, _, err := app.Store.List()
	if err != nil {
		return SyncResult{}, err
	}
	snapshot := app.takeStateSnapshot(context.Background())
	moved := app.syncWithOrca(context.Background(), tasks)
	var result SyncResult
	for index := range tasks {
		if moved[tasks[index].ID] {
			result.Changed++
			continue
		}
		changed, finished, waiting := app.syncTaskChats(&tasks[index], snapshot)
		if changed {
			result.Changed++
		}
		result.FinishedTurns = append(result.FinishedTurns, finished...)
		result.NowWaiting = append(result.NowWaiting, waiting...)
	}
	app.snapshotInBackground(result.FinishedTurns)
	return result, nil
}

// ToggleNeedsMe flips the needs-me flag, for when the user says a task is blocked on them. When
// the task's one live chat needs them, the task row stands for that chat, so it clears the
// chat's need instead (and the task's flag with it).
func (app *App) ToggleNeedsMe(id string) (*store.Task, error) {
	now := app.Now()
	chats, _ := app.loadChats(id)
	live := store.LiveChats(chats)
	clearing := len(live) == 1 && store.ChatNeedsPerson(live[0], now)
	if clearing {
		if _, err := app.changeChat(id, live[0].ID, func(chat *store.Chat) error {
			clearChatNeed(chat, now)
			return nil
		}); err != nil {
			return nil, err
		}
	}
	task, err := app.Store.UpdateTask(id, func(task *store.Task) error {
		task.NeedsMe = !task.NeedsMe && !clearing
		task.LastTouched = now
		return nil
	})
	if err != nil {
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
	OrcaVersion        string
	NeovimMissing      bool
}

// panelMinimumOrca is the oldest Orca that can show the taskdeck panel.
const panelMinimumOrca = "1.4.291"

// Doctor checks the tools on PATH, unreadable tasks, linked sessions with no transcript,
// parked tasks whose wake time has passed, worktrees left behind by archived tasks, and whether
// Orca is new enough for the taskdeck panel.
func (app *App) Doctor() DoctorReport {
	report := DoctorReport{
		MissingTools:       app.missingTools(),
		NeovimMissing:      app.neovimMissing(),
		ConfigProblem:      app.ConfigProblem,
		MissingTranscripts: map[string][]string{},
	}
	if app.Orca.Path != "" {
		versionContext, cancel := context.WithTimeout(context.Background(), stateSourceTimeout)
		report.OrcaVersion, _ = app.Orca.Version(versionContext)
		cancel()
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

// neovimMissing reports that walkthroughs cannot open: they need Neovim, which nothing else does.
func (app *App) neovimMissing() bool {
	_, err := app.LookPath("nvim")
	return err != nil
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

// sessionsWithoutTranscript lists live chats whose session has no transcript on disk; it only
// looks for the files and never reads them.
func (app *App) sessionsWithoutTranscript(task store.Task) []string {
	chats, _ := app.loadChats(task.ID)
	var missing []string
	for _, chat := range store.LiveChats(chats) {
		if _, found := claude.TranscriptPath(app.ClaudeProjectsRoot, sessionDir(task, linkFromChat(chat)), chat.SessionID); !found {
			missing = append(missing, chat.SessionID)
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
	if report.OrcaVersion != "" && !orca.VersionAtLeast(report.OrcaVersion, panelMinimumOrca) {
		lines = append(lines, fmt.Sprintf("note  Update Orca to %s or newer to use the taskdeck panel (this is %s)",
			panelMinimumOrca, report.OrcaVersion))
	}
	if report.NeovimMissing {
		lines = append(lines, "note  install Neovim (nvim) to walk through changes")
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
