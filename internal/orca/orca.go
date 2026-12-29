// Package orca drives Orca through its command-line tool: reading workspaces and their agents,
// creating worktrees and terminals, and writing a workspace's comment, status and unread dot.
// Every reply is JSON of the form {"ok": …, "result": …, "error": {"message": …}}.
package orca

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"taskdeck/internal/runner"
)

// Client runs the orca command at Path.
type Client struct {
	Runner runner.Runner
	Path   string
}

// Agent is one agent Orca tracks in a workspace, with the state its hooks report.
type Agent struct {
	AgentType string
	State     string
	PaneKey   string
	UpdatedAt time.Time
}

// Worktree is one Orca workspace backed by a git worktree.
type Worktree struct {
	ID               string
	RepoID           string
	Path             string
	Branch           string
	DisplayName      string
	Comment          string
	WorkspaceStatus  string
	Unread           bool
	ParentWorktreeID string
	Agents           []Agent
}

// Repo is a repository registered in Orca.
type Repo struct {
	ID   string
	Path string
}

// Terminal is one terminal in a workspace. Handles change when Orca restarts, and the title is
// often rewritten by the program inside (Claude Code shows "✳ <name>"), so neither is a lasting
// identity; AgentIdentity names the agent running in it, when Orca knows.
type Terminal struct {
	Handle        string
	Title         string
	WorktreePath  string
	AgentIdentity string
	Connected     bool
}

type reply struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func (client Client) call(ctx context.Context, arguments ...string) (json.RawMessage, error) {
	output, err := client.Runner.Run(ctx, runner.Command{Name: client.Path, Arguments: arguments})
	var parsed reply
	if jsonStart := strings.Index(output, "{"); jsonStart >= 0 {
		_ = json.Unmarshal([]byte(output[jsonStart:]), &parsed)
	}
	if parsed.Error != nil && parsed.Error.Message != "" {
		return nil, errors.New("orca: " + parsed.Error.Message)
	}
	if err != nil {
		return nil, err
	}
	if !parsed.OK {
		return nil, fmt.Errorf("orca %s: unreadable reply", strings.Join(arguments[:min(2, len(arguments))], " "))
	}
	return parsed.Result, nil
}

// Reachable reports whether Orca's runtime answers.
func (client Client) Reachable(ctx context.Context) bool {
	result, err := client.call(ctx, "status", "--json")
	if err != nil {
		return false
	}
	var status struct {
		Runtime struct {
			Reachable bool `json:"reachable"`
		} `json:"runtime"`
	}
	return json.Unmarshal(result, &status) == nil && status.Runtime.Reachable
}

type worktreeJSON struct {
	WorktreeID       string  `json:"worktreeId"`
	ID               string  `json:"id"`
	RepoID           string  `json:"repoId"`
	Path             string  `json:"path"`
	Branch           string  `json:"branch"`
	DisplayName      string  `json:"displayName"`
	Comment          string  `json:"comment"`
	WorkspaceStatus  string  `json:"workspaceStatus"`
	Unread           bool    `json:"unread"`
	ParentWorktreeID *string `json:"parentWorktreeId"`
	Agents           []struct {
		AgentType string `json:"agentType"`
		State     string `json:"state"`
		PaneKey   string `json:"paneKey"`
		UpdatedAt int64  `json:"updatedAt"`
	} `json:"agents"`
}

func (raw worktreeJSON) worktree() Worktree {
	worktree := Worktree{ID: raw.WorktreeID, RepoID: raw.RepoID, Path: raw.Path,
		Branch: strings.TrimPrefix(raw.Branch, "refs/heads/"), DisplayName: raw.DisplayName, Comment: raw.Comment,
		WorkspaceStatus: raw.WorkspaceStatus, Unread: raw.Unread}
	if worktree.ID == "" {
		worktree.ID = raw.ID
	}
	if raw.ParentWorktreeID != nil {
		worktree.ParentWorktreeID = *raw.ParentWorktreeID
	}
	for _, agent := range raw.Agents {
		worktree.Agents = append(worktree.Agents, Agent{AgentType: agent.AgentType, State: agent.State,
			PaneKey: agent.PaneKey, UpdatedAt: time.UnixMilli(agent.UpdatedAt)})
	}
	return worktree
}

