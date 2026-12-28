package app

import (
	"fmt"

	"taskdeck/internal/store"
)

// loadChats reads the task's chats, first moving any session links of a task created before
// chats existed into chats.json.
func (app *App) loadChats(taskID string) ([]store.Chat, error) {
	if !app.Store.ChatsExist(taskID) {
		if _, err := app.Store.MigrateToChats(taskID); err != nil {
			return nil, err
		}
	}
	return app.Store.LoadChats(taskID)
}

// saveChat replaces the chat with the same id, or adds it when it is new.
func (app *App) saveChat(taskID string, chat store.Chat) error {
	chats, err := app.loadChats(taskID)
	if err != nil {
		return err
	}
	for index := range chats {
		if chats[index].ID == chat.ID {
			chats[index] = chat
			return app.Store.SaveChats(taskID, chats)
		}
	}
	return app.Store.SaveChats(taskID, append(chats, chat))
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

// addChat gives a chat the next id and saves it; a task's first live chat becomes its main
// chat, named "main" when it has no name.
func (app *App) addChat(taskID string, chat store.Chat) (store.Chat, error) {
	chats, err := app.loadChats(taskID)
	if err != nil {
		return store.Chat{}, err
	}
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
		chat.Created = app.Now()
	}
	return chat, app.Store.SaveChats(taskID, append(chats, chat))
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
