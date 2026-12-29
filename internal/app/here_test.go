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

// orcaTerminalFor is orca terminal list answering one claude terminal in folder.
func orcaTerminalFor(folder string) string {
	return `{"ok":true,"result":{"terminals":[{"handle":"term_1","tabId":"tab-1","leafId":"leaf-1","worktreePath":"` + folder + `","agentIdentity":"claude"}]}}`
}

const noOrcaTerminals = `{"ok":true,"result":{"terminals":[]}}`

// answerTmuxWithLiveClaude answers like server, and as if the chat's window runs claude.
func answerTmuxWithLiveClaude(application *App, server *fakeTmuxServer) {
	fakeRunnerOf(application).Respond = func(command runner.Command) (string, error) {
		switch {
		case command.Name == "orca" && len(command.Arguments) > 0 && command.Arguments[0] == "status":
			return `{"ok":true,"result":{"runtime":{"reachable":true}}}`, nil
		case command.Name == "orca":
			return noOrcaTerminals, nil
		case command.Name == "tmux" && strings.Contains(command.String(), "display-message"):
			return "500\n", nil
		case command.Name == "ps":
			return "  500     1 /bin/sh\n  501   500 /Users/me/.local/bin/claude\n", nil
		}
		return server.respond(command)
	}
}

func TestTerminalOpensAnOrcaChatInTheTerminal(t *testing.T) {
	application := newTestApp(t)
	answerOrcaAndTmux(application, newFakeTmuxServer(), true, noOrcaTerminals)
	task, _ := twoChatsOnSurface(t, application, store.SurfaceOrca)
	if _, err := application.OpenChat(context.Background(), task.ID, "c1", true); err != nil {
		t.Fatal(err)
	}
	if _, opened := fakeRunnerOf(application).Find("tmux -L taskdeck new-session"); !opened {
		t.Errorf("not opened in the terminal: %v", fakeRunnerOf(application).CommandLines())
	}
	if _, inOrca := fakeRunnerOf(application).Find("orca terminal create"); inOrca {
		t.Error("opened in Orca from the terminal")
	}
	if chat := chatNamed(t, application, task.ID, "c1"); chat.Surface != store.SurfaceTmux {
		t.Errorf("chat = %+v", chat)
	}
}

func TestTerminalNeverOpensAChatRunningInOrcaTwice(t *testing.T) {
	application := newTestApp(t)
	task, mainFolder := codeTaskWithMainChat(t, application, false, func(chat *store.Chat) {
		chat.Surface, chat.OrcaPane = store.SurfaceOrca, "tab-1:leaf-1"
	})
	answerOrcaAndTmux(application, newFakeTmuxServer(), true, orcaTerminalFor(mainFolder))
	_, err := application.OpenChat(context.Background(), task.ID, "c1", true)
	if err == nil || err.Error() != `"main" is running in Orca; press m to move it here` {
		t.Errorf("err = %v", err)
	}
	for _, line := range fakeRunnerOf(application).CommandLines() {
		if strings.Contains(line, "new-session") || strings.Contains(line, "new-window") {
			t.Errorf("opened a second copy: %s", line)
		}
	}
}

func TestOrcaNeverOpensAChatRunningInTheTerminalTwice(t *testing.T) {
	application := newTestApp(t)
	application.Here = store.SurfaceOrca
	server := newFakeTmuxServer()
	server.sessionExists = true
	task, _ := codeTaskWithMainChat(t, application, false, nil)
	server.windows[task.ID] = "@4"
	answerTmuxWithLiveClaude(application, server)
	_, err := application.OpenChat(context.Background(), task.ID, "c1", true)
	if err == nil || err.Error() != `"main" is running in taskdeck's terminal window; press m to move it here` {
		t.Errorf("err = %v", err)
	}
	if _, inOrca := fakeRunnerOf(application).Find("orca terminal create"); inOrca {
		t.Error("opened a second copy in Orca")
	}
}

func TestSettingForcesOnePlace(t *testing.T) {
	application := newTestApp(t)
	answerOrcaAndTmux(application, newFakeTmuxServer(), true, noOrcaTerminals)
	application.Here, application.Config.Surface = store.SurfaceOrca, "tmux"
	if name := application.chosenSurface(context.Background()).Name(); name != store.SurfaceTmux {
		t.Errorf("forced tmux, got %s", name)
	}
	application.Here, application.Config.Surface = store.SurfaceTmux, "orca"
	if name := application.chosenSurface(context.Background()).Name(); name != store.SurfaceOrca {
		t.Errorf("forced orca, got %s", name)
	}
	application.Config.Surface = "here"
	if name := application.chosenSurface(context.Background()).Name(); name != store.SurfaceTmux {
		t.Errorf("here from the terminal, got %s", name)
	}
}