// Worktrees lists every workspace with its agents (orca worktree ps).
func (client Client) Worktrees(ctx context.Context) ([]Worktree, error) {
	result, err := client.call(ctx, "worktree", "ps", "--json")
	if err != nil {
		return nil, err
	}
	var listing struct {
		Worktrees []worktreeJSON `json:"worktrees"`
	}
	if err := json.Unmarshal(result, &listing); err != nil {
		return nil, fmt.Errorf("orca worktree ps: %w", err)
	}
	worktrees := make([]Worktree, 0, len(listing.Worktrees))
	for _, raw := range listing.Worktrees {
		worktrees = append(worktrees, raw.worktree())
	}
	return worktrees, nil
}

// Repos lists the repositories registered in Orca.
func (client Client) Repos(ctx context.Context) ([]Repo, error) {
	result, err := client.call(ctx, "repo", "list", "--json")
	if err != nil {
		return nil, err
	}
	var listing struct {
		Repos []Repo `json:"repos"`
	}
	if err := json.Unmarshal(result, &listing); err != nil {
		return nil, fmt.Errorf("orca repo list: %w", err)
	}
	return listing.Repos, nil
}

// CreateWorktreeRequest describes a new worktree: a child of ParentPath's workspace, or with
// NoParent a top-level one.
type CreateWorktreeRequest struct {
	RepoPath    string
	Name        string
	BaseBranch  string
	ParentPath  string
	NoParent    bool
	DisplayName string
	Comment     string
}

// CreateWorktree makes a new branch and worktree through Orca, with the repo's setup policy.
func (client Client) CreateWorktree(ctx context.Context, request CreateWorktreeRequest) (Worktree, error) {
	arguments := []string{"worktree", "create", "--repo", "path:" + request.RepoPath, "--name", request.Name}
	if request.BaseBranch != "" {
		arguments = append(arguments, "--base-branch", request.BaseBranch)
	}
	if request.NoParent {
		arguments = append(arguments, "--no-parent")
	} else if request.ParentPath != "" {
		arguments = append(arguments, "--parent-worktree", "path:"+request.ParentPath)
	}
	arguments = append(arguments, "--setup", "inherit")
	if request.Comment != "" {
		arguments = append(arguments, "--comment", request.Comment)
	}
	result, err := client.call(ctx, append(arguments, "--json")...)
	if err != nil {
		return Worktree{}, err
	}
	var wrapped struct {
		Worktree *worktreeJSON `json:"worktree"`
	}
	var raw worktreeJSON
	if json.Unmarshal(result, &wrapped) == nil && wrapped.Worktree != nil {
		raw = *wrapped.Worktree
	} else {
		_ = json.Unmarshal(result, &raw)
	}
	worktree := raw.worktree()
	if worktree.Path == "" {
		found, ok := client.findCreatedWorktree(ctx, request.Name)
		if !ok {
			return Worktree{}, fmt.Errorf("orca created a workspace named %s but its reply could not be read; "+
				"check Orca's sidebar", request.Name)
		}
		worktree = found
	}
	if request.DisplayName != "" {
		name := request.DisplayName
		if err := client.SetWorktree(ctx, worktree.Path, WorktreeUpdate{DisplayName: &name}); err != nil {
			return worktree, err
		}
		worktree.DisplayName = name
	}
	return worktree, nil
}

// findCreatedWorktree looks up a workspace just created as name, for when Orca's reply to the
// create could not be read: the one whose folder or branch is that name.
func (client Client) findCreatedWorktree(ctx context.Context, name string) (Worktree, bool) {
	worktrees, err := client.Worktrees(ctx)
	if err != nil {
		return Worktree{}, false
	}
	for _, worktree := range worktrees {
		if filepath.Base(worktree.Path) == name || strings.HasSuffix(worktree.Path, "-"+name) || worktree.Branch == name {
			return worktree, true
		}
	}
	return Worktree{}, false
}

// WorktreeUpdate changes a workspace's Orca metadata; nil fields are left as they are.
type WorktreeUpdate struct {
	DisplayName     *string
	Comment         *string
	WorkspaceStatus *string
	Unread          *bool
}

// SetWorktree writes the given fields of the workspace at path.
func (client Client) SetWorktree(ctx context.Context, path string, update WorktreeUpdate) error {
	arguments := []string{"worktree", "set", "--worktree", "path:" + path}
	if update.DisplayName != nil {
		arguments = append(arguments, "--display-name", *update.DisplayName)
	}
	if update.Comment != nil {
		arguments = append(arguments, "--comment", *update.Comment)
	}
	if update.WorkspaceStatus != nil {
		arguments = append(arguments, "--workspace-status", *update.WorkspaceStatus)
	}
	if update.Unread != nil {
		if *update.Unread {
			arguments = append(arguments, "--unread")
		} else {
			arguments = append(arguments, "--read")
		}
	}
	_, err := client.call(ctx, append(arguments, "--json")...)
	return err
}

