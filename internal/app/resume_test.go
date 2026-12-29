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
	"taskdeck/internal/runner/runnertest"
	"taskdeck/internal/store"
)

// fakeTmuxServer answers tmux commands like a server holding the given windows; new windows
// get the next @N. windows maps a task id to a window made before chats were tagged; tagged
// windows record the task and chat each window was set to.
type fakeTmuxServer struct {
	sessionExists bool
	windows       map[string]string
	tagged        []fakeTaggedWindow
	nextWindow    int
	failNewWindow bool
}

type fakeTaggedWindow struct {
	id     string
	taskID string
	chatID string
	walk   string
}

func newFakeTmuxServer() *fakeTmuxServer {
	return &fakeTmuxServer{windows: map[string]string{}, nextWindow: 1}
}

func (server *fakeTmuxServer) taggedWindow(windowID string) *fakeTaggedWindow {
	for index := range server.tagged {
		if server.tagged[index].id == windowID {
			return &server.tagged[index]
		}
	}
	server.tagged = append(server.tagged, fakeTaggedWindow{id: windowID})
	return &server.tagged[len(server.tagged)-1]
}

func (server *fakeTmuxServer) respond(command runner.Command) (string, error) {
	if command.Name != "tmux" {
		return "", nil
	}
	verb, arguments := runnertest.TmuxVerb(command)
	switch verb {
	case "has-session":
		if !server.sessionExists {
			return "", errors.New("tmux has-session: no server running")
		}
	case "list-windows":
		var lines []string
		listed := map[string]bool{}
		for _, window := range server.tagged {
			lines = append(lines, window.id+"\tTitle\t"+window.taskID+"\t\t"+window.chatID+"\t"+window.walk)
			listed[window.id] = true
		}
		for taskID, windowID := range server.windows {
			if !listed[windowID] {
				lines = append(lines, windowID+"\tTitle\t"+taskID+"\t")
			}
		}
		return strings.Join(lines, "\n") + "\n", nil
	case "new-session", "new-window":
		if server.failNewWindow {
			return "", errors.New("tmux new-window: create window failed")
		}
		server.sessionExists = true
		windowID := fmt.Sprintf("@%d", server.nextWindow)
		server.nextWindow++
		return windowID + "\n", nil
	case "set-option":
		if len(arguments) == 5 && arguments[3] == "@taskdeck_id" {
			server.taggedWindow(arguments[2]).taskID = arguments[4]
		}
		if len(arguments) == 5 && arguments[3] == "@taskdeck_chat" {
			server.taggedWindow(arguments[2]).chatID = arguments[4]
		}
		if len(arguments) == 5 && arguments[3] == "@taskdeck_walk" {
			server.taggedWindow(arguments[2]).walk = arguments[4]
		}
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
		"tmux -L taskdeck has-session -t =taskdeck",
		"tmux -L taskdeck has-session -t =taskdeck",
		"tmux -L taskdeck new-session -d -P -F #{window_id} -s taskdeck -n Send update -c " + userHome,
		"tmux -L taskdeck set-option -w -t @1 @taskdeck_id " + task.ID,
		"tmux -L taskdeck set-option -w -t @1 @taskdeck_kind other",
		"tmux -L taskdeck select-window -t @1",
	}
	if strings.Join(fakeRunnerOf(application).CommandLines(), "\n") != strings.Join(expected, "\n") {
		t.Errorf("commands =\n%s", strings.Join(fakeRunnerOf(application).CommandLines(), "\n"))
	}
	if result.AttachCommand != "tmux -L taskdeck attach-session -t =taskdeck" || result.WindowID != "@1" ||
		!strings.Contains(result.Message, "run: tmux -L taskdeck attach-session -t =taskdeck") {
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
	if _, created := fakeRunnerOf(application).Find("tmux -L taskdeck new-"); created {
		t.Error("an existing window should not be recreated")
	}
	if _, ok := fakeRunnerOf(application).Find("tmux -L taskdeck select-window -t @7"); !ok {
		t.Error("window not selected")
	}
	if _, ok := fakeRunnerOf(application).Find("tmux -L taskdeck switch-client -t =taskdeck"); !ok {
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
	command, ok := fakeRunnerOf(application).Find("tmux -L taskdeck new-window")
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