func TestMoveStopsItThereAndResumesItHere(t *testing.T) {
	application := newTestApp(t)
	task, mainFolder := codeTaskWithMainChat(t, application, false, func(chat *store.Chat) {
		chat.Surface, chat.OrcaTerminal = store.SurfaceOrca, "term_1"
	})
	ageTranscript(t, claudetest.Write(t, application.ClaudeProjectsRoot, mainFolder, firstSessionID,
		claudetest.UserPrompt("go", testNow.Add(-time.Hour))))
	answerOrcaAndTmux(application, newFakeTmuxServer(), true, orcaTerminalFor(mainFolder))
	if _, err := application.MoveChatHere(context.Background(), task.ID, ""); err != nil {
		t.Fatal(err)
	}
	lines := strings.Join(fakeRunnerOf(application).CommandLines(), "\n")
	closed, opened := strings.Index(lines, "orca terminal close --terminal term_1"), strings.Index(lines, "new-session")
	if closed < 0 || opened < 0 || closed > opened || !strings.Contains(lines, "--resume "+firstSessionID) {
		t.Errorf("want Orca's terminal closed, then the chat resumed here:\n%s", lines)
	}
	if chat := chatNamed(t, application, task.ID, "c1"); chat.Surface != store.SurfaceTmux {
		t.Errorf("chat = %+v", chat)
	}
}

func TestMoveRefusesAWorkingChat(t *testing.T) {
	application := newTestApp(t)
	task, mainFolder := codeTaskWithMainChat(t, application, false, func(chat *store.Chat) {
		chat.Surface, chat.OrcaTerminal, chat.State = store.SurfaceOrca, "term_1", store.ChatWorking
	})
	answerOrcaAndTmux(application, newFakeTmuxServer(), true, orcaTerminalFor(mainFolder))
	_, err := application.MoveChatHere(context.Background(), task.ID, "c1")
	if err == nil || err.Error() != `"main" is working; move it when it stops` {
		t.Errorf("err = %v", err)
	}
	if _, closed := fakeRunnerOf(application).Find("orca terminal close"); closed {
		t.Error("closed a working chat")
	}
}

func TestAnAgentsNewChatStartsWhereTheAgentRuns(t *testing.T) {
	application, _, caller, _ := flowFixture(t, store.SurfaceOrca, true)
	chat, _, err := application.NewChat(context.Background(), NewChatRequest{Caller: caller, Name: "api fix", Brief: "Goal: x"})
	if err != nil || chat.Surface != store.SurfaceOrca {
		t.Errorf("chat = %+v, err = %v", chat, err)
	}
}

// answerOrcaAndRunning answers like answerOrcaAndTmux, with ps listing whatever running says.
func answerOrcaAndRunning(application *App, terminalList string, running func() string) {
	server := newFakeTmuxServer()
	answerOrcaAndTmux(application, server, true, terminalList)
	orcaAndTmux := fakeRunnerOf(application).Respond
	fakeRunnerOf(application).Respond = func(command runner.Command) (string, error) {
		if command.Name == "ps" {
			return running(), nil
		}
		return orcaAndTmux(command)
	}
}

func TestMoveWorksRightAfterTheChatFinishedATurn(t *testing.T) {
	application := newTestApp(t)
	task, mainFolder := codeTaskWithMainChat(t, application, false, func(chat *store.Chat) {
		chat.Surface, chat.OrcaTerminal = store.SurfaceOrca, "term_1"
	})
	claudetest.Write(t, application.ClaudeProjectsRoot, mainFolder, firstSessionID,
		claudetest.UserPrompt("go", testNow), claudetest.AgentText("done", testNow, "end_turn"))
	answerOrcaAndTmux(application, newFakeTmuxServer(), true, orcaTerminalFor(mainFolder))
	if _, err := application.MoveChatHere(context.Background(), task.ID, ""); err != nil {
		t.Fatal(err)
	}
	if window, opened := fakeRunnerOf(application).Find("tmux -L taskdeck new-session"); !opened || !strings.HasSuffix(window.String(), "--resume "+firstSessionID) {
		t.Errorf("commands = %v", fakeRunnerOf(application).CommandLines())
	}
	if chat := chatNamed(t, application, task.ID, "c1"); chat.Surface != store.SurfaceTmux {
		t.Errorf("chat = %+v", chat)
	}
}

