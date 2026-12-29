package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"taskdeck/internal/claude/claudetest"
	"taskdeck/internal/runner"
	"taskdeck/internal/store"
)

// orcaTerminalFor is orca terminal list answering one claude terminal in folder.
func orcaTerminalFor(folder string) string {
	return `{"ok":true,"result":{"terminals":[{"handle":"term_1","worktreePath":"` + folder + `","agentIdentity":"claude"}]}}`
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
	task, mainFolder := codeTaskWithMainChat(t, application, false, func(chat *store.Chat) { chat.Surface = store.SurfaceOrca })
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
