package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"taskdeck/internal/orca"
	"taskdeck/internal/store"
	"taskdeck/internal/tmux"
)

// WalkInfo is what a walkthrough needs to know about a chat's folder: where each range starts.
// TicketFrom is where the branch left its base, LastTurnFrom the folder before the agent's last
// turn ("" until two turns were recorded), CommitFrom the last commit.
type WalkInfo struct {
	TaskID        string `json:"taskId"`
	ChatID        string `json:"chatId"`
	Title         string `json:"title"`
	Folder        string `json:"folder"`
	Head          string `json:"head"`
	TicketFrom    string `json:"ticketFrom"`
	LastTurnFrom  string `json:"lastTurnFrom"`
	CommitFrom    string `json:"commitFrom"`
	TurnSnapshots int    `json:"turnSnapshots"`
	SaveFile      string `json:"saveFile"`
}

// WalkSummary is how far a chat's saved walkthrough got, for the home screen.
type WalkSummary struct {
	Saved     bool
	Explained int
	Updated   time.Time
}

// WalkLaunch is how to start Neovim on a walkthrough: in Directory, running Command, with
// Environment added to this process's.
type WalkLaunch struct {
	Directory   string
	Command     []string
	Environment []string
}

// noDebugBridge keeps the owner's claude-dap debugging bridge out of a walkthrough's Neovim, so
// it neither takes over the folder's socket nor is driven by the person's other agents.
const noDebugBridge = "lua package.preload['claude-dap'] = function() return { setup = function() end } end"

// WalkInfo works out the ranges a walkthrough of the caller's chat can show.
func (app *App) WalkInfo(ctx context.Context, caller Caller) (WalkInfo, error) {
	folder := valueOr(caller.Chat.Directory, caller.Task.WorkDir())
	info := WalkInfo{TaskID: caller.Task.ID, ChatID: caller.Chat.ID, Title: caller.Task.Title, Folder: folder,
		TurnSnapshots: len(caller.Chat.Snapshots), SaveFile: app.walkSaveFile(caller.Task.ID, caller.Chat.ID, folder)}
	head, err := app.gitIn(ctx, folder, nil, "rev-parse", "HEAD")
	if err != nil {
		return info, err
	}
	info.Head, info.CommitFrom = head, head
	if count := len(caller.Chat.Snapshots); count >= 2 {
		info.LastTurnFrom = caller.Chat.Snapshots[count-2].Commit
	}
	base := caller.Task.Base
	if base == "" {
		base = app.walkBase(ctx, caller.Task, folder)
	}
	for _, candidate := range []string{base, "origin/" + base} {
		if base == "" {
			break
		}
		if start, mergeErr := app.gitIn(ctx, folder, nil, "merge-base", "HEAD", candidate); mergeErr == nil && start != "" {
			info.TicketFrom = start
			break
		}
	}
	return info, nil
}

// walkSaveFile is where a walkthrough is saved: under the task and chat, or for a folder no task
// knows, under a name made from the folder.
func (app *App) walkSaveFile(taskID, chatID, folder string) string {
	if taskID != "" {
		return filepath.Join(app.Home, "walkthroughs", taskID, valueOr(chatID, "main")+".json")
	}
	sum := sha256.Sum256([]byte(folder))
	return filepath.Join(app.Home, "walkthroughs", "folders", hex.EncodeToString(sum[:8])+".json")
}

// WalkSummary reads how far the saved walkthrough of a chat got.
func (app *App) WalkSummary(taskID, chatID string) WalkSummary {
	data, err := os.ReadFile(app.walkSaveFile(taskID, chatID, ""))
	if err != nil {
		return WalkSummary{}
	}
	var saved struct {
		Explained int    `json:"explained"`
		Updated   string `json:"updated"`
	}
	if json.Unmarshal(data, &saved) != nil {
		return WalkSummary{}
	}
	updated, _ := time.Parse(time.RFC3339, saved.Updated)
	return WalkSummary{Saved: true, Explained: saved.Explained, Updated: updated.Local()}
}

// WalkCallerFor is the chat a walkthrough started in folder is for: the chat taskdeck knows
// there, else a stand-in for the folder's repository, so any repository can be walked through
// (without the agent's last turn, which only taskdeck's chats record).
func (app *App) WalkCallerFor(folder string) (Caller, error) {
	if caller, err := app.ResolveCaller(os.Getenv(ChatEnvironmentVariable), folder, ""); err == nil {
		return caller, nil
	}
	root, err := app.gitIn(context.Background(), folder, nil, "rev-parse", "--show-toplevel")
	if err != nil || root == "" {
		return Caller{}, errors.New("this folder is not in a git repository")
	}
	return Caller{Task: store.Task{Title: filepath.Base(root)}, Chat: store.Chat{Directory: root}}, nil
}

// walkBase is the branch a task's work started from when the task did not record one: the
// repository's configured or default branch, else a local main or master.
func (app *App) walkBase(ctx context.Context, task store.Task, folder string) string {
	repoRoot := folder
	if task.ID != "" {
		if root, err := app.repoRootOf(ctx, task, folder); err == nil {
			repoRoot = root
		}
	}
	if base, _, err := app.resolveBase(ctx, repoRoot, ""); err == nil {
		return base
	}
	for _, candidate := range []string{"main", "master"} {
		if _, err := app.gitIn(ctx, folder, nil, "rev-parse", "--verify", "--quiet", "refs/heads/"+candidate); err == nil {
			return candidate
		}
	}
	return ""
}

