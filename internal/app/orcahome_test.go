package app

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"

	"taskdeck/internal/config"
	"taskdeck/internal/runner"
	"taskdeck/internal/store"
)

func orcaHomeFixture(t *testing.T) (*App, *fakeOrcaHost) {
	t.Helper()
	application := newTestApp(t)
	application.Here = store.SurfaceOrca
	host := &fakeOrcaHost{places: map[string]string{}, repos: `{"id":"folder-1","path":"` + application.Home + `"}`}
	fakeRunnerOf(application).Respond = host.respond
	return application, host
}

// homeProcessAnswers makes ps describe pid as a running taskdeck home.
func homeProcessAnswers(application *App, host *fakeOrcaHost) {
	fakeRunnerOf(application).Respond = func(command runner.Command) (string, error) {
		if command.Name == "ps" {
			return "/Users/me/.local/bin/taskdeck home\n", nil
		}
		return host.respond(command)
	}
}

func TestOrcaHomeReusesItsTab(t *testing.T) {
	application, host := orcaHomeFixture(t)
	homeProcessAnswers(application, host)
	state := config.LoadState(application.Home)
	state.OrcaHomePane, state.OrcaHomePID = "tab-h:leaf-h", os.Getpid()
	_ = config.SaveState(application.Home, state)
	host.terminals = `{"handle":"term_home","tabId":"tab-h","leafId":"leaf-h","worktreePath":"` + application.Home + `"}`
	handle, err := application.OrcaHome(context.Background())
	if err != nil || handle != "term_home" {
		t.Errorf("handle = %q, err = %v", handle, err)
	}
	if _, created := ranOrca(application, "terminal create"); created {
		t.Error("a second home tab was made")
	}
}

func TestOrcaHomeCreatesItsTabOnce(t *testing.T) {
	application, host := orcaHomeFixture(t)
	host.created = `{"ok":true,"result":{"terminal":{"handle":"term_new","paneKey":"tab-n:leaf-n"}}}`
	handle, err := application.OrcaHome(context.Background())
	if err != nil || handle != "term_new" {
		t.Fatalf("handle = %q, err = %v", handle, err)
	}
	created, _ := ranOrca(application, "terminal create")
	if valueAfter(created.Arguments, "--worktree") != "path:"+application.Home || valueAfter(created.Arguments, "--title") != "taskdeck home" ||
		!strings.HasSuffix(valueAfter(created.Arguments, "--command"), "'home'") ||
		!strings.HasPrefix(valueAfter(created.Arguments, "--command"), "'env' 'TASKDECK_HERE=orca' ") {
		t.Errorf("create = %s", created.String())
	}
	if pane := config.LoadState(application.Home).OrcaHomePane; pane != "tab-n:leaf-n" {
		t.Errorf("saved pane = %q", pane)
	}
}

func TestOrcaHomeNeedsTheTaskdeckFolder(t *testing.T) {
	application, host := orcaHomeFixture(t)
	host.repos = ""
	if _, err := application.OrcaHome(context.Background()); err == nil || !strings.Contains(err.Error(), "taskdeck orca setup") {
		t.Errorf("err = %v", err)
	}
}

