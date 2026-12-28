package store

import (
	"fmt"
	"os"
)

// MigrateToChats turns a task's session links into chats, once: the picked session (else the
// newest) becomes the live main chat and carries the task's current reading; every other
// session becomes a retired chat, so nothing is lost and old tasks do not arrive with a crowd
// of live sub-chats. It reports whether it wrote chats.json; the sessions folder is left as is.
func (store *Store) MigrateToChats(taskID string) (bool, error) {
	if store.ChatsExist(taskID) {
		return false, nil
	}
	links, err := store.Sessions(taskID)
	if err != nil || len(links) == 0 {
		return false, err
	}
	task, err := store.Load(taskID)
	if err != nil {
		return false, err
	}
	mainIndex := len(links) - 1
	for index, link := range links {
		if task.ChatSession != "" && link.SessionID == task.ChatSession {
			mainIndex = index
		}
	}
	chats := make([]Chat, 0, len(links))
	for index, link := range links {
		chat := Chat{
			ID:        fmt.Sprintf("c%d", index+1),
			Name:      "chat " + shortSessionID(link.SessionID),
			Agent:     AgentClaude,
			SessionID: link.SessionID,
			Directory: link.Worktree,
			Created:   link.Created,
			Surface:   SurfaceTmux,
			State:     ChatIdle,
		}
		if chat.Directory == "" {
			chat.Directory = task.WorkDir()
		}
		if index == mainIndex {
			chat.Name, chat.Main = "main", true
			copyTaskReading(*task, &chat)
		} else {
			retiredAt := link.Created
			chat.Retired, chat.RetiredAt = true, &retiredAt
		}
		chats = append(chats, chat)
	}
	return true, store.SaveChats(taskID, chats)
}

// copyTaskReading puts the task's current reading on its main chat. A parked task's wake time
// is the person's own "not now", not the chat's check-back time, so it stays on the task.
func copyTaskReading(task Task, chat *Chat) {
	chat.StatusLine, chat.NextAction, chat.WaitingOn, chat.NeedsMe =
		task.StatusLine, task.NextAction, task.WaitingOn, task.NeedsMe
	if task.WakeAt != nil && !task.Parked {
		checkBack := *task.WakeAt
		chat.CheckBackAt = &checkBack
	}
	if task.AgentState == AgentWorking {
		chat.State = ChatWorking
	}
	chat.LastActivity = task.LastTouched
}

// MigrateAll migrates every open task, returning the errors of those it could not.
func (store *Store) MigrateAll() []error {
	entries, err := os.ReadDir(store.TasksDir())
	if err != nil {
		return nil
	}
	var errs []error
	for _, entry := range entries {
		if !entry.IsDir() || !idCharacters.MatchString(entry.Name()) {
			continue
		}
		if _, err := store.MigrateToChats(entry.Name()); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", entry.Name(), err))
		}
	}
	return errs
}

func shortSessionID(sessionID string) string {
	if len(sessionID) > 8 {
		return sessionID[:8]
	}
	return sessionID
}
