package app

import (
	"fmt"
	"time"

	"taskdeck/internal/store"
)

// loadChats reads the task's chats, first moving any session links of a task created before
// chats existed into chats.json.
func (app *App) loadChats(taskID string) ([]store.Chat, error) {
	if err := app.migrateChats(taskID); err != nil {
		return nil, err
	}
	return app.Store.LoadChats(taskID)
}

// migrateChats moves a task's session links into chats.json once; the session whose transcript
// was written last becomes the main chat, as it is the chat Enter opened before.
func (app *App) migrateChats(taskID string) error {
	if app.Store.ChatsExist(taskID) {
		return nil
	}
	_, err := app.Store.MigrateToChatsWith(taskID, app.sessionLastWritten)
	return err
}

// sessionLastWritten is when a session's transcript was last written, else when it was linked.
func (app *App) sessionLastWritten(link store.SessionLink) time.Time {
	if info, found := app.refreshedChatIndex().Get(link.SessionID); found {
		return info.ModTime
	}
	return link.Created
}

// updateChats reads, changes and saves the task's chats under the task's lock, so writers in
// other processes (the home screen, rpc, agents' commands) never lose each other's changes;
// a change returning store.ErrNoChange saves nothing. change must not take the same lock again.
func (app *App) updateChats(taskID string, change func([]store.Chat) ([]store.Chat, error)) error {
	if err := app.migrateChats(taskID); err != nil {
		return err
	}
	return app.Store.UpdateChats(taskID, change)
}

// changeChat applies change to the current copy of one chat under the task's lock and returns
// the chat as saved.
func (app *App) changeChat(taskID, chatID string, change func(*store.Chat) error) (store.Chat, error) {
	var changed store.Chat
	err := app.updateChats(taskID, func(chats []store.Chat) ([]store.Chat, error) {
		for index := range chats {
			if chats[index].ID == chatID {
				if err := change(&chats[index]); err != nil {
					return nil, err
				}
				changed = chats[index]
				return chats, nil
			}
		}
		return nil, fmt.Errorf("no chat %s", chatID)
	})
	return changed, err
}

// removeChat drops a chat that never started, such as one whose worktree could not be made.
func (app *App) removeChat(taskID, chatID string) error {
	return app.updateChats(taskID, func(chats []store.Chat) ([]store.Chat, error) {
		var kept []store.Chat
		for _, chat := range chats {
			if chat.ID != chatID {
				kept = append(kept, chat)
			}
		}
		return kept, nil
	})
}

// unparkTask takes a parked task off parked, for a chat that newly needs the person.
func (app *App) unparkTask(taskID string) (*store.Task, error) {
	if task, err := app.Store.Load(taskID); err != nil || !task.Parked {
		return task, err
	}
	return app.Store.UpdateTask(taskID, func(task *store.Task) error {
		task.Parked = false
		return nil
	})
}

// chatByID loads a task and one of its chats.
func (app *App) chatByID(taskID, chatID string) (store.Task, store.Chat, error) {
	task, err := app.Store.Load(taskID)
	if err != nil {
		return store.Task{}, store.Chat{}, err
	}
	chats, err := app.loadChats(taskID)
	if err != nil {
		return *task, store.Chat{}, err
	}
	for _, chat := range chats {
		if chat.ID == chatID {
			return *task, chat, nil
		}
	}
	return *task, store.Chat{}, fmt.Errorf("%s has no chat %s", task.Title, chatID)
}

// newChatIn completes a chat about to join chats: the next id, its agent and creation time, and
// main (named "main" when it has no name) when the task has no live chat.
func newChatIn(chats []store.Chat, chat store.Chat, now time.Time) store.Chat {
	chat.ID = store.NextChatID(chats)
	if len(store.LiveChats(chats)) == 0 {
		chat.Main = true
		if chat.Name == "" {
			chat.Name = "main"
		}
	}
	if chat.Agent == "" {
		chat.Agent = store.AgentClaude
	}
	if chat.Created.IsZero() {
		chat.Created = now
	}
	return chat
}

// addChat saves a new chat under the task's lock, so two chats added at once never share an
// id; see newChatIn.
func (app *App) addChat(taskID string, chat store.Chat) (store.Chat, error) {
	err := app.updateChats(taskID, func(chats []store.Chat) ([]store.Chat, error) {
		chat = newChatIn(chats, chat, app.Now())
		return append(chats, chat), nil
	})
	return chat, err
}

// storeStartedChat records the agent and session a chat starts with, adding the chat when the
// task does not have it yet (a new task's main chat), and returns the chat as saved.
func (app *App) storeStartedChat(taskID string, chat store.Chat) (store.Chat, error) {
	saved := chat
	err := app.updateChats(taskID, func(chats []store.Chat) ([]store.Chat, error) {
		for index := range chats {
			if chats[index].ID == chat.ID {
				chats[index].Agent, chats[index].SessionID = chat.Agent, chat.SessionID
				saved = chats[index]
				return chats, nil
			}
		}
		return append(chats, chat), nil
	})
	return saved, err
}

// clearChatNeed is the person saying a chat no longer needs them: its flag and a passed
// check-back time go.
func clearChatNeed(chat *store.Chat, now time.Time) {
	chat.NeedsMe = false
	if chat.CheckBackAt != nil && !chat.CheckBackAt.After(now) {
		chat.CheckBackAt = nil
	}
}

// linkFromChat describes a chat's current session the way session-based code reads it.
func linkFromChat(chat store.Chat) store.SessionLink {
	return store.SessionLink{SessionID: chat.SessionID, Created: chat.Created, Worktree: chat.Directory}
}

// liveChatsPerDirectory counts the live chats in each folder.
func liveChatsPerDirectory(chats []store.Chat) map[string]int {
	counts := map[string]int{}
	for _, chat := range store.LiveChats(chats) {
		counts[comparablePath(chat.Directory)]++
	}
	return counts
}
