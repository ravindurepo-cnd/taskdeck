package app

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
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
		TurnSnapshots: len(caller.Chat.Snapshots)}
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
		if repoRoot, rootErr := app.repoRootOf(ctx, caller.Task, folder); rootErr == nil {
			base, _, _ = app.resolveBase(ctx, repoRoot, "")
		}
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

// WalkCommand is Neovim opened on the caller's chat folder with the walkthrough plugin from
// pluginDirectory, starting in mode (the picker when mode is ""). The plugin is loaded by a -c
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
		Command:   []string{"nvim", "--cmd", noDebugBridge, "-c", loadWalkPlugin(pluginDirectory), "-c", start},
		Environment: []string{"TASKDECK_WALK_TASK=" + caller.Task.ID, "TASKDECK_WALK_CHAT=" + caller.Chat.ID,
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
