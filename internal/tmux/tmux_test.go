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
	return Client{Runner: fake, Session: "taskdeck", Inside: func() bool { return inside }}, fake
}

func TestFindWindowByTagOrName(t *testing.T) {
	client, _ := clientWith(func(command runner.Command) (string, error) {
		if command.Arguments[0] == "list-windows" {
			return "@1\thome\t\n@4\trenamed-by-hand\t20261205-002900.000\n@5\t20261205-003000.000\t\n", nil
		}
		return "", nil
	}, false)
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
}

func TestFindWindowWithoutSession(t *testing.T) {
	client, fake := clientWith(func(command runner.Command) (string, error) {
		return "", errors.New("no server running")
	}, false)
	if _, found, err := client.FindWindow(context.Background(), "x"); found || err != nil {
		t.Errorf("found = %v, err = %v", found, err)
	}
	if len(fake.Commands()) != 1 {
		t.Errorf("commands = %v", fake.CommandLines())
	}
}

func TestOpenWindowInExistingSessionTagsIt(t *testing.T) {
	client, fake := clientWith(func(command runner.Command) (string, error) {
		if command.Arguments[0] == "new-window" {
			return "@9\n", nil
		}
		return "", nil
	}, true)
	windowID, err := client.OpenWindow(context.Background(), "20261205-002900.000", "/work",
		[]string{"/bin/sh", "-c", "claude"})
	if err != nil || windowID != "@9" {
		t.Fatalf("OpenWindow = %q, %v", windowID, err)
	}
	expected := []string{
		"tmux has-session -t =taskdeck",
		"tmux new-window -d -P -F #{window_id} -t =taskdeck: -n 20261205-002900.000 -c /work /bin/sh -c claude",
		"tmux set-option -w -t @9 @taskdeck_id 20261205-002900.000",
	}
	if strings.Join(fake.CommandLines(), "\n") != strings.Join(expected, "\n") {
		t.Errorf("commands =\n%s", strings.Join(fake.CommandLines(), "\n"))
	}
}

func TestSelectSwitchesClientOnlyInsideTmux(t *testing.T) {
	inside, insideFake := clientWith(func(command runner.Command) (string, error) {
		if command.Arguments[0] == "switch-client" {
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
	if strings.Join(outsideFake.CommandLines(), ",") != "tmux select-window -t @3" {
		t.Errorf("outside commands = %v", outsideFake.CommandLines())
	}
	if outside.AttachCommand() != "tmux attach -t taskdeck" {
		t.Errorf("AttachCommand = %q", outside.AttachCommand())
	}
}
