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

// LinkNewSessions links sessions started in the task's worktree that taskdeck did not start
// itself, such as the one /clear creates or a claude run by hand. Only worktrees are scanned:
// a repo is shared by many tasks, so a session there cannot be told apart.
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
	for _, session := range claude.SessionsStartedIn(app.ClaudeProjectsRoot, *task.Worktree) {
		if known[session.SessionID] {
			continue
		}
		link := store.SessionLink{SessionID: session.SessionID, Created: app.Now(),
			Worktree: *task.Worktree}
		if app.Store.LinkSession(task.ID, link) == nil {
			app.logEvent(task.ID, "link_session", map[string]any{"session_id": session.SessionID,
				"found": "worktree"})
			linked++
		}
	}
	return linked
}

// currentSession is the linked session whose transcript changed most recently; sessions
// without a transcript count by when they were linked.
func (app *App) currentSession(task store.Task) (linkedSession, bool) {
	links, err := app.Store.Sessions(task.ID)
	if err != nil || len(links) == 0 {
		return linkedSession{}, false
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
	if previous.hasTranscript {
		lines = append(lines, "Previous transcript, if you need more detail: "+previous.transcriptPath)
	} else {
		lines = append(lines, "The previous session ("+previous.link.SessionID+") has no transcript on disk.")
	}
	lines = append(lines, "Reply with where things stand in two lines, then wait for my instruction.")
	return strings.Join(lines, "\n")
}
