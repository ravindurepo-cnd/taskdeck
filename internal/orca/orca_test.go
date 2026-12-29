package orca

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"taskdeck/internal/runner"
	"taskdeck/internal/runner/runnertest"
)

func fixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// clientAnswering returns a client whose fake runner answers every command with reply.
func clientAnswering(reply string, replyErr error) (Client, *runnertest.Fake) {
	fake := &runnertest.Fake{Respond: func(runner.Command) (string, error) { return reply, replyErr }}
	return Client{Runner: fake, Path: "orca"}, fake
}

func lastArguments(t *testing.T, fake *runnertest.Fake) []string {
	t.Helper()
	commands := fake.Commands()
	if len(commands) == 0 {
		t.Fatal("no command ran")
	}
	return commands[len(commands)-1].Arguments
}

func TestReachableReadsTheRuntime(t *testing.T) {
	client, _ := clientAnswering(fixture(t, "status.json"), nil)
	if !client.Reachable(context.Background()) {
		t.Error("a ready runtime should be reachable")
	}
}

func TestUnreachableOrcaIsFalse(t *testing.T) {
	client, _ := clientAnswering("", errors.New("orca: not running"))
	if client.Reachable(context.Background()) {
		t.Error("a failing orca should not be reachable")
	}
}

func TestWorktreesParsesAgentsAndParent(t *testing.T) {
	client, fake := clientAnswering(fixture(t, "worktree-ps.json"), nil)
	worktrees, err := client.Worktrees(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(worktrees) != 2 {
		t.Fatalf("worktrees = %+v", worktrees)
	}
	feature := worktrees[0]
	if feature.Path != "/work/repo-feature" || feature.ID != "repo-1::/work/repo-feature" || feature.Branch != "feature" ||
		feature.ParentWorktreeID != "repo-1::/work/repo" || !feature.Unread || feature.Comment != "testing the fix" ||
		len(feature.Agents) != 1 || feature.Agents[0].State != "done" || feature.Agents[0].AgentType != "claude" {
		t.Errorf("feature = %+v", feature)
	}
	if worktrees[1].ParentWorktreeID != "" {
		t.Errorf("a null parent should read as empty: %+v", worktrees[1])
	}
	if got := lastArguments(t, fake); !reflect.DeepEqual(got, []string{"worktree", "ps", "--json"}) {
		t.Errorf("arguments = %q", got)
	}
}

func TestReposReadsIDAndPath(t *testing.T) {
	client, _ := clientAnswering(fixture(t, "repo-list.json"), nil)
	repos, err := client.Repos(context.Background())
	if err != nil || len(repos) != 2 || repos[0].ID != "repo-1" || repos[0].Path != "/work/repo" {
		t.Errorf("repos = %+v, err = %v", repos, err)
	}
}

func TestCreateWorktreeUsesRepoAndParent(t *testing.T) {
	client, fake := clientAnswering(`{"ok":true,"result":{"worktree":{"id":"repo-1::/work/repo-api-fix","path":"/work/repo-api-fix","branch":"refs/heads/api-fix"}}}`, nil)
	worktree, err := client.CreateWorktree(context.Background(), CreateWorktreeRequest{RepoPath: "/work/repo", Name: "api-fix",
		BaseBranch: "feature", ParentPath: "/work/repo", DisplayName: "api fix", Comment: "split from main"})
	if err != nil || worktree.Path != "/work/repo-api-fix" || worktree.ID != "repo-1::/work/repo-api-fix" || worktree.Branch != "api-fix" {
		t.Errorf("worktree = %+v, err = %v", worktree, err)
	}
	want := []string{"worktree", "create", "--repo", "path:/work/repo", "--name", "api-fix", "--base-branch", "feature",
		"--parent-worktree", "path:/work/repo", "--setup", "inherit", "--comment", "split from main", "--json"}
	commands := fake.Commands()
	if len(commands) != 2 || !reflect.DeepEqual(commands[0].Arguments, want) {
		t.Fatalf("commands = %+v\nwant first %q", commands, want)
	}
	if !reflect.DeepEqual(commands[1].Arguments, []string{"worktree", "set", "--worktree", "path:/work/repo-api-fix",
		"--display-name", "api fix", "--json"}) {
		t.Errorf("display name not written once at creation: %q", commands[1].Arguments)
	}
}

func TestCreateWorktreeWithoutParent(t *testing.T) {
	client, fake := clientAnswering(`{"ok":true,"result":{"id":"repo-1::/work/repo-new","path":"/work/repo-new","branch":"new"}}`, nil)
	worktree, err := client.CreateWorktree(context.Background(), CreateWorktreeRequest{RepoPath: "/work/repo", Name: "new",
		BaseBranch: "main", NoParent: true})
	if err != nil || worktree.Path != "/work/repo-new" {
		t.Errorf("worktree = %+v, err = %v", worktree, err)
	}
	got := strings.Join(lastArguments(t, fake), " ")
	if !strings.Contains(got, "--no-parent") || strings.Contains(got, "--parent-worktree") {
		t.Errorf("arguments = %s", got)
	}
}

func TestSetWorktreeSendsOnlyGivenFields(t *testing.T) {
	client, fake := clientAnswering(`{"ok":true,"result":{}}`, nil)
	comment := "c"
	if err := client.SetWorktree(context.Background(), "/work/x", WorktreeUpdate{Comment: &comment}); err != nil {
		t.Fatal(err)
	}
	if got := lastArguments(t, fake); !reflect.DeepEqual(got, []string{"worktree", "set", "--worktree", "path:/work/x", "--comment", "c", "--json"}) {
		t.Errorf("arguments = %q", got)
	}
	unread, status, name := true, "completed", "Feature"
	_ = client.SetWorktree(context.Background(), "/work/x", WorktreeUpdate{Unread: &unread, WorkspaceStatus: &status, DisplayName: &name})
	got := strings.Join(lastArguments(t, fake), " ")
	if !strings.Contains(got, "--unread") || !strings.Contains(got, "--workspace-status completed") ||
		!strings.Contains(got, "--display-name Feature") || strings.Contains(got, "--read ") {
		t.Errorf("arguments = %s", got)
	}
}

func TestTerminalsListsHandlesAndTitles(t *testing.T) {
	client, fake := clientAnswering(fixture(t, "terminal-list.json"), nil)
	terminals, err := client.Terminals(context.Background(), "/work/repo-feature")
	if err != nil || len(terminals) != 2 || terminals[0].Handle != "term_1" || terminals[0].AgentIdentity != "claude" ||
		terminals[1].Title != "zsh" || terminals[0].WorktreePath != "/work/repo-feature" {
		t.Errorf("terminals = %+v, err = %v", terminals, err)
	}
	if got := lastArguments(t, fake); !reflect.DeepEqual(got, []string{"terminal", "list", "--worktree", "path:/work/repo-feature", "--json"}) {
		t.Errorf("arguments = %q", got)
	}
}

func TestCreateTerminalQuotesTheCommand(t *testing.T) {
	client, fake := clientAnswering(`{"ok":true,"result":{"terminal":{"handle":"term_9","title":"api fix · taskdeck","tabId":"tab-9","leafId":"leaf-9"}}}`, nil)
	terminal, err := client.CreateTerminal(context.Background(), "/work/repo-feature", "api fix · taskdeck",
		[]string{"env", "TASKDECK_CHAT=1/c1", "claude", "--", "it's"}, true)
	if err != nil || terminal.Handle != "term_9" {
		t.Errorf("terminal = %+v, err = %v", terminal, err)
	}
	want := []string{"terminal", "create", "--worktree", "path:/work/repo-feature", "--title", "api fix · taskdeck",
		"--command", `'env' 'TASKDECK_CHAT=1/c1' 'claude' '--' 'it'\''s'`, "--focus", "--json"}
	if got := lastArguments(t, fake); !reflect.DeepEqual(got, want) {
		t.Errorf("arguments = %q\nwant        %q", got, want)
	}
}

func TestSwitchAndCloseTerminal(t *testing.T) {
	client, fake := clientAnswering(`{"ok":true,"result":{}}`, nil)
	_ = client.SwitchTo(context.Background(), "term_1")
	if got := lastArguments(t, fake); !reflect.DeepEqual(got, []string{"terminal", "switch", "--terminal", "term_1", "--json"}) {
		t.Errorf("switch arguments = %q", got)
	}
	_ = client.CloseTerminal(context.Background(), "term_1")
	if got := lastArguments(t, fake); !reflect.DeepEqual(got, []string{"terminal", "close", "--terminal", "term_1", "--json"}) {
		t.Errorf("close arguments = %q", got)
	}
}

func TestAFailedReplyIsAnError(t *testing.T) {
	client, _ := clientAnswering(fixture(t, "failure.json"), nil)
	if err := client.SetWorktree(context.Background(), "/work/missing", WorktreeUpdate{}); err == nil ||
		!strings.Contains(err.Error(), "No worktree matches") {
		t.Errorf("err = %v", err)
	}
}

// clientByVerb answers "<noun> <verb>" commands from replies, and anything else with an empty result.
func clientByVerb(replies map[string]string) (Client, *runnertest.Fake) {
	fake := &runnertest.Fake{Respond: func(command runner.Command) (string, error) {
		if len(command.Arguments) >= 2 {
			if reply, found := replies[command.Arguments[0]+" "+command.Arguments[1]]; found {
				return reply, nil
			}
		}
		return `{"ok":true,"result":{}}`, nil
	}}
	return Client{Runner: fake, Path: "orca"}, fake
}

func TestCreateWorktreeFindsTheWorkspaceWhenTheReplyIsUnreadable(t *testing.T) {
	client, _ := clientByVerb(map[string]string{
		"worktree create": `{"ok":true,"result":{"created":["something new"]}}`,
		"worktree ps": `{"ok":true,"result":{"worktrees":[{"id":"r::/work/repo-other","path":"/work/repo-other","branch":"other"},` +
			`{"id":"r::/work/repo-api-fix","path":"/work/repo-api-fix","branch":"refs/heads/api-fix"}]}}`,
	})
	worktree, err := client.CreateWorktree(context.Background(), CreateWorktreeRequest{RepoPath: "/work/repo", Name: "api-fix",
		BaseBranch: "main", NoParent: true, DisplayName: "api fix"})
	if err != nil || worktree.Path != "/work/repo-api-fix" || worktree.DisplayName != "api fix" {
		t.Errorf("worktree = %+v, err = %v", worktree, err)
	}
}

func TestCreateTerminalWithAnUnreadableReplyIsNotAnError(t *testing.T) {
	client, _ := clientByVerb(map[string]string{"terminal create": `{"ok":true,"result":{"created":true}}`})
	terminal, err := client.CreateTerminal(context.Background(), "/work/repo", "Task", []string{"claude"}, false)
	if err != nil || terminal.Handle != "" {
		t.Errorf("terminal = %+v, err = %v", terminal, err)
	}
}

func TestInFolderStartsTheCommandInTheFolder(t *testing.T) {
	got := InFolder("/w/a b", []string{"claude", "--resume", "s1"})
	want := []string{"sh", "-c", `cd "$0" && exec "$@"`, "/w/a b", "claude", "--resume", "s1"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("InFolder = %q", got)
	}
}

func TestLaunchAgentReadsAChat(t *testing.T) {
	client, fake := clientAnswering(`{"ok":true,"result":{"outcome":{"kind":"structured","sessionId":"8c06","handle":"structured-agent-session-8c06","tabId":"structured-agent-session-8c06"},"worktreeId":"r::/w"}}`, nil)
	launched, err := client.LaunchAgent(context.Background(), LaunchRequest{Agent: "claude", WorktreePath: "/w", Prompt: "go", Focus: true})
	if err != nil || launched.Kind != "chat" || launched.SessionID != "8c06" || launched.TabID != "structured-agent-session-8c06" {
		t.Errorf("launched = %+v, err = %v", launched, err)
	}
	if got := strings.Join(lastArguments(t, fake), " "); got != "agent launch --agent claude --worktree path:/w --prompt go --focus --json" {
		t.Errorf("arguments = %q", got)
	}
}

func TestLaunchAgentReadsATerminal(t *testing.T) {
	client, _ := clientAnswering(`{"ok":true,"result":{"outcome":{"kind":"terminal","handle":"term_fc","paneKey":"a8a8:308a"}}}`, nil)
	launched, err := client.LaunchAgent(context.Background(), LaunchRequest{Agent: "claude", WorktreePath: "/w"})
	if err != nil || launched.Kind != "terminal" || launched.Handle != "term_fc" || launched.PaneKey != "a8a8:308a" || launched.SessionID != "" {
		t.Errorf("launched = %+v, err = %v", launched, err)
	}
}

func TestAgentsListsChatsAndTerminals(t *testing.T) {
	client, fake := clientAnswering(`{"ok":true,"result":{"agents":[{"orcaSessionId":"8c06","kind":"chat","agent":"claude","state":"done","worktreeId":"r::/w","paneKey":"structured-agent-session-8c06:6f35","title":"Greeting"},{"orcaSessionId":null,"kind":"terminal","agent":"claude","state":"working","worktreeId":"r::/w","paneKey":"a8a8:308a","title":"route"}]}}`, nil)
	sessions, err := client.Agents(context.Background(), "/w")
	if err != nil || len(sessions) != 2 {
		t.Fatalf("sessions = %+v, err = %v", sessions, err)
	}
	if sessions[0] != (AgentSession{SessionID: "8c06", Kind: "chat", Agent: "claude", State: "done", PaneKey: "structured-agent-session-8c06:6f35", Title: "Greeting", WorktreePath: "/w"}) {
		t.Errorf("chat = %+v", sessions[0])
	}
	if sessions[1].SessionID != "" || sessions[1].Kind != "terminal" || sessions[1].State != "working" {
		t.Errorf("terminal = %+v", sessions[1])
	}
	if got := strings.Join(lastArguments(t, fake), " "); got != "agent list --worktree path:/w --json" {
		t.Errorf("arguments = %q", got)
	}
}

func TestAgentPlacesIsEmptyWhenClosed(t *testing.T) {
	client, fake := clientAnswering(`{"ok":true,"result":{"orcaSessionId":"8c06","kind":"chat","places":[]}}`, nil)
	places, err := client.AgentPlaces(context.Background(), "8c06")
	if err != nil || len(places) != 0 {
		t.Errorf("places = %+v, err = %v", places, err)
	}
	if got := strings.Join(lastArguments(t, fake), " "); got != "agent show orca_session_id:8c06 --json" {
		t.Errorf("arguments = %q", got)
	}
	open, _ := clientAnswering(`{"ok":true,"result":{"places":[{"orcaSessionId":"8c06","kind":"chat","state":"done","worktreeId":"r::/w","paneKey":"structured-agent-session-8c06:6f35"}]}}`, nil)
	if places, _ := open.AgentPlaces(context.Background(), "8c06"); len(places) != 1 || places[0].Kind != "chat" || places[0].WorktreePath != "/w" {
		t.Errorf("open places = %+v", places)
	}
}

func TestTerminalsCarryPaneKeys(t *testing.T) {
	client, _ := clientAnswering(`{"ok":true,"result":{"terminals":[{"handle":"term_1","tabId":"tab-a","leafId":"leaf-b","worktreePath":"/w","title":"✳ main"}]}}`, nil)
	terminals, err := client.Terminals(context.Background(), "/w")
	if err != nil || len(terminals) != 1 || terminals[0].PaneKey != "tab-a:leaf-b" || terminals[0].TabID != "tab-a" {
		t.Errorf("terminals = %+v, err = %v", terminals, err)
	}
	created, _ := clientAnswering(`{"ok":true,"result":{"terminal":{"handle":"term_2","paneKey":"tab-c:leaf-d"}}}`, nil)
	if terminal, _ := created.CreateTerminal(context.Background(), "/w", "t", []string{"x"}, false); terminal.PaneKey != "tab-c:leaf-d" || terminal.TabID != "tab-c" {
		t.Errorf("created = %+v", terminal)
	}
}

func TestCloseTabAndRemoveWorktreeArguments(t *testing.T) {
	client, fake := clientAnswering(`{"ok":true,"result":{}}`, nil)
	_ = client.CloseTab(context.Background(), "term_1")
	if got := strings.Join(lastArguments(t, fake), " "); got != "terminal close --terminal term_1 --tab --json" {
		t.Errorf("close tab = %q", got)
	}
	_ = client.RemoveWorktree(context.Background(), "/w", false)
	if got := strings.Join(lastArguments(t, fake), " "); got != "worktree rm --worktree path:/w --delete-branch --json" {
		t.Errorf("remove = %q", got)
	}
	_ = client.RemoveWorktree(context.Background(), "/w", true)
	if got := strings.Join(lastArguments(t, fake), " "); got != "worktree rm --worktree path:/w --force --delete-branch --json" {
		t.Errorf("force remove = %q", got)
	}
	_ = client.ActivateWorktree(context.Background(), "/w")
	if got := strings.Join(lastArguments(t, fake), " "); got != "worktree activate --worktree path:/w --json" {
		t.Errorf("activate = %q", got)
	}
}

func TestAddFolderArguments(t *testing.T) {
	client, fake := clientAnswering(`{"ok":true,"result":{}}`, nil)
	if err := client.AddFolder(context.Background(), "/home/.taskdeck"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(lastArguments(t, fake), " "); got != "repo add --path /home/.taskdeck --kind folder --json" {
		t.Errorf("add folder = %q", got)
	}
}

func TestCreateTerminalFindsItsPaneWhenTheReplyHasNone(t *testing.T) {
	client, _ := clientByVerb(map[string]string{
		"terminal create": `{"ok":true,"result":{"terminal":{"handle":"term_9"}}}`,
		"terminal list":   `{"ok":true,"result":{"terminals":[{"handle":"term_9","tabId":"tab-9","leafId":"leaf-9","worktreePath":"/work/repo"}]}}`,
	})
	terminal, err := client.CreateTerminal(context.Background(), "/work/repo", "Task", []string{"claude"}, false)
	if err != nil || terminal.PaneKey != "tab-9:leaf-9" {
		t.Errorf("terminal = %+v, err = %v", terminal, err)
	}
}

func TestWorktreesMarkTheMainCheckout(t *testing.T) {
	client, _ := clientAnswering(fixture(t, "worktree-ps.json"), nil)
	worktrees, err := client.Worktrees(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, worktree := range worktrees {
		if worktree.IsMain != (worktree.Path == "/work/repo") {
			t.Errorf("worktree %s: IsMain = %v", worktree.Path, worktree.IsMain)
		}
	}
}
