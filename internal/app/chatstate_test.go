package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"taskdeck/internal/claude"
	"taskdeck/internal/runner"
	"taskdeck/internal/store"
)

// answerStateSources makes the fake runner answer claude agents --json and orca worktree ps
// with the given replies; an empty reply fails that source.
func answerStateSources(application *App, agentsJSON, orcaJSON string) {
	fakeRunnerOf(application).Respond = func(command runner.Command) (string, error) {
		switch {
		case len(command.Arguments) > 0 && command.Arguments[0] == "agents":
			if agentsJSON == "" {
				return "", errors.New("claude agents failed")
			}
			return agentsJSON, nil
		case command.Name == "orca" && len(command.Arguments) > 1 && command.Arguments[1] == "ps":
			if orcaJSON == "" {
				return "", errors.New("orca not running")
			}
			return orcaJSON, nil
		case command.Name == "orca" && len(command.Arguments) > 0 && command.Arguments[0] == "status" && orcaJSON != "":
			return orcaRunning, nil
		}
		return "", nil
	}
}

// orcaRunning is orca status --json while Orca is up.
const orcaRunning = `{"ok":true,"result":{"runtime":{"state":"ready","reachable":true}}}`

func orcaWorktreeWithAgent(path, state string) string {
	return `{"ok":true,"result":{"worktrees":[{"worktreeId":"r::` + path + `","path":"` + path +
		`","agents":[{"agentType":"claude","state":"` + state + `","paneKey":"p"}]}]}}`
}

func TestClaudeAgentsStateWins(t *testing.T) {
	application := newTestApp(t)
	answerStateSources(application,
		`[{"sessionId":"s1","kind":"background","state":"blocked","status":"waiting","waitingFor":"permission prompt"}]`,
		orcaWorktreeWithAgent("/work/a", "working"))
	snapshot := application.takeStateSnapshot(context.Background())
	state := snapshot.stateOf(store.Chat{SessionID: "s1", Directory: "/work/a", Surface: store.SurfaceOrca, Agent: "claude"},
		1, claude.Summary{}, false, testNow)
	if state != (ChatState{State: store.ChatBlocked, WaitingFor: "permission prompt", Source: "claude"}) {
		t.Errorf("state = %+v", state)
	}
}

func TestInteractiveStatusMaps(t *testing.T) {
	for status, want := range map[string]string{"busy": store.ChatWorking, "waiting": store.ChatBlocked, "idle": store.ChatIdle} {
		application := newTestApp(t)
		answerStateSources(application, `[{"sessionId":"s1","kind":"interactive","status":"`+status+`"}]`, "")
		snapshot := application.takeStateSnapshot(context.Background())
		if got := snapshot.stateOf(store.Chat{SessionID: "s1"}, 1, claude.Summary{}, false, testNow); got.State != want {
			t.Errorf("status %s -> %q, want %q", status, got.State, want)
		}
	}
}

func TestBackgroundStatesMap(t *testing.T) {
	for state, want := range map[string]string{"working": store.ChatWorking, "done": store.ChatDone,
		"failed": store.ChatExited, "stopped": store.ChatExited} {
		application := newTestApp(t)
		answerStateSources(application, `[{"sessionId":"s1","kind":"background","state":"`+state+`"}]`, "")
		snapshot := application.takeStateSnapshot(context.Background())
		if got := snapshot.stateOf(store.Chat{SessionID: "s1"}, 1, claude.Summary{}, false, testNow); got.State != want {
			t.Errorf("state %s -> %q, want %q", state, got.State, want)
		}
	}
}

func TestOrcaStateWhenItIsUnambiguous(t *testing.T) {
	application := newTestApp(t)
	answerStateSources(application, `[]`, orcaWorktreeWithAgent("/work/a", "waiting"))
	snapshot := application.takeStateSnapshot(context.Background())
	chat := store.Chat{SessionID: "s1", Directory: "/work/a", Surface: store.SurfaceOrca, Agent: "claude"}
	if state := snapshot.stateOf(chat, 1, claude.Summary{}, false, testNow); state.State != store.ChatBlocked || state.Source != "orca" {
		t.Errorf("state = %+v", state)
	}
	chat.Surface = store.SurfaceTmux
	if state := snapshot.stateOf(chat, 1, claude.Summary{}, false, testNow); state.Source == "orca" {
		t.Errorf("a tmux chat must not take Orca's state: %+v", state)
	}
}

func TestOrcaIgnoredWhenTwoChatsShareTheFolder(t *testing.T) {
	application := newTestApp(t)
	answerStateSources(application, `[]`, orcaWorktreeWithAgent("/work/a", "working"))
	snapshot := application.takeStateSnapshot(context.Background())
	chat := store.Chat{SessionID: "s1", Directory: "/work/a", Surface: store.SurfaceOrca, Agent: "claude"}
	if state := snapshot.stateOf(chat, 2, claude.Summary{}, false, testNow); state.Source != "transcript" {
		t.Errorf("state = %+v", state)
	}
}

func TestTranscriptFallback(t *testing.T) {
	application := newTestApp(t)
	answerStateSources(application, `[]`, "")
	snapshot := application.takeStateSnapshot(context.Background())
	chat := store.Chat{SessionID: "s1"}
	cases := []struct {
		summary claude.Summary
		want    string
	}{
		{claude.Summary{WaitingOnUser: true, LastActivity: testNow.Add(-time.Minute)}, store.ChatDone},
		{claude.Summary{LastActivity: testNow.Add(-time.Minute)}, store.ChatWorking},
		{claude.Summary{LastActivity: testNow.Add(-30 * time.Minute)}, store.ChatIdle},
	}
	for _, testCase := range cases {
		if state := snapshot.stateOf(chat, 1, testCase.summary, true, testNow); state.State != testCase.want || state.Source != "transcript" {
			t.Errorf("summary %+v -> %+v, want %s", testCase.summary, state, testCase.want)
		}
	}
	if state := snapshot.stateOf(chat, 1, claude.Summary{}, false, testNow); state.State != store.ChatIdle {
		t.Errorf("no transcript -> %+v", state)
	}
}

func TestBrokenSourcesFallBack(t *testing.T) {
	application := newTestApp(t)
	answerStateSources(application, "", "")
	snapshot := application.takeStateSnapshot(context.Background())
	chat := store.Chat{SessionID: "s1", Directory: "/work/a", Surface: store.SurfaceOrca, Agent: "claude"}
	summary := claude.Summary{WaitingOnUser: true, LastActivity: testNow}
	if state := snapshot.stateOf(chat, 1, summary, true, testNow); state.State != store.ChatDone || state.Source != "transcript" {
		t.Errorf("state = %+v", state)
	}
}
