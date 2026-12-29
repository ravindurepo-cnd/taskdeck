package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"taskdeck/internal/orca"
	"taskdeck/internal/store"
)

// orcaSurface runs each chat as Orca's own: a chat or a terminal agent in the Orca workspace for
// its folder, so Orca tracks it, its phone app shows it, and the person's Chat | CLI setting
// decides how a new one looks.
type orcaSurface struct {
	app *App
}

func (surface orcaSurface) Name() string { return store.SurfaceOrca }

// orcaPlace is where a chat is open in Orca: a terminal, or a tab of Orca's chat view.
type orcaPlace struct {
	terminal orca.Terminal
	chatView bool
	worktree string
}

// find looks for the chat's tab by Orca's lasting ids: its pane key, else its Orca session (which
// also finds a chat-view tab). Chats saved before panes were kept fall back to their handle, which
// is only good until Orca restarts. An error means Orca could not say, so the chat may be open.
func (surface orcaSurface) find(ctx context.Context, chat store.Chat) (orcaPlace, bool, error) {
	home := valueOr(chat.OrcaHome, chat.Directory)
	terminals, listErr := surface.app.Orca.Terminals(ctx, home)
	if listErr == nil {
		for _, terminal := range terminals {
			if (chat.OrcaPane != "" && terminal.PaneKey == chat.OrcaPane) ||
				(chat.OrcaPane == "" && chat.OrcaTerminal != "" && terminal.Handle == chat.OrcaTerminal) {
				return orcaPlace{terminal: terminal, worktree: home}, true, nil
			}
		}
	}
	if chat.OrcaSession == "" {
		if listErr != nil && (chat.OrcaPane != "" || chat.OrcaTerminal != "") {
			return orcaPlace{}, false, errUnreadableTabs(listErr)
		}
		return orcaPlace{}, false, nil
	}
	places, err := surface.app.Orca.AgentPlaces(ctx, chat.OrcaSession)
	if err != nil {
		return orcaPlace{}, false, errUnreadableTabs(err)
	}
	for _, place := range places {
		if place.Kind == "chat" {
			return orcaPlace{chatView: true, worktree: valueOr(place.WorktreePath, home)}, true, nil
		}
		if listErr != nil {
			return orcaPlace{}, false, errUnreadableTabs(listErr)
		}
		for _, terminal := range terminals {
			if terminal.PaneKey == place.PaneKey {
				return orcaPlace{terminal: terminal, worktree: home}, true, nil
			}
		}
		return orcaPlace{}, false, errors.New("Orca shows this chat open, but its tab was not found; try again in a moment")
	}
	return orcaPlace{}, false, nil
}

// errUnreadableTabs says Orca's tabs could not be read, so nothing was opened.
func errUnreadableTabs(err error) error {
	return fmt.Errorf("could not read Orca's tabs (%v); try again in a moment", err)
}

// Holds reports whether the chat has a tab in Orca; when Orca cannot say, it counts as held.
func (surface orcaSurface) Holds(ctx context.Context, _ store.Task, chat store.Chat) bool {
	_, found, err := surface.find(ctx, chat)
	return found || err != nil
}

// IsOpen reports whether the chat has a tab in Orca.
func (surface orcaSurface) IsOpen(ctx context.Context, task store.Task, chat store.Chat) bool {
	return surface.Holds(ctx, task, chat)
}

// Open brings the chat's tab to the front; Orca cannot switch to a chat-view tab by command, so
// for one it shows the chat's worktree. A closed chat with a conversation resumes in a terminal
// (Orca continues conversations only there); a new conversation starts as Orca's own agent, in the
// view the person's setting picks, its Claude session linked once its transcript appears. A
// folder inside a workspace other chats share gets a terminal that first changes into it.
func (surface orcaSurface) Open(ctx context.Context, task store.Task, chat store.Chat, startCommand []string, focus bool) (OpenedChat, error) {
	place, found, err := surface.find(ctx, chat)
	if err != nil {
		return OpenedChat{}, err
	}
	if found {
		if place.chatView {
			_ = surface.app.Orca.ActivateWorktree(ctx, place.worktree)
			return OpenedChat{Existing: true, Description: "in Orca's chat view: click its tab in " + filepath.Base(place.worktree),
				OrcaHome: chat.OrcaHome}, nil
		}
		if focus {
			if err := surface.app.Orca.SwitchTo(ctx, place.terminal.Handle); err != nil {
				return OpenedChat{}, err
			}
		}
		return OpenedChat{Existing: true, Description: "existing Orca terminal", Terminal: place.terminal.Handle,
			OrcaPane: place.terminal.PaneKey, OrcaKind: "terminal", OrcaHome: chat.OrcaHome}, nil
	}
	home, found := chat.Directory, chat.OrcaWorkspace != ""
	if !found {
		home, found = surface.app.orcaHomeFor(ctx, chat.Directory)
	}
	if !found {
		return OpenedChat{}, fmt.Errorf("Orca has no workspace for %s; add the folder to Orca, or open the chat from the terminal home",
			chat.Directory)
	}
	ownFolder := comparablePath(home) == comparablePath(chat.Directory)
	if prompt, fresh := freshStart(startCommand); fresh && ownFolder {
		launched, err := surface.app.Orca.LaunchAgent(ctx, orca.LaunchRequest{Agent: valueOr(chat.Agent, store.AgentClaude),
			WorktreePath: home, Prompt: prompt, Focus: focus})
		if err != nil {
			return OpenedChat{}, err
		}
		return OpenedChat{Description: "new Orca " + launched.Kind, Terminal: launched.Handle, OrcaPane: launched.PaneKey,
			OrcaSession: launched.SessionID, OrcaKind: launched.Kind, OrcaHome: home, SessionPending: true}, nil
	}
	command := startCommand
	if !ownFolder {
		command = orca.InFolder(chat.Directory, startCommand)
	}
	terminal, err := surface.app.Orca.CreateTerminal(ctx, home, chatWindowTitle(task, chat), command, focus)
	if err != nil {
		return OpenedChat{}, err
	}
	return OpenedChat{Description: "new Orca terminal", Terminal: terminal.Handle, OrcaPane: terminal.PaneKey, OrcaKind: "terminal",
		OrcaHome: home}, nil
}

// freshStart reports whether command starts a new conversation (an agent's start command, with
// --session-id) and the first prompt it carries after "--".
func freshStart(command []string) (string, bool) {
	fresh := false
	for index, word := range command {
		if word == "--session-id" {
			fresh = true
		}
		if word == "--" && index+1 < len(command) {
			return command[index+1], fresh
		}
	}
	return "", fresh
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

// Close closes the chat's terminal tab, stopping its agent. A chat-view chat is left to Orca,
// which has no command to close one.
func (surface orcaSurface) Close(ctx context.Context, _ store.Task, chat store.Chat) error {
	place, found, err := surface.find(ctx, chat)
	if err != nil || !found || place.chatView {
		return err
	}
	return surface.app.Orca.CloseTab(ctx, place.terminal.Handle)
}
