package tmux

import (
	"context"
	"errors"
	"strings"
	"testing"

	"taskdeck/internal/runner"
	"taskdeck/internal/runner/runnertest"
)

func clientWith(respond func(runner.Command) (string, error), inside bool) (Client, *runnertest.Fake) {
	fake := &runnertest.Fake{Respond: respond}
	return Client{Runner: fake, Socket: "taskdeck", Session: "taskdeck",
		Inside: func() bool { return inside }}, fake
}

func listing(lines ...string) func(runner.Command) (string, error) {
	return func(command runner.Command) (string, error) {
		if verb, _ := runnertest.TmuxVerb(command); verb == "list-windows" {
			return strings.Join(lines, "\n") + "\n", nil
		}
		return "", nil
	}
}

func TestFindWindowByTagOrLegacyName(t *testing.T) {
	client, _ := clientWith(listing(
		"@0\thome\t\t1",
		"@4\tRetry logic\t20261205-002900.000\t",
		"@5\t20261205-003000.000\t\t",
	), false)
	for taskID, expected := range map[string]string{
		"20261205-002900.000": "@4",
		"20261205-003000.000": "@5",
	} {
		windowID, found, err := client.FindWindow(context.Background(), taskID)
		if err != nil || !found || windowID != expected {
			t.Errorf("FindWindow(%s) = %q, %v, %v", taskID, windowID, found, err)
		}
	}
	if _, found, _ := client.FindWindow(context.Background(), "20990101-000000.000"); found {
		t.Error("found a window that does not exist")
	}
	if homeID, found, _ := client.FindHome(context.Background()); !found || homeID != "@0" {
		t.Errorf("FindHome = %q, %v", homeID, found)
	}
}

func TestFindWindowWithoutSession(t *testing.T) {
	client, fake := clientWith(func(runner.Command) (string, error) {
		return "", errors.New("no server running")
	}, false)
	if _, found, err := client.FindWindow(context.Background(), "x"); found || err != nil {
		t.Errorf("found = %v, err = %v", found, err)
	}
	if len(fake.Commands()) != 1 {
		t.Errorf("commands = %v", fake.CommandLines())
	}
}

func TestOpenWindowNamesItAfterTheTitleAndTagsIt(t *testing.T) {
	client, fake := clientWith(func(command runner.Command) (string, error) {
		if verb, _ := runnertest.TmuxVerb(command); verb == "new-window" {
			return "@9\n", nil
		}
		return "", nil
	}, true)
	windowID, err := client.OpenWindow(context.Background(), WindowSpec{
		TaskID: "20261205-002900.000", Title: "Retry   logic", Kind: "code", Dir: "/work",
		Command: []string{"/bin/sh", "-c", "claude"},
	})
	if err != nil || windowID != "@9" {
		t.Fatalf("OpenWindow = %q, %v", windowID, err)
	}
	expected := []string{
		"tmux -L taskdeck has-session -t =taskdeck",
		"tmux -L taskdeck new-window -d -P -F #{window_id} -t =taskdeck: -n Retry logic -c /work /bin/sh -c claude",
		"tmux -L taskdeck set-option -w -t @9 @taskdeck_id 20261205-002900.000",
		"tmux -L taskdeck set-option -w -t @9 @taskdeck_kind code",
	}
	if strings.Join(fake.CommandLines(), "\n") != strings.Join(expected, "\n") {
		t.Errorf("commands =\n%s", strings.Join(fake.CommandLines(), "\n"))
	}
}

func TestStartServerUsesConfigAndEnvironment(t *testing.T) {
	client, fake := clientWith(func(command runner.Command) (string, error) {
		if verb, _ := runnertest.TmuxVerb(command); verb == "new-session" {
			return "@0\n", nil
		}
		return "", nil
	}, false)
	environment := []string{"PATH=/bin", "TASKDECK_HOME=/home/td"}
	if _, err := client.StartServer(context.Background(), "/home/td/tmux.conf", "/home",
		[]string{"/bin/taskdeck", "home"}, environment); err != nil {
		t.Fatal(err)
	}
	start := fake.Commands()[0]
	if start.String() != "tmux -f /home/td/tmux.conf -L taskdeck new-session -d -P -F #{window_id} "+
		"-s taskdeck -n home -c /home /bin/taskdeck home" || strings.Join(start.Env, ",") != strings.Join(environment, ",") {
		t.Errorf("start = %s with %v", start.String(), start.Env)
	}
	if _, ok := fake.Find("tmux -L taskdeck set-option -w -t @0 @taskdeck_home 1"); !ok {
		t.Error("home window not tagged")
	}
}

func TestSelectSwitchesClientOnlyInsideTheWorkspace(t *testing.T) {
	inside, insideFake := clientWith(func(command runner.Command) (string, error) {
		if verb, _ := runnertest.TmuxVerb(command); verb == "switch-client" {
			return "", errors.New("no current client")
		}
		return "", nil
	}, true)
	if err := inside.Select(context.Background(), "@3"); err != nil {
		t.Errorf("a failed switch-client should not fail Select: %v", err)
	}
	if len(insideFake.Commands()) != 2 {
		t.Errorf("inside commands = %v", insideFake.CommandLines())
	}
	outside, outsideFake := clientWith(nil, false)
	_ = outside.Select(context.Background(), "@3")
	if strings.Join(outsideFake.CommandLines(), ",") != "tmux -L taskdeck select-window -t @3" {
		t.Errorf("outside commands = %v", outsideFake.CommandLines())
	}
	if outside.AttachCommand() != "tmux -L taskdeck attach-session -t =taskdeck" {
		t.Errorf("AttachCommand = %q", outside.AttachCommand())
	}
}

func TestIsInsideServer(t *testing.T) {
	t.Setenv("TMUX", "/private/tmp/tmux-501/taskdeck,123,0")
	if !IsInsideServer("taskdeck") || IsInsideServer("default") {
		t.Error("socket name not matched from $TMUX")
	}
	t.Setenv("TMUX", "")
	if IsInsideServer("taskdeck") {
		t.Error("outside tmux reported as inside")
	}
}

func TestDisplayMessageEscapesFormats(t *testing.T) {
	client, fake := clientWith(nil, false)
	_ = client.DisplayMessage(context.Background(), "parked PR #42")
	if fake.CommandLines()[0] != "tmux -L taskdeck display-message -d 4000 parked PR ##42" {
		t.Errorf("command = %s", fake.CommandLines()[0])
	}
}