type terminalJSON struct {
	Handle        string `json:"handle"`
	Title         string `json:"title"`
	WorktreePath  string `json:"worktreePath"`
	AgentIdentity string `json:"agentIdentity"`
	Connected     bool   `json:"connected"`
}

func (raw terminalJSON) terminal() Terminal {
	return Terminal(raw)
}

// Terminals lists the live terminals of the workspace at worktreePath.
func (client Client) Terminals(ctx context.Context, worktreePath string) ([]Terminal, error) {
	result, err := client.call(ctx, "terminal", "list", "--worktree", "path:"+worktreePath, "--json")
	if err != nil {
		return nil, err
	}
	var listing struct {
		Terminals []terminalJSON `json:"terminals"`
	}
	if err := json.Unmarshal(result, &listing); err != nil {
		return nil, fmt.Errorf("orca terminal list: %w", err)
	}
	terminals := make([]Terminal, 0, len(listing.Terminals))
	for _, raw := range listing.Terminals {
		terminals = append(terminals, raw.terminal())
	}
	return terminals, nil
}

// CreateTerminal opens a terminal in the workspace at worktreePath running command, revealing
// it in Orca when focus is set. A reply that names no terminal returns an empty handle: the
// terminal is then found by its agent.
func (client Client) CreateTerminal(ctx context.Context, worktreePath, title string, command []string, focus bool) (Terminal, error) {
	arguments := []string{"terminal", "create", "--worktree", "path:" + worktreePath, "--title", title,
		"--command", ShellCommand(command)}
	if focus {
		arguments = append(arguments, "--focus")
	}
	result, err := client.call(ctx, append(arguments, "--json")...)
	if err != nil {
		return Terminal{}, err
	}
	var wrapped struct {
		Terminal *terminalJSON `json:"terminal"`
	}
	var raw terminalJSON
	if json.Unmarshal(result, &wrapped) == nil && wrapped.Terminal != nil {
		raw = *wrapped.Terminal
	} else {
		_ = json.Unmarshal(result, &raw)
	}
	return raw.terminal(), nil
}

// SwitchTo brings a terminal to the front in Orca.
func (client Client) SwitchTo(ctx context.Context, handle string) error {
	_, err := client.call(ctx, "terminal", "switch", "--terminal", handle, "--json")
	return err
}

// CloseTerminal closes a terminal, stopping what runs in it.
func (client Client) CloseTerminal(ctx context.Context, handle string) error {
	_, err := client.call(ctx, "terminal", "close", "--terminal", handle, "--json")
	return err
}

// ShellCommand quotes each word for a POSIX shell, since Orca types the command into the
// terminal's shell.
func ShellCommand(command []string) string {
	quoted := make([]string, 0, len(command))
	for _, word := range command {
		quoted = append(quoted, "'"+strings.ReplaceAll(word, "'", `'\''`)+"'")
	}
	return strings.Join(quoted, " ")
}

// InFolder runs command in folder, for a terminal of a workspace that contains the folder.
func InFolder(folder string, command []string) []string {
	return append([]string{"sh", "-c", `cd "$0" && exec "$@"`, folder}, command...)
}

// Version is the installed Orca's version, such as "1.4.326".
func (client Client) Version(ctx context.Context) (string, error) {
	output, err := client.Runner.Run(ctx, runner.Command{Name: client.Path, Arguments: []string{"--version"}})
	return strings.TrimSpace(output), err
}

// VersionAtLeast reports whether version (such as "1.4.326") is minimum or newer, comparing
// each dot-separated number in turn.
func VersionAtLeast(version, minimum string) bool {
	have, want := strings.Split(version, "."), strings.Split(minimum, ".")
	for index := range want {
		haveNumber, wantNumber := 0, 0
		if index < len(have) {
			haveNumber, _ = strconv.Atoi(strings.TrimSpace(have[index]))
		}
		wantNumber, _ = strconv.Atoi(want[index])
		if haveNumber != wantNumber {
			return haveNumber > wantNumber
		}
	}
	return true
}
