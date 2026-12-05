package app

import (
	"fmt"
	"os"
	"strings"
	"time"

	"taskdeck/internal/claude"
	"taskdeck/internal/store"
)

// linkedSession is a linked session with its transcript, when the transcript exists.
type linkedSession struct {
	link           store.SessionLink
	transcriptPath string
	summary        claude.Summary
	hasTranscript  bool
}

// LinkNewSessions links every chat whose agent worked inside the task's worktree, wherever its
// transcript is stored: started there, started in a parent folder and moved in, or started
// by hand or by /clear. Only worktrees are matched: a repo is shared by many tasks, so a
// chat there cannot be told apart (Link chat covers those).
func (app *App) LinkNewSessions(task store.Task) int {
	if task.Worktree == nil || *task.Worktree == "" {
		return 0
	}
	links, _ := app.Store.Sessions(task.ID)
	known := map[string]bool{}
	for _, link := range links {
		known[link.SessionID] = true
	}
	linked := 0
	for _, chat := range app.refreshedChatIndex().ChatsRecording(*task.Worktree) {
		if known[chat.SessionID] {
			continue
		}
		if app.linkChat(task.ID, chat, "worktree") == nil {
			linked++
		}
	}
	return linked
}

// linkChat records a chat on a task; Worktree is where claude --resume must run for it.
func (app *App) linkChat(taskID string, chat claude.ChatInfo, foundBy string) error {
	link := store.SessionLink{SessionID: chat.SessionID, Created: app.Now(), Worktree: chat.ResumeDir}
	if err := app.Store.LinkSession(taskID, link); err != nil {
		return err
	}
	app.logEvent(taskID, "link_session", map[string]any{"session_id": chat.SessionID, "found": foundBy})
	return nil
}

// refreshedChatIndex is the transcript index, brought up to date (the first call reads every
// transcript once; later calls only read what was appended).
func (app *App) refreshedChatIndex() *claude.ChatIndex {
	app.chatIndexOnce.Do(func() { app.chatIndex = claude.NewChatIndex(app.ClaudeProjectsRoot) })
	_ = app.chatIndex.Refresh()
	return app.chatIndex
}

// currentSession is the chat the user picked for the task, when it is still linked, and
// otherwise the linked session whose transcript changed most recently (sessions without a
// transcript count by when they were linked).
func (app *App) currentSession(task store.Task) (linkedSession, bool) {
	links, err := app.Store.Sessions(task.ID)
	if err != nil || len(links) == 0 {
		return linkedSession{}, false
	}
	for _, link := range links {
		if task.ChatSession != "" && link.SessionID == task.ChatSession {
			return app.describeSession(task, link), true
		}
	}
	var best linkedSession
	var bestTime time.Time
	for _, link := range links {
		candidate := app.describeSession(task, link)
		candidateTime := link.Created
		if candidate.hasTranscript {
			candidateTime = candidate.summary.ModTime
		}
		if bestTime.IsZero() || !candidateTime.Before(bestTime) {
			best, bestTime = candidate, candidateTime
		}
	}
	return best, true
}

func (app *App) describeSession(task store.Task, link store.SessionLink) linkedSession {
	session := linkedSession{link: link}
	path, found := claude.TranscriptPath(app.ClaudeProjectsRoot, sessionDir(task, link), link.SessionID)
	if !found {
		return session
	}
	summary, err := app.summaries.read(path)
	if err != nil {
		return session
	}
	session.transcriptPath = path
	session.summary = summary
	session.hasTranscript = true
	return session
}

// sessionDir is where a session runs: claude --resume must start in the session's own
// directory to find it.
func sessionDir(task store.Task, link store.SessionLink) string {
	if link.Worktree != "" {
		return link.Worktree
	}
	return task.WorkDir()
}

// isResumable applies the resume thresholds: a short, recent transcript is resumed as is,
// anything longer or older starts fresh from the brief.
func (app *App) isResumable(session linkedSession) bool {
	return session.hasTranscript &&
		session.summary.Messages < app.Config.ResumeMaxMessages &&
		app.Now().Sub(session.summary.ModTime) < app.Config.ResumeMaxAgeDuration()
}

// seedPrompt starts a new session from the brief, pointing at the old transcript in case
// detail is needed.
func (app *App) seedPrompt(task store.Task, previous linkedSession) string {
	brief, err := os.ReadFile(app.Store.BriefPath(task.ID))
	briefText := strings.TrimSpace(string(brief))
	if err != nil || briefText == "" {
		briefText = "(no brief yet) Goal: " + task.Title
	}
	lines := []string{
		fmt.Sprintf("Resuming taskdeck task %q (%s). Brief:", task.Title, task.ID),
		"",
		briefText,
		"",
	}
	switch {
	case previous.hasTranscript:
		lines = append(lines, "Previous transcript, if you need more detail: "+previous.transcriptPath)
	case previous.link.SessionID != "":
		lines = append(lines, "The previous session ("+previous.link.SessionID+") has no transcript on disk.")
	}
	lines = append(lines, "Reply with where things stand in two lines, then wait for my instruction.")
	return strings.Join(lines, "\n")
}