func TestMoveLeavesTheChatWhereItWasWhenItWontStop(t *testing.T) {
	application := newTestApp(t)
	stopWaitLimit = 50 * time.Millisecond
	defer func() { stopWaitLimit = defaultStopWaitLimit }()
	task, mainFolder := codeTaskWithMainChat(t, application, false, func(chat *store.Chat) {
		chat.Surface, chat.OrcaTerminal = store.SurfaceOrca, "term_1"
	})
	answerOrcaAndRunning(application, orcaTerminalFor(mainFolder), func() string { return "/x/claude --resume " + firstSessionID + "\n" })
	_, err := application.MoveChatHere(context.Background(), task.ID, "")
	if err == nil || err.Error() != `"main" is still stopping; press m again` {
		t.Errorf("err = %v", err)
	}
	if chat := chatNamed(t, application, task.ID, "c1"); chat.Surface != store.SurfaceOrca {
		t.Errorf("chat = %+v", chat)
	}
	if _, opened := fakeRunnerOf(application).Find("tmux -L taskdeck new-session"); opened {
		t.Error("started a second agent while the first was still running")
	}
}

func TestMoveRefusesARetiredChat(t *testing.T) {
	application := newTestApp(t)
	task, mainFolder := codeTaskWithMainChat(t, application, false, func(chat *store.Chat) {
		chat.Surface, chat.OrcaTerminal, chat.Retired = store.SurfaceOrca, "term_1", true
	})
	answerOrcaAndTmux(application, newFakeTmuxServer(), true, orcaTerminalFor(mainFolder))
	if _, err := application.MoveChatHere(context.Background(), task.ID, "c1"); err == nil || err.Error() != `"main" is retired; restore it first` {
		t.Errorf("err = %v", err)
	}
	if _, closed := fakeRunnerOf(application).Find("orca terminal close"); closed {
		t.Error("closed a retired chat's terminal")
	}
}

func TestMoveNeverClosesAnotherConversation(t *testing.T) {
	application := newTestApp(t)
	task, mainFolder := codeTaskWithMainChat(t, application, false, func(chat *store.Chat) { chat.Surface = store.SurfaceOrca })
	ageTranscript(t, claudetest.Write(t, application.ClaudeProjectsRoot, mainFolder, firstSessionID,
		claudetest.UserPrompt("go", testNow.Add(-time.Hour))))
	answerOrcaAndRunning(application, orcaTerminalFor(mainFolder), func() string { return "/x/claude --resume someone-else\n" })
	if _, err := application.MoveChatHere(context.Background(), task.ID, ""); err != nil {
		t.Fatal(err)
	}
	if _, closed := fakeRunnerOf(application).Find("orca terminal close"); closed {
		t.Error("closed a terminal running another conversation")
	}
}

func TestRetireClosesATerminalInASharedWorkspace(t *testing.T) {
	application := newTestApp(t)
	repo := t.TempDir()
	task := taskWithChats(t, application, "Track 860",
		store.Chat{ID: "c1", Name: "main", Main: true, Directory: repo, Surface: store.SurfaceTmux},
		store.Chat{ID: "c2", Name: "api fix", Directory: repo + "/.claude/worktrees/a", OrcaHome: repo, OrcaTerminal: "term_1",
			Surface: store.SurfaceOrca})
	fakeRunnerOf(application).Respond = func(command runner.Command) (string, error) {
		switch {
		case command.Name == "orca" && command.Arguments[0] == "status":
			return `{"ok":true,"result":{"runtime":{"reachable":true}}}`, nil
		case command.Name == "orca" && strings.Join(command.Arguments[:2], " ") == "terminal list":
			if valueAfter(command.Arguments, "--worktree") != "path:"+repo {
				return "", errors.New("orca: selector_not_found")
			}
			return orcaTerminalFor(repo), nil
		}
		return `{"ok":true,"result":{}}`, nil
	}
	if err := application.RetireChat(context.Background(), task.ID, "c2", true); err != nil {
		t.Fatal(err)
	}
	if _, closed := fakeRunnerOf(application).Find("orca terminal close --terminal term_1"); !closed {
		t.Errorf("commands = %v", fakeRunnerOf(application).CommandLines())
	}
}

func TestNewChatFromASharedWorkspaceUsesItsWorkspaceAsParent(t *testing.T) {
	application, task, caller, _ := flowFixture(t, store.SurfaceOrca, true)
	shared := *task.Repo
	caller.Chat.OrcaHome = shared
	putChat(t, application, task.ID, caller.Chat)
	if _, _, err := application.NewChat(context.Background(), NewChatRequest{Caller: caller, Name: "api fix", Brief: "Goal: x"}); err != nil {
		t.Fatal(err)
	}
	if create, _ := fakeRunnerOf(application).Find("orca worktree create"); valueAfter(create.Arguments, "--parent-worktree") != "path:"+shared {
		t.Errorf("create = %s", create.String())
	}
}