// WalkCommand is Neovim opened on the caller's chat folder with the walkthrough plugin from
// pluginDirectory, starting in mode (the picker when mode is ""). TASKDECK_WALK_LAUNCHED tells
// the plugin this Neovim is only for the walkthrough, so closing it quits Neovim. A file another
// Neovim has open is shown without the swap-file question (shortmess A): a walkthrough reads. The plugin is loaded by a -c
// command, after the person's config: plugin managers such as lazy.nvim reset the runtime path
// during startup, which would drop a folder added earlier.
func (app *App) WalkCommand(caller Caller, mode, pluginDirectory string) (WalkLaunch, error) {
	taskdeckProgram, err := os.Executable()
	if err != nil {
		return WalkLaunch{}, err
	}
	start := "TaskdeckWalk"
	if mode != "" {
		start += " " + mode
	}
	return WalkLaunch{
		Directory: valueOr(caller.Chat.Directory, caller.Task.WorkDir()),
		Command: []string{"nvim", "--cmd", noDebugBridge, "--cmd", "set shortmess+=A", "-c", loadWalkPlugin(pluginDirectory),
			"-c", start},
		Environment: []string{"TASKDECK_WALK_LAUNCHED=1", "TASKDECK_WALK_TASK=" + caller.Task.ID, "TASKDECK_WALK_CHAT=" + caller.Chat.ID,
			"TASKDECK_WALK_TASKDECK=" + taskdeckProgram, "TASKDECK_WALK_CLAUDE=" + app.claudePath()},
	}, nil
}

// loadWalkPlugin is the Lua that puts the plugin on the runtime and module paths and defines its
// :TaskdeckWalk command.
func loadWalkPlugin(pluginDirectory string) string {
	quoted := "[==[" + pluginDirectory + "]==]"
	return "lua vim.opt.rtp:prepend(" + quoted + "); package.path = " + quoted + " .. '/lua/?.lua;' .. " + quoted +
		" .. '/lua/?/init.lua;' .. package.path; dofile(" + quoted + " .. '/plugin/taskdeck-walk.lua')"
}

// InstallWalkPlugin writes the walkthrough plugin's files (files holds them under nvim-plugin/,
// tests left out) to <taskdeck home>/nvim/taskdeck-walk, rewriting only files that changed, and
// returns that folder.
func InstallWalkPlugin(files fs.FS, taskdeckHome string) (string, error) {
	target := filepath.Join(taskdeckHome, "nvim", "taskdeck-walk")
	err := fs.WalkDir(files, "nvim-plugin", func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || entry.IsDir() {
			return walkErr
		}
		relative := strings.TrimPrefix(path, "nvim-plugin/")
		if strings.HasPrefix(relative, "test/") {
			return nil
		}
		data, err := fs.ReadFile(files, path)
		if err != nil {
			return err
		}
		destination := filepath.Join(target, filepath.FromSlash(relative))
		if existing, err := os.ReadFile(destination); err == nil && string(existing) == string(data) {
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
			return err
		}
		return writeFileAtomically(destination, string(data))
	})
	return target, err
}

// walkWindowKind tags a walkthrough's tmux window. Its task tag stays empty, so looking up the
// task's own chat windows never finds a walkthrough.
const walkWindowKind = "walk"

// OpenWalk shows the walkthrough of a chat's folder (chatID "" is the task's main chat) where the
// person is: an Orca terminal in Orca, else a window of taskdeck's tmux session, running
// `taskdeck walk` for that chat. A walkthrough of that chat already open is brought back
// instead of starting another.
func (app *App) OpenWalk(ctx context.Context, taskID, chatID string) (string, error) {
	caller, err := app.CallerFor(taskID, chatID)
	if err != nil {
		return "", err
	}
	program, err := os.Executable()
	if err != nil {
		return "", err
	}
	folder := valueOr(caller.Chat.Directory, caller.Task.WorkDir())
	if folder == "" {
		return "", errors.New(caller.Task.Title + " has no folder to walk through")
	}
	command := []string{program, "walk", "--task", caller.Task.ID, "--chat", caller.Chat.ID}
	title := "⌕ " + caller.Task.Title
	back := "back to the walkthrough of " + caller.Task.Title
	if app.chosenSurface(ctx).Name() == store.SurfaceOrca {
		home, found := app.orcaHomeFor(ctx, folder)
		if !found {
			return "", errors.New("Orca has no workspace for " + folder + "; add the folder to Orca, or walk through from the terminal home")
		}
		if terminals, err := app.Orca.Terminals(ctx, home); err == nil {
			for _, terminal := range terminals {
				if terminal.Title == title {
					return back, app.Orca.SwitchTo(ctx, terminal.Handle)
				}
			}
		}
		if _, err := app.Orca.CreateTerminal(ctx, home, title, orca.InFolder(folder, command), true); err != nil {
			return "", err
		}
		return "walking through " + caller.Task.Title, nil
	}
	walk := caller.Task.ID + "/" + caller.Chat.ID
	if windowID, found, _ := app.Tmux.FindWalkWindow(ctx, walk); found {
		return back, app.Tmux.Select(ctx, windowID)
	}
	if err := app.PrepareWorkspace(ctx); err != nil {
		return "", err
	}
	windowID, err := app.Tmux.OpenWindow(ctx, tmux.WindowSpec{Title: title, Kind: walkWindowKind, Dir: folder, Command: command,
		Walk: walk})
	if err != nil {
		return "", err
	}
	return "walking through " + caller.Task.Title, app.Tmux.Select(ctx, windowID)
}
