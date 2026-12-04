package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"taskdeck/internal/runner"
	"taskdeck/internal/store"
)

// fakeTmuxServer answers tmux commands like a server holding the given windows; new windows
// get the next @N.
type fakeTmuxServer struct {
	sessionExists bool
	windows       map[string]string
	nextWindow    int
	failNewWindow bool
}

func newFakeTmuxServer() *fakeTmuxServer {
	return &fakeTmuxServer{windows: map[string]string{}, nextWindow: 1}
}

func (server *fakeTmuxServer) respond(command runner.Command) (string, error) {
	if command.Name != "tmux" {
		return "", nil
	}
	switch command.Arguments[0] {
	case "has-session":
		if !server.sessionExists {
			return "", errors.New("tmux has-session: no server running")
		}
	case "list-windows":
		var lines []string
		for taskID, windowID := range server.windows {
			lines = append(lines, windowID+"\t"+taskID+"\t"+taskID)
		}
		return strings.Join(lines, "\n") + "\n", nil
	case "new-session", "new-window":
		if server.failNewWindow {
			return "", errors.New("tmux new-window: create window failed")
		}
		server.sessionExists = true
		windowID := fmt.Sprintf("@%d", server.nextWindow)
		server.nextWindow++
		server.windows[valueAfter(command.Arguments, "-n")] = windowID
		return windowID + "\n", nil
	}
	return "", nil
}

func valueAfter(arguments []string, flag string) string {
	for index := 0; index+1 < len(arguments); index++ {
		if arguments[index] == flag {
			return arguments[index+1]
		}
	}
	return ""
}

func TestResumeOutsideTmuxPreparesWindowAndPrintsCommand(t *testing.T) {
	application := newTestApp(t)
	server := newFakeTmuxServer()
	fakeRunnerOf(application).Respond = server.respond
	passedWake := testNow.Add(-time.Hour)
	task := createTask(t, application, store.Task{Title: "Send update", Parked: true, WakeAt: &passedWake})
	result, err := application.Resume(context.Background(), task.ID)
	if err != nil {
		t.Fatal(err)
	}
	userHome, _ := os.UserHomeDir()
	expected := []string{
		"tmux has-session -t =taskdeck",
		"tmux has-session -t =taskdeck",
		"tmux new-session -d -P -F #{window_id} -s taskdeck -n " + task.ID + " -c " + userHome,
		"tmux set-option -w -t @1 @taskdeck_id " + task.ID,
		"tmux select-window -t @1",
	}
	if strings.Join(fakeRunnerOf(application).CommandLines(), "\n") != strings.Join(expected, "\n") {
		t.Errorf("commands =\n%s", strings.Join(fakeRunnerOf(application).CommandLines(), "\n"))
	}
	if result.AttachCommand != "tmux attach -t taskdeck" || result.WindowID != "@1" ||
		!strings.Contains(result.Message, "run: tmux attach -t taskdeck") {
		t.Errorf("result = %+v", result)
	}
	resumed := loadTask(t, application, task.ID)
	if resumed.Parked || resumed.WakeAt != nil || !resumed.LastTouched.Equal(testNow) {
		t.Errorf("resumed = %+v", resumed)
	}
	if eventNames(t, application, task.ID) != "resume" {
		t.Errorf("events = %s", eventNames(t, application, task.ID))
	}
}

func TestResumeSelectsExistingWindowInsideTmux(t *testing.T) {
	application := newTestApp(t)
	application.Tmux.Inside = func() bool { return true }
	server := newFakeTmuxServer()
	fakeRunnerOf(application).Respond = server.respond
	task := createTask(t, application, store.Task{Title: "Review"})
	server.sessionExists = true
	server.windows[task.ID] = "@7"
	result, err := application.Resume(context.Background(), task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, created := fakeRunnerOf(application).Find("tmux new-"); created {
		t.Error("an existing window should not be recreated")
	}
	if _, ok := fakeRunnerOf(application).Find("tmux select-window -t @7"); !ok {
		t.Error("window not selected")
	}
	if _, ok := fakeRunnerOf(application).Find("tmux switch-client -t =taskdeck"); !ok {
		t.Error("client not switched")
	}
	if result.AttachCommand != "" || result.Started != "existing window" {
		t.Errorf("result = %+v", result)
	}
}

func TestResumeOpensWindowInWorktreeAndKeepsFutureWake(t *testing.T) {
	application := newTestApp(t)
	server := newFakeTmuxServer()
	server.sessionExists = true
	fakeRunnerOf(application).Respond = server.respond
	worktree := t.TempDir()
	futureWake := testNow.Add(24 * time.Hour)
	task := createTask(t, application, store.Task{Title: "Code", Kind: store.KindCode,
		Worktree: &worktree, Parked: true, WakeAt: &futureWake})
	if _, err := application.Resume(context.Background(), task.ID); err != nil {
		t.Fatal(err)
	}
	command, ok := fakeRunnerOf(application).Find("tmux new-window")
	if !ok || valueAfter(command.Arguments, "-c") != worktree || valueAfter(command.Arguments, "-t") != "=taskdeck:" {
		t.Errorf("new-window = %v", command)
	}
	resumed := loadTask(t, application, task.ID)
	if resumed.Parked || resumed.WakeAt == nil {
		t.Errorf("resumed = %+v", resumed)
	}
}

func TestResumeFailureLeavesTaskParked(t *testing.T) {
	application := newTestApp(t)
	server := newFakeTmuxServer()
	server.failNewWindow = true
	fakeRunnerOf(application).Respond = server.respond
	task := createTask(t, application, store.Task{Title: "Parked", Parked: true})
	if _, err := application.Resume(context.Background(), task.ID); err == nil {
		t.Fatal("expected an error")
	}
	if !loadTask(t, application, task.ID).Parked {
		t.Error("task unparked although its window failed to open")
	}
}
