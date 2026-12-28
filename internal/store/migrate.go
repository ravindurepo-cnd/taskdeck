package store

import (
	"fmt"
	"os"
	"time"
)

// MigrateToChats migrates with each link's own creation time standing for when it was last used.
func (store *Store) MigrateToChats(taskID string) (bool, error) {
	return store.MigrateToChatsWith(taskID, nil)
}

// MigrateToChatsWith turns a task's session links into chats, once, under the task's lock: the
// picked session (else the one lastWritten says was used last) becomes the live main chat and
// carries the task's current reading, with everything the old version had already read marked
// as read, so no old turn is read or alerted again. The task's "needs you" flag and an active
// check-back time move to that chat. Every other session becomes a retired chat, so nothing is
// lost and old tasks do not arrive with a crowd of live sub-chats. It reports whether it wrote
// chats.json; the sessions folder is left as is.
func (store *Store) MigrateToChatsWith(taskID string, lastWritten func(SessionLink) time.Time) (bool, error) {
	if lastWritten == nil {
		lastWritten = func(link SessionLink) time.Time { return link.Created }
	}
	wrote := false
	err := store.withTaskLock(taskID, func() error {
		if store.ChatsExist(taskID) {
			return nil
		}
		links, err := store.Sessions(taskID)
		if err != nil || len(links) == 0 {
			return err
		}
		task, err := store.Load(taskID)
		if err != nil {
			return err
		}
		mainIndex := 0
		for index, link := range links {
			if !lastWritten(link).Before(lastWritten(links[mainIndex])) {
				mainIndex = index
			}
		}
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
				moveTaskReading(task, &chat)
			} else {
				retiredAt := link.Created
				chat.Retired, chat.RetiredAt = true, &retiredAt
			}
			chats = append(chats, chat)
		}
		if err := store.SaveChats(taskID, chats); err != nil {
			return err
		}
		wrote = true
		return store.Save(task)
	})
	return wrote, err
}

// moveTaskReading puts the task's current reading on its main chat, marking the chat's turns up
// to the task's last touch as already read. The "needs you" flag and an active check-back time
// move to the chat; a parked task's wake time is the person's own "not now" and stays.
func moveTaskReading(task *Task, chat *Chat) {
	chat.StatusLine, chat.NextAction, chat.WaitingOn, chat.NeedsMe =
		task.StatusLine, task.NextAction, task.WaitingOn, task.NeedsMe
	task.NeedsMe = false
	if task.WakeAt != nil && !task.Parked {
		checkBack := *task.WakeAt
		chat.CheckBackAt = &checkBack
		task.WakeAt = nil
	}
	if task.AgentState == AgentWorking {
		chat.State = ChatWorking
	}
	chat.LastActivity, chat.ReadingBasedOn = task.LastTouched, task.LastTouched
}

// MigrateAll migrates every open task, returning the errors of those it could not.
func (store *Store) MigrateAll() []error {
	return store.MigrateAllWith(nil)
}

// MigrateAllWith migrates every open task, with lastWritten telling which session was used last.
func (store *Store) MigrateAllWith(lastWritten func(SessionLink) time.Time) []error {
	entries, err := os.ReadDir(store.TasksDir())
	if err != nil {
		return nil
	}
	var errs []error
	for _, entry := range entries {
		if !entry.IsDir() || !idCharacters.MatchString(entry.Name()) {
			continue
		}
		if _, err := store.MigrateToChatsWith(entry.Name(), lastWritten); err != nil {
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
