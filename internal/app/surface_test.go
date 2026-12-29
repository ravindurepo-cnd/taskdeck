package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"taskdeck/internal/claude/claudetest"
	"taskdeck/internal/runner"
	"taskdeck/internal/store"
)

// twoChatsOnSurface is a code task with a main chat and an "api fix" sub-chat in its own folder,
// both on surface, with quiet transcripts on disk.
func twoChatsOnSurface(t *testing.T, application *App, surface string) (*store.Task, string) {
	t.Helper()
	mainFolder, subFolder := t.TempDir(), t.TempDir()
	task := taskWithChats(t, application, "Track 860",
		store.Chat{ID: "c1", Name: "main", Main: true, Agent: store.AgentClaude, SessionID: firstSessionID,
			Directory: mainFolder, Surface: surface},
		store.Chat{ID: "c2", Name: "api fix", Agent: store.AgentClaude, SessionID: secondSessionID,
			Directory: subFolder, Surface: surface, ParentChat: "c1"})
	task.Worktree = &mainFolder
	_ = application.Store.Save(task)
	for folder, sessionID := range map[string]string{mainFolder: firstSessionID, subFolder: secondSessionID} {
		ageTranscript(t, claudetest.Write(t, application.ClaudeProjectsRoot, folder, sessionID,
			claudetest.UserPrompt("go", testNow.Add(-time.Hour)), claudetest.AgentText("done", testNow.Add(-time.Hour), "end_turn")))
	}
	return task, subFolder
}

// answerOrcaAndTmux answers orca commands with orcaReply (status with orcaUp) and tmux commands
// like server.
func answerOrcaAndTmux(application *App, server *fakeTmuxServer, orcaUp bool, terminalList string) {
	fakeRunnerOf(application).Respond = func(command runner.Command) (string, error) {
		if command.Name != "orca" {
			return server.respond(command)
		}
		switch strings.Join(command.Arguments[:2], " ") {
		case "status --json":
			if !orcaUp {
				return "", errors.New("orca: not running")
			}
			return `{"ok":true,"result":{"runtime":{"reachable":true}}}`, nil
		case "terminal list":
			return terminalList, nil
		case "worktree ps":
			return "", errors.New("not asked in these tests")
		case "terminal create":
			return `{"ok":true,"result":{"terminal":{"handle":"term_new","title":"x"}}}`, nil
		}
		return `{"ok":true,"result":{}}`, nil
	}
}

func TestOpenMainChatResumesInTmux(t *testing.T) {
	application := newTestApp(t)
	server := newFakeTmuxServer()
	answerOrcaAndTmux(application, server, false, "")
	task, _ := twoChatsOnSurface(t, application, store.SurfaceTmux)
	if _, err := application.OpenChat(context.Background(), task.ID, "c1", true); err != nil {
		t.Fatal(err)
	}
	window, _ := fakeRunnerOf(application).Find("tmux -L taskdeck new-session")
	if !strings.Contains(window.String(), "env TASKDECK_CHAT="+task.ID+"/c1 ") ||
		!strings.HasSuffix(window.String(), "--resume "+firstSessionID) {
		t.Errorf("window = %s", window.String())
	}
	if _, tagged := fakeRunnerOf(application).Find("tmux -L taskdeck set-option -w -t @1 @taskdeck_chat c1"); !tagged {
		t.Errorf("window not tagged with its chat: %v", fakeRunnerOf(application).CommandLines())
	}
}

func TestOpenSubChatGetsItsOwnWindow(t *testing.T) {
	application := newTestApp(t)
	server := newFakeTmuxServer()
	server.sessionExists = true
	answerOrcaAndTmux(application, server, false, "")
	task, _ := twoChatsOnSurface(t, application, store.SurfaceTmux)
	server.windows[task.ID] = "@5"
	if _, err := application.OpenChat(context.Background(), task.ID, "c2", true); err != nil {
		t.Fatal(err)
	}
	window, opened := fakeRunnerOf(application).Find("tmux -L taskdeck new-window")
	if !opened || !strings.HasSuffix(window.String(), "--resume "+secondSessionID) || !strings.Contains(window.String(), "-n Track 860 · api fix") {
		t.Errorf("window = %s", window.String())
	}
	if _, respawned := fakeRunnerOf(application).Find("tmux -L taskdeck respawn-pane"); respawned {
		t.Error("the main chat's window was reused for a sub-chat")
	}
}

