package app

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"taskdeck/internal/orca"
	"taskdeck/internal/store"
)

// orcaSurface runs each chat in a terminal of the Orca workspace for its folder, so Orca tracks
// its agent and Orca's phone app shows it.
type orcaSurface struct {
	app *App
}

func (surface orcaSurface) Name() string { return store.SurfaceOrca }

// terminal finds the chat's Orca terminal: the one it was last opened in, while that terminal
// still exists, else the only terminal running its agent when no other chat shares the folder.
// Orca's handles change when it restarts and agents rewrite tab titles, so neither alone is
// trusted.
func (surface orcaSurface) terminal(ctx context.Context, task store.Task, chat store.Chat) (orca.Terminal, bool) {
	terminals, err := surface.app.Orca.Terminals(ctx, valueOr(chat.OrcaHome, chat.Directory))
	if err != nil {
		return orca.Terminal{}, false
	}
	for _, terminal := range terminals {
		if chat.OrcaTerminal != "" && terminal.Handle == chat.OrcaTerminal {
			return terminal, true
		}
	}
	if !ownsItsWorkspace(chat) {
		return orca.Terminal{}, false
	}
	chats, _ := surface.app.loadChats(task.ID)
	if liveChatsPerDirectory(chats)[comparablePath(chat.Directory)] != 1 {
		return orca.Terminal{}, false
	}
	var running []orca.Terminal
	for _, terminal := range terminals {
		if terminal.AgentIdentity == valueOr(chat.Agent, store.AgentClaude) {
			running = append(running, terminal)
		}
	}
	if len(running) == 1 {
		return running[0], true
	}
	return orca.Terminal{}, false
}

// Holds reports whether the chat has an Orca terminal; an Orca terminal goes away with its agent.
func (surface orcaSurface) Holds(ctx context.Context, task store.Task, chat store.Chat) bool {
	return surface.IsOpen(ctx, task, chat)
}

// IsOpen reports whether the chat's Orca terminal exists.
func (surface orcaSurface) IsOpen(ctx context.Context, task store.Task, chat store.Chat) bool {
	_, found := surface.terminal(ctx, task, chat)
	return found
}

// Open brings the chat's terminal to the front, or opens a terminal running startCommand in the
// Orca workspace for its folder: the folder itself when Orca made it or lists it, else the
// deepest workspace containing it, where the command first changes into the folder.
func (surface orcaSurface) Open(ctx context.Context, task store.Task, chat store.Chat, startCommand []string, focus bool) (OpenedChat, error) {
	if terminal, found := surface.terminal(ctx, task, chat); found {
		if focus {
			if err := surface.app.Orca.SwitchTo(ctx, terminal.Handle); err != nil {
				return OpenedChat{}, err
			}
		}
		return OpenedChat{Description: "existing Orca terminal", Terminal: terminal.Handle, OrcaHome: chat.OrcaHome}, nil
	}
	home, found := chat.Directory, chat.OrcaWorkspace != ""
	if !found {
		home, found = surface.app.orcaHomeFor(ctx, chat.Directory)
	}
	if !found {
		return OpenedChat{}, fmt.Errorf("Orca has no workspace for %s; add the folder to Orca, or open the chat from the terminal home",
			chat.Directory)
	}
	command := startCommand
	if comparablePath(home) != comparablePath(chat.Directory) {
		command = orca.InFolder(chat.Directory, startCommand)
	}
	terminal, err := surface.app.Orca.CreateTerminal(ctx, home, chatWindowTitle(task, chat), command, focus)
	if err != nil {
		return OpenedChat{}, err
	}
	return OpenedChat{Description: "new Orca terminal", Terminal: terminal.Handle, OrcaHome: home}, nil
}

// ownsItsWorkspace reports whether the chat's folder is its Orca workspace, rather than a folder
// inside a workspace other chats and tasks share.
func ownsItsWorkspace(chat store.Chat) bool {
	return chat.OrcaHome == "" || comparablePath(chat.OrcaHome) == comparablePath(chat.Directory)
}

// orcaHomeFor is the Orca workspace for directory: the one whose folder it is, else the deepest
// one containing it. When Orca's list cannot be read, the directory itself is used, as before
// workspaces were looked up.
func (app *App) orcaHomeFor(ctx context.Context, directory string) (string, bool) {
	listContext, cancel := context.WithTimeout(ctx, stateSourceTimeout)
	defer cancel()
	worktrees, err := app.Orca.Worktrees(listContext)
	if err != nil {
		return directory, directory != ""
	}
	wanted, best := comparablePath(directory), ""
	for _, worktree := range worktrees {
		candidate := comparablePath(worktree.Path)
		if candidate == wanted {
			return worktree.Path, true
		}
		if strings.HasPrefix(wanted, strings.TrimSuffix(candidate, string(filepath.Separator))+string(filepath.Separator)) &&
			len(candidate) > len(comparablePath(best)) {
			best = worktree.Path
		}
	}
	return best, best != ""
}

// Close closes the terminal taskdeck last opened the chat in, stopping its agent. A terminal
// found only by its agent is never closed: it may belong to another chat.
func (surface orcaSurface) Close(ctx context.Context, _ store.Task, chat store.Chat) error {
	if chat.OrcaTerminal == "" {
		return nil
	}
	terminals, err := surface.app.Orca.Terminals(ctx, valueOr(chat.OrcaHome, chat.Directory))
	if err != nil {
		return err
	}
	for _, terminal := range terminals {
		if terminal.Handle == chat.OrcaTerminal {
			return surface.app.Orca.CloseTerminal(ctx, terminal.Handle)
		}
	}
	return nil
}
