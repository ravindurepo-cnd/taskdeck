package app

import (
	"context"
	"fmt"
	"time"

	"taskdeck/internal/store"
)

// defaultStopWaitLimit is how long a move waits for a stopped chat's agent to exit before
// resuming it.
const defaultStopWaitLimit = 3 * time.Second

// stopWaitLimit is defaultStopWaitLimit; tests shorten it.
var stopWaitLimit = defaultStopWaitLimit

// MoveChatHere brings a chat to where chats open from this process (see chosenSurface): it stops
// the chat where it runs and resumes it here, the same conversation. A working or retired chat
// is never moved, and a chat whose agent has not exited yet stays where it was. chatID "" is the
// task's main chat.
func (app *App) MoveChatHere(ctx context.Context, taskID, chatID string) (ResumeResult, error) {
	task, chat, err := app.chatOrMain(taskID, chatID)
	if err != nil {
		return ResumeResult{}, err
	}
	if chat.Retired {
		return ResumeResult{}, fmt.Errorf("%q is retired; restore it first", chat.Name)
	}
	here, own := app.chosenSurface(ctx), app.surfaceFor(ctx, chat)
	if own.Name() == here.Name() {
		return app.OpenChat(ctx, taskID, chat.ID, true)
	}
	if chat.State == store.ChatWorking {
		return ResumeResult{}, fmt.Errorf("%q is working; move it when it stops", chat.Name)
	}
	stopped, err := app.stopWhereItRuns(ctx, task, chat, own)
	if err != nil {
		return ResumeResult{}, err
	}
	if !stopped {
		return ResumeResult{}, fmt.Errorf("%q is still stopping; press m again", chat.Name)
	}
	result, err := app.openChat(ctx, taskID, chat.ID, true, true)
	if err == nil {
		app.logEvent(taskID, "chat_moved", map[string]any{"chat": chat.ID, "from": own.Name(), "to": here.Name()})
	}
	return result, err
}

// stopWhereItRuns closes the chat's window or Orca terminal and waits briefly for its agent to
// exit, reporting whether it has. In Orca a terminal found only by its agent kind is closed only
// when the chat's own session runs, so another conversation in that workspace is never stopped.
func (app *App) stopWhereItRuns(ctx context.Context, task store.Task, chat store.Chat, place Surface) (bool, error) {
	if orcaPlace, isOrca := place.(orcaSurface); isOrca {
		terminal, found := orcaPlace.terminal(ctx, task, chat)
		ownTerminal := found && chat.OrcaTerminal != "" && terminal.Handle == chat.OrcaTerminal
		if found && (ownTerminal || app.isSessionRunning(ctx, chat.SessionID)) {
			if err := app.Orca.CloseTerminal(ctx, terminal.Handle); err != nil {
				return false, err
			}
		}
	} else if err := place.Close(ctx, task, chat); err != nil {
		return false, err
	}
	deadline := time.Now().Add(stopWaitLimit)
	for chat.SessionID != "" && app.isSessionRunning(ctx, chat.SessionID) {
		if !time.Now().Before(deadline) {
			return false, nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return true, nil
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