func TestOrcaSetupAddsTheTaskdeckFolderOnce(t *testing.T) {
	application, host := orcaHomeFixture(t)
	if err := application.OrcaSetup(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, added := ranOrca(application, "repo add"); added {
		t.Error("added a folder Orca already has")
	}
	host.repos = ""
	_ = application.OrcaSetup(context.Background())
	if added, found := ranOrca(application, "repo add"); !found || valueAfter(added.Arguments, "--path") != application.Home {
		t.Errorf("commands = %v", fakeRunnerOf(application).CommandLines())
	}
}

func TestAskInOrcaLaunchesAChatInTheTaskdeckFolder(t *testing.T) {
	application, host := orcaHomeFixture(t)
	host.launched = `{"ok":true,"result":{"outcome":{"kind":"structured","sessionId":"ask-1","tabId":"structured-agent-session-ask-1"}}}`
	if err := application.OpenAssistantInOrca(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	launched, found := ranOrca(application, "agent launch")
	if !found || valueAfter(launched.Arguments, "--worktree") != "path:"+application.Home || valueAfter(launched.Arguments, "--prompt") == "" {
		t.Fatalf("commands = %v", fakeRunnerOf(application).CommandLines())
	}
	host.places["ask-1"] = `{"orcaSessionId":"ask-1","kind":"chat","worktreeId":"f::` + application.Home + `"}`
	before := len(fakeRunnerOf(application).Commands())
	if err := application.OpenAssistantInOrca(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	for _, command := range fakeRunnerOf(application).Commands()[before:] {
		if strings.HasPrefix(command.String(), "orca agent launch") {
			t.Error("a second Ask was started while one is open")
		}
	}
}

func TestWalkInOrcaReusesItsTab(t *testing.T) {
	application, task, host, folder := orcaChatFixture(t, nil)
	host.created = `{"ok":true,"result":{"terminal":{"handle":"term_walk","paneKey":"tab-w:leaf-w"}}}`
	opened, err := application.OpenWalkTab(context.Background(), task.ID, "c1")
	if err != nil || opened.Terminal != "term_walk" {
		t.Fatalf("opened = %+v, err = %v", opened, err)
	}
	created, _ := ranOrca(application, "terminal create")
	if !strings.Contains(created.String(), "'--orca'") || valueAfter(created.Arguments, "--worktree") != "path:"+folder {
		t.Errorf("create = %s", created.String())
	}
	if chat := chatsOf(t, application, task.ID)[0]; chat.WalkPane != "tab-w:leaf-w" {
		t.Errorf("chat = %+v", chat)
	}
	host.terminals = `{"handle":"term_walk2","tabId":"tab-w","leafId":"leaf-w","worktreePath":"` + folder + `"}`
	again, err := application.OpenWalkTab(context.Background(), task.ID, "c1")
	if err != nil || again.Terminal != "term_walk2" || !strings.HasPrefix(again.Message, "back to the walkthrough") {
		t.Errorf("again = %+v, err = %v", again, err)
	}
}

func TestWalkInOrcaClosesItsTabWhenTheChatIsGone(t *testing.T) {
	application, task, host, folder := orcaChatFixture(t, func(chat *store.Chat) { chat.WalkPane = "tab-w:leaf-w" })
	host.terminals = `{"handle":"term_walk","tabId":"tab-w","leafId":"leaf-w","worktreePath":"` + folder + `"}`
	if err := application.FinishWalkInOrca(context.Background(), task.ID, "c1", "tab-w:leaf-w"); err != nil {
		t.Fatal(err)
	}
	if closed, found := ranOrca(application, "terminal close"); !found || !strings.Contains(closed.String(), "term_walk --tab") {
		t.Errorf("commands = %v", fakeRunnerOf(application).CommandLines())
	}
	if _, switched := ranOrca(application, "terminal switch"); switched {
		t.Error("switched to a chat that has no tab")
	}
	if chat := chatsOf(t, application, task.ID)[0]; chat.WalkPane != "" {
		t.Errorf("chat = %+v", chat)
	}
}

func TestWalkInOrcaReturnsToTheChat(t *testing.T) {
	application, task, host, folder := orcaChatFixture(t, func(chat *store.Chat) {
		chat.WalkPane, chat.OrcaPane = "tab-w:leaf-w", "tab-c:leaf-c"
	})
	host.terminals = `{"handle":"term_walk","tabId":"tab-w","leafId":"leaf-w","worktreePath":"` + folder + `"},` +
		`{"handle":"term_chat","tabId":"tab-c","leafId":"leaf-c","worktreePath":"` + folder + `"}`
	if err := application.FinishWalkInOrca(context.Background(), task.ID, "c1", "tab-w:leaf-w"); err != nil {
		t.Fatal(err)
	}
	if switched, found := ranOrca(application, "terminal switch"); !found || !strings.Contains(switched.String(), "term_chat") {
		t.Errorf("commands = %v", fakeRunnerOf(application).CommandLines())
	}
}

func TestWalkHereFindsTheChatByFolder(t *testing.T) {
	application, task, host, folder := orcaChatFixture(t, nil)
	host.created = `{"ok":true,"result":{"terminal":{"handle":"term_walk","paneKey":"tab-w:leaf-w"}}}`
	opened, err := application.WalkHere(context.Background(), folder)
	if err != nil || opened.Terminal != "term_walk" {
		t.Errorf("opened = %+v, err = %v", opened, err)
	}
	if chat := chatsOf(t, application, task.ID)[0]; chat.WalkPane == "" {
		t.Error("the walkthrough tab was not kept with the chat")
	}
	if _, err := application.WalkHere(context.Background(), t.TempDir()); err == nil || !strings.Contains(err.Error(), "not in taskdeck") {
		t.Errorf("err = %v", err)
	}
}

func TestAskKeyInTheOrcaHomeOpensAskInOrca(t *testing.T) {
	application, host := orcaHomeFixture(t)
	host.launched = `{"ok":true,"result":{"outcome":{"kind":"structured","sessionId":"ask-2"}}}`
	if _, err := application.ToggleAssistant(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, launched := ranOrca(application, "agent launch"); !launched {
		t.Errorf("commands = %v", fakeRunnerOf(application).CommandLines())
	}
	for _, line := range fakeRunnerOf(application).CommandLines() {
		if strings.HasPrefix(line, "tmux") {
			t.Errorf("used tmux in Orca: %s", line)
		}
	}
}

// stoppedProcess is the id of a process that has already ended.
func stoppedProcess(t *testing.T) int {
	t.Helper()
	process := exec.Command("true")
	if err := process.Run(); err != nil {
		t.Fatal(err)
	}
	return process.Process.Pid
}

func TestOrcaHomeReplacesATabWhoseHomeStopped(t *testing.T) {
	application, host := orcaHomeFixture(t)
	homeProcessAnswers(application, host)
	state := config.LoadState(application.Home)
	state.OrcaHomePane, state.OrcaHomePID = "tab-h:leaf-h", stoppedProcess(t)
	_ = config.SaveState(application.Home, state)
	host.terminals = `{"handle":"term_empty","tabId":"tab-h","leafId":"leaf-h","worktreePath":"` + application.Home + `"}`
	host.created = `{"ok":true,"result":{"terminal":{"handle":"term_new","paneKey":"tab-n:leaf-n"}}}`
	handle, err := application.OrcaHome(context.Background())
	if err != nil || handle != "term_new" {
		t.Fatalf("handle = %q, err = %v", handle, err)
	}
	if closed, found := ranOrca(application, "terminal close"); !found || !strings.Contains(closed.String(), "term_empty --tab") {
		t.Errorf("commands = %v", fakeRunnerOf(application).CommandLines())
	}
	if pane := config.LoadState(application.Home).OrcaHomePane; pane != "tab-n:leaf-n" {
		t.Errorf("saved pane = %q", pane)
	}
}

func TestHomeInOrcaRemembersItsProcessAndTab(t *testing.T) {
	application, _ := orcaHomeFixture(t)
	if err := application.MarkOrcaHomeRunning(4242, "tab-h:leaf-h"); err != nil {
		t.Fatal(err)
	}
	if state := config.LoadState(application.Home); state.OrcaHomePID != 4242 || state.OrcaHomePane != "tab-h:leaf-h" {
		t.Errorf("state = %+v", state)
	}
}
