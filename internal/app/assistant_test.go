package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"taskdeck/internal/claude/claudetest"
	"taskdeck/internal/config"
	"taskdeck/internal/runner"
	"taskdeck/internal/runner/runnertest"
)

// assistantFixture is a test app inside the workspace whose fake tmux has a home window and
// remembers whether the assistant pane is open.
func assistantFixture(t *testing.T) (*App, *bool) {
	t.Helper()
	application := newTestApp(t)
	application.Tmux.Inside = func() bool { return true }
	open := false
	fakeRunnerOf(application).Respond = func(command runner.Command) (string, error) {
		switch verb, _ := runnertest.TmuxVerb(command); verb {
		case "has-session":
			return "", nil
		case "list-windows":
			return "@0\thome\t\t1\n", nil
		case "list-panes":
			if open {
				return "%1\t\n%7\t1\n", nil
			}
			return "%1\t\n", nil
		case "split-window":
			open = true
			return "%7\n", nil
		case "kill-pane":
			open = false
		}
		return "", nil
	}
	return application, &open
}

func TestAssistantOpensResumesAndCloses(t *testing.T) {
	application, open := assistantFixture(t)
	isOpen, err := application.ToggleAssistant(context.Background())
	if err != nil || !isOpen || !*open {
		t.Fatalf("open = %v, err = %v", isOpen, err)
	}
	split, _ := fakeRunnerOf(application).Find("tmux -L taskdeck split-window -h -l 45%")
	state := config.LoadState(application.Home)
	if valueAfter(split.Arguments, "-c") != application.Home || !strings.Contains(split.String(), "--append-system-prompt") ||
		!strings.HasSuffix(split.String(), "--session-id "+state.AssistantSession) {
		t.Errorf("split = %s", split.String())
	}
	if _, tagged := fakeRunnerOf(application).Find("tmux -L taskdeck set-option -p -t %7 @taskdeck_assistant 1"); !tagged {
		t.Error("assistant pane not tagged")
	}
	if isOpen, _ := application.ToggleAssistant(context.Background()); isOpen || *open {
		t.Error("second toggle did not close the assistant")
	}
	application.Now = func() time.Time { return testNow.Add(10 * time.Minute) }
	_, _ = application.ToggleAssistant(context.Background())
	commands := fakeRunnerOf(application).Commands()
	reopen := commands[len(commands)-2]
	if !strings.HasSuffix(reopen.String(), "--resume "+state.AssistantSession) {
		t.Errorf("reopening within 30 minutes should resume: %s", reopen.String())
	}
}

func TestAssistantClearsAndStartsOverWhenIdle(t *testing.T) {
	application, _ := assistantFixture(t)
	_, _ = application.ToggleAssistant(context.Background())
	first := config.LoadState(application.Home).AssistantSession
	if err := application.ClearAssistant(context.Background()); err != nil {
		t.Fatal(err)
	}
	cleared := config.LoadState(application.Home).AssistantSession
	respawn, ok := fakeRunnerOf(application).Find("tmux -L taskdeck respawn-pane -k -t %7")
	if !ok || cleared == first || !strings.HasSuffix(respawn.String(), "--session-id "+cleared) {
		t.Errorf("clear did not start a new chat: %s", respawn.String())
	}
	claudetest.Write(t, application.ClaudeProjectsRoot, application.Home, cleared,
		claudetest.UserPrompt("make summaries shorter", testNow))
	application.clearIdleAssistant(context.Background())
	if config.LoadState(application.Home).AssistantSession != cleared {
		t.Error("an active assistant was cleared")
	}
	application.Now = func() time.Time { return time.Now().Add(31 * time.Minute) }
	application.clearIdleAssistant(context.Background())
	if config.LoadState(application.Home).AssistantSession == cleared {
		t.Error("an assistant quiet for 31 minutes was not cleared")
	}
}

func TestAssistantNeedsTheWorkspace(t *testing.T) {
	application := newTestApp(t)
	if _, err := application.ToggleAssistant(context.Background()); err == nil ||
		!strings.Contains(err.Error(), "inside the taskdeck workspace") {
		t.Errorf("err = %v", err)
	}
}