func TestOpenOrcaChatCreatesTerminalAndSwitches(t *testing.T) {
	application := newTestApp(t)
	application.Here = store.SurfaceOrca
	answerOrcaAndTmux(application, newFakeTmuxServer(), true, `{"ok":true,"result":{"terminals":[]}}`)
	task, subFolder := twoChatsOnSurface(t, application, store.SurfaceOrca)
	if _, err := application.OpenChat(context.Background(), task.ID, "c2", true); err != nil {
		t.Fatal(err)
	}
	create, created := fakeRunnerOf(application).Find("orca terminal create")
	if !created || valueAfter(create.Arguments, "--worktree") != "path:"+subFolder ||
		valueAfter(create.Arguments, "--title") != "Track 860 · api fix" ||
		!strings.Contains(valueAfter(create.Arguments, "--command"), "'--resume' '"+secondSessionID+"'") ||
		!strings.Contains(create.String(), "--focus") {
		t.Errorf("create = %s", create.String())
	}
	if chat := chatNamed(t, application, task.ID, "c2"); chat.OrcaTerminal != "term_new" {
		t.Errorf("terminal handle not kept: %+v", chat)
	}
	if _, tmux := fakeRunnerOf(application).Find("tmux"); tmux {
		t.Error("an Orca chat opened in tmux")
	}
}

func TestOpenOrcaChatFocusesExistingTerminal(t *testing.T) {
	application := newTestApp(t)
	application.Here = store.SurfaceOrca
	answerOrcaAndTmux(application, newFakeTmuxServer(), true,
		`{"ok":true,"result":{"terminals":[{"handle":"term_1","title":"✳ api fix","agentIdentity":"claude"}]}}`)
	task, _ := twoChatsOnSurface(t, application, store.SurfaceOrca)
	chat := chatNamed(t, application, task.ID, "c2")
	chat.OrcaTerminal = "term_1"
	putChat(t, application, task.ID, chat)
	if _, err := application.OpenChat(context.Background(), task.ID, "c2", true); err != nil {
		t.Fatal(err)
	}
	if _, switched := fakeRunnerOf(application).Find("orca terminal switch --terminal term_1"); !switched {
		t.Errorf("commands = %v", fakeRunnerOf(application).CommandLines())
	}
	if _, created := fakeRunnerOf(application).Find("orca terminal create"); created {
		t.Error("a second terminal was opened for a chat already open")
	}
}

func TestOrcaUnreachableFallsBackToTmux(t *testing.T) {
	application := newTestApp(t)
	application.Config.Surface = store.SurfaceOrca
	answerOrcaAndTmux(application, newFakeTmuxServer(), false, "")
	task, _ := twoChatsOnSurface(t, application, store.SurfaceOrca)
	if _, err := application.OpenChat(context.Background(), task.ID, "c2", true); err != nil {
		t.Fatal(err)
	}
	if _, opened := fakeRunnerOf(application).Find("tmux -L taskdeck new-session"); !opened {
		t.Errorf("commands = %v", fakeRunnerOf(application).CommandLines())
	}
	board, err := application.LoadBoard()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(board.Problems, "\n"), "Orca not reachable; using tmux") {
		t.Errorf("problems = %q", board.Problems)
	}
}

func TestResumeWithoutAChatStartsMain(t *testing.T) {
	application := newTestApp(t)
	server := newFakeTmuxServer()
	answerOrcaAndTmux(application, server, false, "")
	worktree := t.TempDir()
	task := createTask(t, application, store.Task{Title: "Fresh", Kind: store.KindCode, Worktree: &worktree})
	if _, err := application.Resume(context.Background(), task.ID); err != nil {
		t.Fatal(err)
	}
	chats := chatsOf(t, application, task.ID)
	if len(chats) != 1 || !chats[0].Main || chats[0].Name != "main" || chats[0].Directory != worktree {
		t.Fatalf("chats = %+v", chats)
	}
	window, _ := fakeRunnerOf(application).Find("tmux -L taskdeck new-session")
	if !strings.Contains(window.String(), "--session-id "+chats[0].SessionID) {
		t.Errorf("window = %s", window.String())
	}
}
