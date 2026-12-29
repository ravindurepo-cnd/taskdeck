package app

import (
	"context"
	"fmt"
	"time"

	"taskdeck/internal/store"
)

// stopWaitLimit is how long a move waits for a stopped chat's agent to exit before resuming it.
const stopWaitLimit = 3 * time.Second

// MoveChatHere brings a chat to where chats open from this process (see chosenSurface): it stops
// the chat where it runs and resumes it here, the same conversation. A working chat is never
// moved. chatID "" is the task's main chat.
func (app *App) MoveChatHere(ctx context.Context, taskID, chatID string) (ResumeResult, error) {
	task, chat, err := app.chatOrMain(taskID, chatID)
	if err != nil {
		return ResumeResult{}, err
	}
	here, own := app.chosenSurface(ctx), app.surfaceFor(ctx, chat)
	if own.Name() != here.Name() {
		if chat.State == store.ChatWorking {
			return ResumeResult{}, fmt.Errorf("%q is working; move it when it stops", chat.Name)
		}
		if err := app.stopWhereItRuns(ctx, task, chat, own); err != nil {
			return ResumeResult{}, err
		}
		if _, err := app.changeChat(taskID, chat.ID, func(current *store.Chat) error {
			current.Surface = here.Name()
			return nil
		}); err != nil {
			return ResumeResult{}, err
		}
		app.logEvent(taskID, "chat_moved", map[string]any{"chat": chat.ID, "from": own.Name(), "to": here.Name()})
	}
	return app.OpenChat(ctx, taskID, chat.ID, true)
}

// stopWhereItRuns closes the chat's window or Orca terminal (in Orca the one its lookup finds,
// not only the one taskdeck last opened) and waits briefly for its agent to exit.
func (app *App) stopWhereItRuns(ctx context.Context, task store.Task, chat store.Chat, place Surface) error {
	if orcaPlace, isOrca := place.(orcaSurface); isOrca {
		if terminal, found := orcaPlace.terminal(ctx, task, chat); found {
			if err := app.Orca.CloseTerminal(ctx, terminal.Handle); err != nil {
				return err
			}
		}
	} else if err := place.Close(ctx, task, chat); err != nil {
		return err
	}
	deadline := time.Now().Add(stopWaitLimit)
	for chat.SessionID != "" && app.isSessionRunning(ctx, chat.SessionID) && time.Now().Before(deadline) {
		time.Sleep(200 * time.Millisecond)
	}
	return nil
}

// chatOrMain loads a task and one of its chats, or its main chat when chatID is "".
func (app *App) chatOrMain(taskID, chatID string) (store.Task, store.Chat, error) {
	if chatID != "" {
		return app.chatByID(taskID, chatID)
	}
	task, err := app.Store.Load(taskID)
	if err != nil {
		return store.Task{}, store.Chat{}, err
	}
	chats, err := app.loadChats(taskID)
	if err != nil {
		return *task, store.Chat{}, err
	}
	main, found := store.MainChat(chats)
	if !found {
		return *task, store.Chat{}, fmt.Errorf("%s has no chat to move", task.Title)
	}
	return *task, main, nil
}
