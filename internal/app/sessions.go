package app

import (
	"fmt"
	"os"
	"strings"

	"taskdeck/internal/claude"
	"taskdeck/internal/store"
)

// linkedSession is a chat's current session with its transcript, when the transcript exists.
type linkedSession struct {
	link           store.SessionLink
	chat           store.Chat
	transcriptPath string
	summary        claude.Summary
	hasTranscript  bool
}

// LinkNewSessions files sessions started in the task's folders under its chats (see
// discoverChats) and returns how many it found.
func (app *App) LinkNewSessions(task store.Task) int {
	placed := 0
	err := app.updateChats(task.ID, func(chats []store.Chat) ([]store.Chat, error) {
		updated, count := app.discoverChats(task, chats)
		if count == 0 {
			return nil, store.ErrNoChange
		}
		placed = count
		return updated, nil
	})
	if err != nil {
		return 0
	}
	return placed
}

// linkChat files a chat the person picked under the task: as its main chat when it has none,
// otherwise as a sub-chat. A chat it already has is left as it is.
func (app *App) linkChat(taskID string, info claude.ChatInfo, foundBy string) error {
	var added store.Chat
	err := app.updateChats(taskID, func(chats []store.Chat) ([]store.Chat, error) {
		for _, chat := range chats {
			if chat.SessionID == info.SessionID {
				return nil, store.ErrNoChange
			}
		}
		chat := store.Chat{Name: valueOr(info.Title, "chat "+shortSessionID(info.SessionID)), SessionID: info.SessionID,
			Directory: info.ResumeDir, Surface: store.SurfaceTmux, State: store.ChatIdle,
			LastActivity: info.ModTime.In(app.Now().Location())}
		if main, ok := store.MainChat(chats); ok {
			chat.ParentChat, chat.Surface = main.ID, main.Surface
		}
		added = newChatIn(chats, chat, app.Now())
		return append(chats, added), nil
	})
	if err != nil || added.ID == "" {
		return err
	}
	app.logEvent(taskID, "link_session", map[string]any{"session_id": info.SessionID, "chat": added.ID, "found": foundBy})
	return nil
}

// refreshedChatIndex is the transcript index, brought up to date (the first call reads every
// transcript once; later calls only read what was appended).
func (app *App) refreshedChatIndex() *claude.ChatIndex {
	app.chatIndexOnce.Do(func() { app.chatIndex = claude.NewChatIndex(app.ClaudeProjectsRoot) })
	_ = app.chatIndex.Refresh()
	return app.chatIndex
}

// currentSession is the session of the task's main chat, or of its most recently active live
// chat when it has no main chat.
func (app *App) currentSession(task store.Task) (linkedSession, bool) {
	chats, err := app.loadChats(task.ID)
	if err != nil {
		return linkedSession{}, false
	}
	live := store.LiveChats(chats)
	if len(live) == 0 {
		return linkedSession{}, false
	}
	chosen, found := store.MainChat(live)
	if !found {
		chosen = live[0]
		for _, chat := range live[1:] {
			if chat.LastActivity.After(chosen.LastActivity) {
				chosen = chat
			}
		}
	}
	session := app.describeSession(task, linkFromChat(chosen))
	session.chat = chosen
	return session, true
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
