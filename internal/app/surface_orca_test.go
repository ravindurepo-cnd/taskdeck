package app

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"taskdeck/internal/claude"
	"taskdeck/internal/claude/claudetest"
	"taskdeck/internal/runner"
	"taskdeck/internal/store"
)

// fakeOrcaHost answers orca commands like Orca 1.4.326 did on 12/29/26.
type fakeOrcaHost struct {
	repos     string
	terminals string
	places    map[string]string
	launched  string
	created   string
}

func (host *fakeOrcaHost) respond(command runner.Command) (string, error) {
	if command.Name != "orca" {
		return "", nil
	}
	switch strings.Join(command.Arguments[:2], " ") {
	case "status --json":
		return `{"ok":true,"result":{"runtime":{"reachable":true}}}`, nil
	case "terminal list":
		return `{"ok":true,"result":{"terminals":[` + host.terminals + `]}}`, nil
	case "agent show":
		id := strings.TrimPrefix(command.Arguments[2], "orca_session_id:")
		return `{"ok":true,"result":{"places":[` + host.places[id] + `]}}`, nil
	case "agent launch":
		return host.launched, nil
	case "terminal create":
		return host.created, nil
	case "worktree ps":
		return "", errors.New("not asked in these tests")
	case "repo list":
		return `{"ok":true,"result":{"repos":[` + host.repos + `]}}`, nil
	}
	return `{"ok":true,"result":{}}`, nil
}

func orcaChatFixture(t *testing.T, edit func(*store.Chat)) (*App, *store.Task, *fakeOrcaHost, string) {
	t.Helper()
	application := newTestApp(t)
	application.Here = store.SurfaceOrca
	host := &fakeOrcaHost{places: map[string]string{}}
	fakeRunnerOf(application).Respond = host.respond
	task, folder := codeTaskWithMainChat(t, application, false, func(chat *store.Chat) {
		chat.Surface = store.SurfaceOrca
		if edit != nil {
			edit(chat)
		}
	})
	return application, task, host, folder
}

func ranOrca(application *App, prefix string) (runner.Command, bool) {
	return fakeRunnerOf(application).Find("orca " + prefix)
}

func TestOpenSwitchesToTheChatsTab(t *testing.T) {
	application, task, host, folder := orcaChatFixture(t, func(chat *store.Chat) { chat.OrcaPane = "tab-a:leaf-b" })
	host.terminals = `{"handle":"term_9","tabId":"tab-a","leafId":"leaf-b","worktreePath":"` + folder + `"}`
	if _, err := application.OpenChat(context.Background(), task.ID, "c1", true); err != nil {
		t.Fatal(err)
	}
	if switched, found := ranOrca(application, "terminal switch"); !found || !strings.Contains(switched.String(), "term_9") {
		t.Errorf("commands = %v", fakeRunnerOf(application).CommandLines())
	}
	if _, created := ranOrca(application, "terminal create"); created {
		t.Error("a second tab was made")
	}
}

func TestOpenFindsTheTabAfterOrcaRestarts(t *testing.T) {
	application, task, host, folder := orcaChatFixture(t, func(chat *store.Chat) {
		chat.OrcaTerminal, chat.OrcaPane = "term_old", "tab-a:leaf-b"
	})
	host.terminals = `{"handle":"term_new","tabId":"tab-a","leafId":"leaf-b","worktreePath":"` + folder + `"}`
	if _, err := application.OpenChat(context.Background(), task.ID, "c1", true); err != nil {
		t.Fatal(err)
	}
	if switched, found := ranOrca(application, "terminal switch"); !found || !strings.Contains(switched.String(), "term_new") {
		t.Errorf("commands = %v", fakeRunnerOf(application).CommandLines())
	}
}

