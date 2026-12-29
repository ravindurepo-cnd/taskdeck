package app

import (
	"fmt"
	"path/filepath"
	"strings"

	"taskdeck/internal/store"
)

// Caller is the task and chat a taskdeck command acts for. Assumed is the sentence to print
// when the chat had to be guessed from the folder.
type Caller struct {
	Task    store.Task
	Chat    store.Chat
	Assumed string
}

// ResolveCaller finds the chat a command runs for: the chat TASKDECK_CHAT names, unless an
// explicit task names another task; else the explicit task's main chat; else the live chat
// working in the current folder, the most recently active one when several share it.
func (app *App) ResolveCaller(environment, directory, explicitTaskID string) (Caller, error) {
	if environment != "" {
		caller, err := app.callerFromEnvironment(environment)
		if explicitTaskID == "" {
			return caller, err
		}
		if resolved, resolveErr := app.Store.Resolve(explicitTaskID); err == nil && resolveErr == nil && resolved == caller.Task.ID {
			return caller, nil
		}
		return app.callerFromTask(explicitTaskID)
	}
	if explicitTaskID != "" {
		return app.callerFromTask(explicitTaskID)
	}
	return app.callerFromDirectory(directory)
}

func (app *App) callerFromEnvironment(environment string) (Caller, error) {
	taskID, chatID, found := strings.Cut(environment, "/")
	if !found || taskID == "" || chatID == "" {
		return Caller{}, fmt.Errorf("%s=%q is not <task>/<chat>", ChatEnvironmentVariable, environment)
	}
	task, err := app.Store.Load(taskID)
	if err != nil {
		return Caller{}, err
	}
	chats, err := app.Store.LoadChats(taskID)
	if err != nil {
		return Caller{}, err
	}
	for _, chat := range chats {
		if chat.ID == chatID {
			return Caller{Task: *task, Chat: chat}, nil
		}
	}
	return Caller{}, fmt.Errorf("task %s has no chat %s", taskID, chatID)
}

func (app *App) callerFromTask(idOrPrefix string) (Caller, error) {
	taskID, err := app.Store.Resolve(idOrPrefix)
	if err != nil {
		return Caller{}, err
	}
	task, err := app.Store.Load(taskID)
	if err != nil {
		return Caller{}, err
	}
	chats, err := app.Store.LoadChats(taskID)
	if err != nil {
		return Caller{}, err
	}
	main, _ := store.MainChat(chats)
	return Caller{Task: *task, Chat: main}, nil
}

func (app *App) callerFromDirectory(directory string) (Caller, error) {
	wanted := comparablePath(directory)
	tasks, _, err := app.Store.List()
	if err != nil {
		return Caller{}, err
	}
	var candidates []Caller
	for _, task := range tasks {
		chats, err := app.Store.LoadChats(task.ID)
		if err != nil {
			continue
		}
		for _, chat := range store.LiveChats(chats) {
			if chat.Directory != "" && comparablePath(chat.Directory) == wanted {
				candidates = append(candidates, Caller{Task: task, Chat: chat})
			}
		}
	}
	switch len(candidates) {
	case 0:
		return Caller{}, fmt.Errorf("no taskdeck chat runs in %s; pass --task <id>", directory)
	case 1:
		return candidates[0], nil
	}
	newest := candidates[0]
	for _, candidate := range candidates[1:] {
		if candidate.Chat.LastActivity.After(newest.Chat.LastActivity) {
			newest = candidate
		}
	}
	newest.Assumed = fmt.Sprintf("Using chat %q of %q (the most recently active in this folder).",
		newest.Chat.Name, newest.Task.Title)
	return newest, nil
}

// comparablePath cleans a path and resolves symlinks when it exists, so /var and /private/var
// name the same folder.
func comparablePath(path string) string {
	cleaned := filepath.Clean(path)
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		return resolved
	}
	return cleaned
}

// CallerFor is a task's chat named by the home screen or the panel; chatID "" is its main chat.
func (app *App) CallerFor(taskID, chatID string) (Caller, error) {
	if chatID == "" {
		return app.callerFromTask(taskID)
	}
	return app.callerFromEnvironment(taskID + "/" + chatID)
}
