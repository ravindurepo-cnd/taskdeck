package workspace

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"taskdeck/internal/runner"
	"taskdeck/internal/runner/runnertest"
	"taskdeck/internal/tmux"
)

// fakeServer is a tmux server that either runs (with or without a home window) or not.
type fakeServer struct {
	running bool
	hasHome bool
}

func (server *fakeServer) respond(command runner.Command) (string, error) {
	verb, _ := runnertest.TmuxVerb(command)
	switch verb {
	case "has-session":
		if !server.running {
			return "", errors.New("no server running")
		}
	case "list-windows":
		if server.hasHome {
			return "@0\thome\t\t1\n@3\tRetry logic\t20261205-002900.000\t\n", nil
		}
		return "@3\tRetry logic\t20261205-002900.000\t\n", nil
	case "new-session":
		server.running, server.hasHome = true, true
		return "@0\n", nil
	case "new-window":
		server.hasHome = true
		return "@7\n", nil
	}
	return "", nil
}

type launch struct {
	binary      string
	arguments   []string
	environment []string
}

func newTestWorkspace(t *testing.T, server *fakeServer, inside bool) (Workspace, *runnertest.Fake, *launch) {
	t.Helper()
	fake := &runnertest.Fake{Respond: server.respond}
	attached := &launch{}
	return Workspace{
		Tmux: tmux.Client{Runner: fake, Socket: "taskdeck", Session: "taskdeck",
			Inside: func() bool { return inside }},
		Home:       t.TempDir(),
		Executable: "/opt/task deck/taskdeck",
		Mouse:      true,
		Environ: func() []string {
			return []string{"PATH=/bin", "TMUX=/tmp/tmux-501/default,1,0", "CLAUDECODE=1",
				"CLAUDE_CODE_SESSION_ID=x", "CLAUDE_EFFORT=high", "CLAUDE_CONFIG_DIR=/c", "ORCA_PANE_KEY=p", "ORCA_AGENT_HOOK_PORT=9"}
		},
		LookPath: func(string) (string, error) { return "/opt/homebrew/bin/tmux", nil },
		Exec: func(binary string, arguments, environment []string) error {
			*attached = launch{binary: binary, arguments: arguments, environment: environment}
			return nil
		},
	}, fake, attached
}

func TestOpenStartsServerWithHomeAndAttaches(t *testing.T) {
	server := &fakeServer{}
	workspace, fake, attached := newTestWorkspace(t, server, false)
	if err := workspace.Open(context.Background()); err != nil {
		t.Fatal(err)
	}
	start, ok := fake.Find("tmux -f " + workspace.ConfigPath() + " -L taskdeck new-session")
	if !ok || !strings.HasSuffix(start.String(), "-n home -c "+userHome()+" /opt/task deck/taskdeck home") {
		t.Fatalf("server not started with home: %v", fake.CommandLines())
	}
	environment := strings.Join(start.Env, " ")
	if strings.Contains(environment, "CLAUDECODE") || strings.Contains(environment, "CLAUDE_CODE_") ||
		strings.Contains(environment, "CLAUDE_EFFORT") ||
		strings.Contains(environment, "TMUX=") || !strings.Contains(environment, "CLAUDE_CONFIG_DIR=/c") ||
		!strings.Contains(environment, "ORCA_PANE_KEY=p") ||
		!strings.Contains(environment, "TASKDECK_HOME="+workspace.Home) {
		t.Errorf("server environment = %v", start.Env)
	}
	if _, ok := fake.Find("tmux -L taskdeck select-window -t @0"); !ok {
		t.Error("home not selected")
	}
	if attached.binary != "/opt/homebrew/bin/tmux" ||
		strings.Join(attached.arguments, " ") != "tmux -L taskdeck attach-session -t =taskdeck" ||
		strings.Contains(strings.Join(attached.environment, " "), "TMUX=") {
		t.Errorf("attach = %+v", attached)
	}
}

func TestOpenReusesRunningServerAndRestoresHome(t *testing.T) {
	server := &fakeServer{running: true}
	workspace, fake, attached := newTestWorkspace(t, server, false)
	if err := workspace.Open(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, started := fake.Find("tmux -f"); started {
		t.Error("a running server was started again")
	}
	if _, ok := fake.Find("tmux -L taskdeck source-file " + workspace.ConfigPath()); !ok {
		t.Error("config not reloaded")
	}
	homeWindow, ok := fake.Find("tmux -L taskdeck new-window -b -d")
	if !ok || !strings.Contains(homeWindow.String(), "-t =taskdeck:^ -n home") {
		t.Errorf("home not restored in front: %v", fake.CommandLines())
	}
	if attached.binary == "" {
		t.Error("not attached")
	}
}

func TestOpenInsideTheWorkspaceOnlyGoesHome(t *testing.T) {
	server := &fakeServer{running: true, hasHome: true}
	workspace, fake, attached := newTestWorkspace(t, server, true)
	if err := workspace.Open(context.Background()); err != nil {
		t.Fatal(err)
	}
	if attached.binary != "" {
		t.Error("attached from inside the workspace")
	}
	if _, ok := fake.Find("tmux -L taskdeck select-window -t @0"); !ok {
		t.Error("home not selected")
	}
}

func TestConfigHasClickableBarAndKeys(t *testing.T) {
	workspace, _, _ := newTestWorkspace(t, &fakeServer{}, false)
	if err := workspace.WriteConfig(); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(workspace.ConfigPath())
	config := string(data)
	for _, expected := range []string{
		"set -g mouse on",
		"#[range=user|home]",
		"#[range=user|park]",
		"#[range=user|done]",
		"#{@taskdeck_needs}",
		`bind-key h run-shell -b "'/opt/task deck/taskdeck' bar home"`,
		`bind-key a run-shell -b "'/opt/task deck/taskdeck' bar ask"`,
		`bind-key P run-shell -b "'/opt/task deck/taskdeck' bar park '#{@taskdeck_id}'"`,
		`bind-key W run-shell -b "'/opt/task deck/taskdeck' bar walk '#{@taskdeck_id}' '#{@taskdeck_chat}'"`,
		"#[range=user|walk]",
		`#{==:#{mouse_status_range},walk}`,
		"bind-key -n MouseDown1Status {",
		`#{==:#{mouse_status_range},done}`,
		`confirm-before -p "Done: archive this task and close its chat? (y/n)"`,
		"set -s extended-keys on",
		"set -g allow-passthrough on",
		`set -g update-environment "DISPLAY SSH_AUTH_SOCK SSH_CONNECTION TERM_PROGRAM ` +
			`TERM_PROGRAM_VERSION COLORTERM ORCA_AGENT_HOOK_PORT ORCA_PANE_KEY"`,
	} {
		if !strings.Contains(config, expected) {
			t.Errorf("tmux.conf lacks %q", expected)
		}
	}
	workspace.Mouse = false
	_ = workspace.WriteConfig()
	data, _ = os.ReadFile(workspace.ConfigPath())
	if strings.Contains(string(data), "MouseDown1Status") || !strings.Contains(string(data), "set -g mouse off") {
		t.Error("mouse: false still binds clicks")
	}
}
