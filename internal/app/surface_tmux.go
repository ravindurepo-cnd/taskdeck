package app

import (
	"context"

	"taskdeck/internal/store"
	"taskdeck/internal/tmux"
)

// tmuxSurface runs each chat in its own window of taskdeck's private tmux workspace, tagged with
// its task and chat.
type tmuxSurface struct {
	app *App
}

func (surface tmuxSurface) Name() string { return store.SurfaceTmux }

func (surface tmuxSurface) window(ctx context.Context, task store.Task, chat store.Chat) (string, bool) {
	windowID, found, err := surface.app.Tmux.FindChatWindow(ctx, task.ID, chat.ID, chat.Main)
	return windowID, found && err == nil
}

// Holds reports whether the chat has a window.
func (surface tmuxSurface) Holds(ctx context.Context, task store.Task, chat store.Chat) bool {
	_, found := surface.window(ctx, task, chat)
	return found
}

// IsOpen reports whether the chat's window exists and its agent still runs in it.
func (surface tmuxSurface) IsOpen(ctx context.Context, task store.Task, chat store.Chat) bool {
	windowID, found := surface.window(ctx, task, chat)
	return found && !surface.app.chatHasEnded(ctx, task, windowID)
}

// Open selects the chat's window, restarting the agent in it when it has ended, or opens a new
// window running startCommand. The window keeps a shell after the agent exits.
func (surface tmuxSurface) Open(ctx context.Context, task store.Task, chat store.Chat, startCommand []string, focus bool) (OpenedChat, error) {
	app := surface.app
	directory := valueOr(chat.Directory, app.workDirOrHome(task))
	command := app.keepWindowOpen(startCommand)
	windowID, found := surface.window(ctx, task, chat)
	opened := OpenedChat{Description: "existing window"}
	switch {
	case found && app.chatHasEnded(ctx, task, windowID):
		if err := app.Tmux.RespawnWindow(ctx, windowID, directory, command); err != nil {
			return OpenedChat{}, err
		}
		opened.Description = "new window"
	case !found:
		if err := app.PrepareWorkspace(ctx); err != nil {
			return OpenedChat{}, err
		}
		var err error
		windowID, err = app.Tmux.OpenWindow(ctx, tmux.WindowSpec{TaskID: task.ID, ChatID: chat.ID,
			Title: chatWindowTitle(task, chat), Kind: task.Kind, Dir: directory, Command: command})
		if err != nil {
			return OpenedChat{}, err
		}
		opened.Description = "new window"
	}
	opened.WindowID = windowID
	if focus {
		if err := app.Tmux.Select(ctx, windowID); err != nil {
			return opened, err
		}
	}
	return opened, nil
}

// Close closes the chat's window, stopping its agent.
func (surface tmuxSurface) Close(ctx context.Context, task store.Task, chat store.Chat) error {
	if windowID, found := surface.window(ctx, task, chat); found {
		return surface.app.Tmux.KillWindow(ctx, windowID)
	}
	return nil
}

// keepWindowOpen runs command and then a login shell, so a window stays usable after the agent
// exits.
func (app *App) keepWindowOpen(command []string) []string {
	return append([]string{"/bin/sh", "-c", keepWindowOpenScript, "taskdeck"}, command...)
}
