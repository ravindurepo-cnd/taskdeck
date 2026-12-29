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
	// IsMain marks a project's own checkout, as opposed to a worktree made from it.
	IsMain bool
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
	// PaneKey ("<tab>:<pane>") and TabID last across Orca restarts, unlike the handle.
	PaneKey string
	TabID   string
}

// AgentSession is a chat or terminal agent Orca lists, by Orca's own session id (not Claude's).
// Kind is "chat" (Orca's chat view) or "terminal"; State is working, blocked, waiting or done.
// A terminal agent has no session id until it first reports to Orca.
type AgentSession struct {
	SessionID    string
	Kind         string
	Agent        string
	State        string
	PaneKey      string
	Title        string
	WorktreePath string
}

// LaunchRequest starts an agent in a workspace, as a chat or a terminal per the person's
// setting; Focus switches Orca to it.
type LaunchRequest struct {
	Agent        string
	WorktreePath string
	Prompt       string
	Focus        bool
}

// Launched is where a launched agent went: a chat (SessionID, TabID) or a terminal (Handle,
// PaneKey).
type Launched struct {
	Kind      string
	SessionID string
	Handle    string
	PaneKey   string
	TabID     string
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
	IsMainWorktree   bool    `json:"isMainWorktree"`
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
		WorkspaceStatus: raw.WorkspaceStatus, Unread: raw.Unread, IsMain: raw.IsMainWorktree}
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
	TabID         string `json:"tabId"`
	LeafID        string `json:"leafId"`
	PaneKey       string `json:"paneKey"`
}

func (raw terminalJSON) terminal() Terminal {
	terminal := Terminal{Handle: raw.Handle, Title: raw.Title, WorktreePath: raw.WorktreePath, AgentIdentity: raw.AgentIdentity,
		Connected: raw.Connected, PaneKey: raw.PaneKey, TabID: raw.TabID}
	if terminal.PaneKey == "" && raw.TabID != "" && raw.LeafID != "" {
		terminal.PaneKey = raw.TabID + ":" + raw.LeafID
	}
	if terminal.TabID == "" {
		terminal.TabID, _, _ = strings.Cut(terminal.PaneKey, ":")
	}
	return terminal
}

type agentSessionJSON struct {
	OrcaSessionID *string `json:"orcaSessionId"`
	Kind          string  `json:"kind"`
	Agent         string  `json:"agent"`
	State         string  `json:"state"`
	WorktreeID    string  `json:"worktreeId"`
	PaneKey       string  `json:"paneKey"`
	Title         string  `json:"title"`
}

func (raw agentSessionJSON) session() AgentSession {
	session := AgentSession{Kind: raw.Kind, Agent: raw.Agent, State: raw.State, PaneKey: raw.PaneKey, Title: raw.Title}
	if raw.OrcaSessionID != nil {
		session.SessionID = *raw.OrcaSessionID
	}
	if _, path, found := strings.Cut(raw.WorktreeID, "::"); found {
		session.WorktreePath = path
	}
	return session
}

// LaunchAgent starts an agent in the workspace at the request's folder, as a chat or a terminal
// per the person's Chat | CLI setting.
func (client Client) LaunchAgent(ctx context.Context, request LaunchRequest) (Launched, error) {
	arguments := []string{"agent", "launch", "--agent", request.Agent, "--worktree", "path:" + request.WorktreePath}
	if request.Prompt != "" {
		arguments = append(arguments, "--prompt", request.Prompt)
	}
	if request.Focus {
		arguments = append(arguments, "--focus")
	}
	result, err := client.call(ctx, append(arguments, "--json")...)
	if err != nil {
		return Launched{}, err
	}
	var launch struct {
		Outcome struct {
			Kind      string `json:"kind"`
			SessionID string `json:"sessionId"`
			Handle    string `json:"handle"`
			PaneKey   string `json:"paneKey"`
			TabID     string `json:"tabId"`
		} `json:"outcome"`
	}
	if err := json.Unmarshal(result, &launch); err != nil {
		return Launched{}, fmt.Errorf("orca agent launch: %w", err)
	}
	outcome := launch.Outcome
	launched := Launched{Kind: outcome.Kind, SessionID: outcome.SessionID, Handle: outcome.Handle, PaneKey: outcome.PaneKey,
		TabID: outcome.TabID}
	if launched.Kind == "structured" {
		launched.Kind = "chat"
	} else {
		launched.TabID, _, _ = strings.Cut(launched.PaneKey, ":")
	}
	return launched, nil
}

// Agents lists the chats and terminal agents in the workspace at worktreePath, or in every
// workspace when worktreePath is empty.
func (client Client) Agents(ctx context.Context, worktreePath string) ([]AgentSession, error) {
	arguments := []string{"agent", "list"}
	if worktreePath != "" {
		arguments = append(arguments, "--worktree", "path:"+worktreePath)
	}
	result, err := client.call(ctx, append(arguments, "--json")...)
	if err != nil {
		return nil, err
	}
	var listing struct {
		Agents []agentSessionJSON `json:"agents"`
	}
	if err := json.Unmarshal(result, &listing); err != nil {
		return nil, fmt.Errorf("orca agent list: %w", err)
	}
	sessions := make([]AgentSession, 0, len(listing.Agents))
	for _, raw := range listing.Agents {
		sessions = append(sessions, raw.session())
	}
	return sessions, nil
}

// AgentPlaces lists where the agent with Orca session id sessionID is open; none when closed.
func (client Client) AgentPlaces(ctx context.Context, sessionID string) ([]AgentSession, error) {
	result, err := client.call(ctx, "agent", "show", "orca_session_id:"+sessionID, "--json")
	if err != nil {
		return nil, err
	}
	var shown struct {
		Places []agentSessionJSON `json:"places"`
	}
	if err := json.Unmarshal(result, &shown); err != nil {
		return nil, fmt.Errorf("orca agent show: %w", err)
	}
	places := make([]AgentSession, 0, len(shown.Places))
	for _, raw := range shown.Places {
		places = append(places, raw.session())
	}
	return places, nil
}

// CloseTab closes a terminal's whole tab, stopping what runs in it.
func (client Client) CloseTab(ctx context.Context, handle string) error {
	_, err := client.call(ctx, "terminal", "close", "--terminal", handle, "--tab", "--json")
	return err
}

// RemoveWorktree removes the Orca worktree at path and deletes its branch when Orca proves it
// merged; force also discards uncommitted and untracked files.
func (client Client) RemoveWorktree(ctx context.Context, path string, force bool) error {
	arguments := []string{"worktree", "rm", "--worktree", "path:" + path}
	if force {
		arguments = append(arguments, "--force")
	}
	_, err := client.call(ctx, append(arguments, "--delete-branch", "--json")...)
	return err
}

// ActivateWorktree asks Orca to open the worktree at path.
func (client Client) ActivateWorktree(ctx context.Context, path string) error {
	_, err := client.call(ctx, "worktree", "activate", "--worktree", "path:"+path, "--json")
	return err
}

// AddFolder adds an ordinary folder to Orca's sidebar as a project.
func (client Client) AddFolder(ctx context.Context, path string) error {
	_, err := client.call(ctx, "repo", "add", "--path", path, "--kind", "folder", "--json")
	return err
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
	terminal := raw.terminal()
	if terminal.PaneKey == "" && terminal.Handle != "" {
		if listed, err := client.Terminals(ctx, worktreePath); err == nil {
			for _, candidate := range listed {
				if candidate.Handle == terminal.Handle {
					terminal.PaneKey, terminal.TabID = candidate.PaneKey, candidate.TabID
				}
			}
		}
	}
	return terminal, nil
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
