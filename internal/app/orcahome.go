package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"

	"taskdeck/internal/config"
	"taskdeck/internal/orca"
	"taskdeck/internal/runner"
	"taskdeck/internal/store"
)

// HereVariable is set in the Orca tabs taskdeck opens for itself, so taskdeck there knows it
// runs in Orca.
const HereVariable = "TASKDECK_HERE"

// homeTabTitle names the home's tab in Orca.
const homeTabTitle = "taskdeck home"

// errNoTaskdeckFolder says how to give the home and Ask their place in Orca.
var errNoTaskdeckFolder = errors.New("Add the taskdeck folder to Orca first: run taskdeck orca setup")

// requireTaskdeckFolder checks that Orca lists the taskdeck folder, where the home and Ask live.
func (app *App) requireTaskdeckFolder(ctx context.Context) error {
	repos, err := app.Orca.Repos(ctx)
	if err != nil {
		return err
	}
	for _, repo := range repos {
		if comparablePath(repo.Path) == comparablePath(app.Home) {
			return nil
		}
	}
	return errNoTaskdeckFolder
}

// OrcaSetup adds the taskdeck folder to Orca's left bar, once.
func (app *App) OrcaSetup(ctx context.Context) error {
	if err := app.requireTaskdeckFolder(ctx); !errors.Is(err, errNoTaskdeckFolder) {
		return err
	}
	return app.Orca.AddFolder(ctx, app.Home)
}

// OrcaHome is the terminal handle of the home's tab in the taskdeck folder: the one it was
// opened in, found by its pane, while the home still runs there; otherwise a new tab running
// taskdeck's home, replacing a tab whose home has stopped (q, Ctrl-C or a crash).
func (app *App) OrcaHome(ctx context.Context) (string, error) {
	if err := app.requireTaskdeckFolder(ctx); err != nil {
		return "", err
	}
	state := config.LoadState(app.Home)
	if state.OrcaHomePane != "" {
		if terminals, err := app.Orca.Terminals(ctx, app.Home); err == nil {
			for _, terminal := range terminals {
				if terminal.PaneKey != state.OrcaHomePane {
					continue
				}
				if app.orcaHomeRunning(ctx, state.OrcaHomePID) {
					return terminal.Handle, nil
				}
				_ = app.Orca.CloseTab(ctx, terminal.Handle)
			}
		}
	}
	program, err := os.Executable()
	if err != nil {
		return "", err
	}
	terminal, err := app.Orca.CreateTerminal(ctx, app.Home, homeTabTitle, []string{"env", HereVariable + "=" + store.SurfaceOrca, program, "home"}, false)
	if err != nil {
		return "", err
	}
	return terminal.Handle, config.UpdateState(app.Home, func(state *config.State) { state.OrcaHomePane = terminal.PaneKey })
}

// MarkOrcaHomeRunning records the home that just started in its Orca tab: its process, and
// its tab's pane when known.
func (app *App) MarkOrcaHomeRunning(pid int, pane string) error {
	return config.UpdateState(app.Home, func(state *config.State) {
		state.OrcaHomePID = pid
		if pane != "" {
			state.OrcaHomePane = pane
		}
	})
}

// orcaHomeRunning reports whether pid is a taskdeck process that is still running.
func (app *App) orcaHomeRunning(ctx context.Context, pid int) bool {
	if pid <= 0 || syscall.Kill(pid, 0) != nil {
		return false
	}
	output, err := app.Runner.Run(ctx, runner.Command{Name: "ps", Arguments: []string{"-o", "command=", "-p", strconv.Itoa(pid)}})
	return err == nil && strings.Contains(output, "taskdeck")
}

// WalkOpened is a walkthrough tab: the message for the person and the terminal to focus.
type WalkOpened struct {
	Message  string
	Terminal string
}

// OpenWalkTab shows a chat's walkthrough as a tab of its Orca worktree: the tab it already has,
// found by its pane, or a new one running taskdeck walk --orca, which closes itself when the
// walkthrough ends.
func (app *App) OpenWalkTab(ctx context.Context, taskID, chatID string) (WalkOpened, error) {
	caller, err := app.CallerFor(taskID, chatID)
	if err != nil {
		return WalkOpened{}, err
	}
	folder := valueOr(caller.Chat.Directory, caller.Task.WorkDir())
	home, found := caller.Chat.OrcaHome, caller.Chat.OrcaHome != ""
	if !found {
		home, found = app.orcaHomeFor(ctx, folder)
	}
	if !found {
		return WalkOpened{}, fmt.Errorf("Orca has no workspace for %s; add the folder to Orca, or walk through from the terminal home", folder)
	}
	if caller.Chat.WalkPane != "" {
		if terminals, err := app.Orca.Terminals(ctx, home); err == nil {
			for _, terminal := range terminals {
				if terminal.PaneKey == caller.Chat.WalkPane {
					return WalkOpened{Message: "back to the walkthrough of " + caller.Task.Title, Terminal: terminal.Handle},
						app.Orca.SwitchTo(ctx, terminal.Handle)
				}
			}
		}
	}
	program, err := os.Executable()
	if err != nil {
		return WalkOpened{}, err
	}
	command := []string{program, "walk", "--task", caller.Task.ID, "--chat", caller.Chat.ID, "--orca"}
	if comparablePath(home) != comparablePath(folder) {
		command = orca.InFolder(folder, command)
	}
	terminal, err := app.Orca.CreateTerminal(ctx, home, "⌕ walkthrough", command, true)
	if err != nil {
		return WalkOpened{}, err
	}
	if _, err := app.changeChat(caller.Task.ID, caller.Chat.ID, func(chat *store.Chat) error {
		chat.WalkPane = terminal.PaneKey
		return nil
	}); err != nil {
		return WalkOpened{}, err
	}
	return WalkOpened{Message: "walking through " + caller.Task.Title, Terminal: terminal.Handle}, nil
}

// FinishWalkInOrca runs when a walkthrough tab's Neovim has quit: it goes back to the chat's tab
// when it has one, closes the walkthrough's own tab (ownPane), and forgets it.
func (app *App) FinishWalkInOrca(ctx context.Context, taskID, chatID, ownPane string) error {
	caller, err := app.CallerFor(taskID, chatID)
	if err != nil {
		return err
	}
	if place, found, _ := (orcaSurface{app: app}).find(ctx, caller.Chat); found && !place.chatView {
		_ = app.Orca.SwitchTo(ctx, place.terminal.Handle)
	}
	home := valueOr(caller.Chat.OrcaHome, valueOr(caller.Chat.Directory, caller.Task.WorkDir()))
	if terminals, err := app.Orca.Terminals(ctx, home); err == nil && ownPane != "" {
		for _, terminal := range terminals {
			if terminal.PaneKey == ownPane {
				_ = app.Orca.CloseTab(ctx, terminal.Handle)
			}
		}
	}
	_, err = app.changeChat(caller.Task.ID, caller.Chat.ID, func(chat *store.Chat) error {
		if chat.WalkPane == ownPane || ownPane == "" {
			chat.WalkPane = ""
		}
		return nil
	})
	return err
}

// WalkHere opens the walkthrough of the chat whose folder is the Orca worktree at folder.
func (app *App) WalkHere(ctx context.Context, folder string) (WalkOpened, error) {
	caller, err := app.ResolveCaller("", folder, "")
	if err != nil {
		return WalkOpened{}, errors.New("this worktree is not in taskdeck; press O on the home to bring it in")
	}
	return app.OpenWalkTab(ctx, caller.Task.ID, caller.Chat.ID)
}