func TestOpenResumesAClosedChatInATerminal(t *testing.T) {
	application, task, host, folder := orcaChatFixture(t, nil)
	claudetest.Write(t, application.ClaudeProjectsRoot, folder, firstSessionID,
		claudetest.UserPrompt("go", testNow.Add(-2*time.Hour)), claudetest.AgentText("Done.", testNow.Add(-2*time.Hour), "end_turn"))
	ageTranscriptFile(t, application.ClaudeProjectsRoot, folder, firstSessionID)
	host.created = `{"ok":true,"result":{"terminal":{"handle":"term_5","paneKey":"tab-r:leaf-r"}}}`
	if _, err := application.OpenChat(context.Background(), task.ID, "c1", true); err != nil {
		t.Fatal(err)
	}
	created, found := ranOrca(application, "terminal create")
	if !found || !strings.Contains(created.String(), "'--resume' '"+firstSessionID+"'") {
		t.Errorf("commands = %v", fakeRunnerOf(application).CommandLines())
	}
	if _, launched := ranOrca(application, "agent launch"); launched {
		t.Error("a closed conversation was started fresh")
	}
	if chat := chatsOf(t, application, task.ID)[0]; chat.OrcaPane != "tab-r:leaf-r" || chat.OrcaKind != "terminal" {
		t.Errorf("chat = %+v", chat)
	}
}

func TestNewChatLaunchesInThePersonsView(t *testing.T) {
	application, task, host, _ := orcaChatFixture(t, func(chat *store.Chat) { chat.SessionID = "" })
	host.launched = `{"ok":true,"result":{"outcome":{"kind":"structured","sessionId":"8c06","handle":"structured-agent-session-8c06","tabId":"structured-agent-session-8c06"}}}`
	if _, err := application.OpenChat(context.Background(), task.ID, "c1", true); err != nil {
		t.Fatal(err)
	}
	launched, found := ranOrca(application, "agent launch")
	if !found || !strings.Contains(launched.String(), "--agent claude") || !strings.Contains(launched.String(), "--prompt") ||
		!strings.Contains(launched.String(), "--focus") {
		t.Errorf("commands = %v", fakeRunnerOf(application).CommandLines())
	}
	chat := chatsOf(t, application, task.ID)[0]
	if chat.OrcaKind != "chat" || chat.OrcaSession != "8c06" || !chat.SessionPending {
		t.Errorf("chat = %+v", chat)
	}
}

func TestChatViewChatShowsItsWorktree(t *testing.T) {
	application, task, host, folder := orcaChatFixture(t, func(chat *store.Chat) { chat.OrcaSession, chat.OrcaKind = "8c06", "chat" })
	host.places["8c06"] = `{"orcaSessionId":"8c06","kind":"chat","state":"done","worktreeId":"r::` + folder + `","paneKey":"structured-agent-session-8c06:6f35"}`
	result, err := application.OpenChat(context.Background(), task.ID, "c1", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, activated := ranOrca(application, "worktree activate"); !activated {
		t.Errorf("commands = %v", fakeRunnerOf(application).CommandLines())
	}
	for _, prefix := range []string{"terminal create", "agent launch"} {
		if _, ran := ranOrca(application, prefix); ran {
			t.Errorf("%s ran for a chat already open", prefix)
		}
	}
	if !strings.Contains(result.Message, "chat view") {
		t.Errorf("message = %q", result.Message)
	}
}

func TestNewChatLinksItsTranscript(t *testing.T) {
	application, task, _, folder := orcaChatFixture(t, func(chat *store.Chat) {
		chat.SessionPending, chat.OrcaSession, chat.OrcaKind = true, "8c06", "chat"
		chat.LastActivity = testNow.Add(-time.Hour)
	})
	claudetest.Write(t, application.ClaudeProjectsRoot, folder, "b444-claude",
		claudetest.UserPrompt("go", testNow.Add(-time.Minute)), claudetest.AgentText("Done.", testNow.Add(-time.Minute), "end_turn"))
	application.LinkNewSessions(*task)
	chats := chatsOf(t, application, task.ID)
	if len(chats) != 1 || chats[0].SessionID != "b444-claude" || chats[0].SessionPending {
		t.Errorf("chats = %+v", chats)
	}
}

// ageTranscriptFile makes a transcript look untouched for ten minutes, so the chat does not count
// as open somewhere else.
func ageTranscriptFile(t *testing.T, root, directory, sessionID string) {
	t.Helper()
	path, found := claude.TranscriptPath(root, directory, sessionID)
	if !found {
		t.Fatal("no transcript")
	}
	old := time.Now().Add(-10 * time.Minute)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
}
