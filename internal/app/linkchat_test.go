package app

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"taskdeck/internal/claude/claudetest"
	"taskdeck/internal/runner"
	"taskdeck/internal/runner/runnertest"
	"taskdeck/internal/store"
)

func TestChatsToLinkPutsChatsMentioningTheWorktreeFirst(t *testing.T) {
	application := newTestApp(t)
	worktree := "/code/worktrees/routes-live-times"
	task := createTask(t, application, store.Task{Title: "Routes", Kind: store.KindCode, Worktree: &worktree})
	quiet := claudetest.Write(t, application.ClaudeProjectsRoot, "/code/other", "quiet",
		claudetest.UserPrompt("unrelated", testNow))
	orca := claudetest.Write(t, application.ClaudeProjectsRoot, "/orca/S-W-route-522", "orca-chat",
		claudetest.UserPrompt("cd "+worktree+" && run tests in "+worktree, testNow))
	newer, older := time.Now(), time.Now().Add(-time.Hour)
	_ = os.Chtimes(quiet, newer, newer)
	_ = os.Chtimes(orca, older, older)
	choices, err := application.ChatsToLink(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(choices) != 2 || choices[0].Chat.SessionID != "orca-chat" || choices[0].Mentions != 2 ||
		choices[1].Chat.SessionID != "quiet" {
		t.Errorf("choices = %+v", choices)
	}
}

func TestLinkChatToTaskReadsItStraightAway(t *testing.T) {
	application := newTestApp(t)
	worktree := "/code/worktrees/routes-live-times"
	task := createTask(t, application, store.Task{Title: "Routes", Kind: store.KindCode, Worktree: &worktree,
		StatusLine: adoptedWithoutSession})
	claudetest.Write(t, application.ClaudeProjectsRoot, "/orca/S-W-route-522", "orca-chat",
		claudetest.UserPrompt("work on "+worktree, testNow.Add(-3*time.Hour)),
		claudetest.AgentText("CircleCI is ready. Release the hold?", testNow.Add(-2*time.Hour), "end_turn"))
	linked, err := application.LinkChatToTask(task.ID, "orca-chat")
	if err != nil {
		t.Fatal(err)
	}
	if chats := chatsOf(t, application, task.ID); len(chats) != 1 || chats[0].Directory != "/orca/S-W-route-522" ||
		chats[0].SessionID != "orca-chat" || !chats[0].Main {
		t.Errorf("chats = %+v", chats)
	}
	if linked.StatusLine != "CircleCI is ready. Release the hold?" {
		t.Errorf("status = %q", linked.StatusLine)
	}
	if _, err := application.LinkChatToTask(task.ID, "gone"); err == nil || !strings.Contains(err.Error(), "no longer on disk") {
		t.Errorf("err = %v", err)
	}
}

// pickFixture is a code task with two linked chats in its worktree: "older" (the one the user
// wants) and "newer" (written later, so it would be opened by default).
func pickFixture(t *testing.T) (*App, *store.Task, string) {
	t.Helper()
	application := newTestApp(t)
	worktree := t.TempDir()
	task := createTask(t, application, store.Task{Title: "Delivery day", Kind: store.KindCode, Worktree: &worktree})
	for index, sessionID := range []string{"older", "newer"} {
		path := claudetest.Write(t, application.ClaudeProjectsRoot, worktree, sessionID,
			claudetest.UserPrompt("one", testNow.Add(-time.Hour)), claudetest.AgentText("two", testNow.Add(-time.Hour), "end_turn"),
			claudetest.UserPrompt("three", testNow.Add(-time.Hour)))
		quiet := time.Now().Add(time.Duration(index-20) * time.Minute)
		_ = os.Chtimes(path, quiet, quiet)
	}
	application.LinkNewSessions(*task)
	return application, task, worktree
}

func TestOpenChatResumesThePickedChatEvenWhenLong(t *testing.T) {
	application, task, worktree := pickFixture(t)
	application.Config.ResumeMaxMessages = 2
	server := newFakeTmuxServer()
	fakeRunnerOf(application).Respond = func(command runner.Command) (string, error) {
		if command.Name == "ps" {
			return "/Users/me/.local/share/claude/claude --bg-pty-host /tmp/cc-daemon-501/x/pty/newer.sock 144 50\n" +
				"/Users/me/.local/bin/claude --resume someone-else\n", nil
		}
		return server.respond(command)
	}
	if _, err := application.OpenChat(context.Background(), task.ID, "older"); err != nil {
		t.Fatal(err)
	}
	window, _ := fakeRunnerOf(application).Find("tmux -L taskdeck new-session")
	if !strings.HasSuffix(window.String(), "--resume older") || valueAfter(window.Arguments, "-c") != worktree {
		t.Errorf("window = %s", window.String())
	}
	if main := mainChatOf(t, application, task.ID); main.SessionID != "older" {
		t.Errorf("main chat = %+v", main)
	}
	choices, _ := application.ChatsForTask(task.ID)
	if len(choices) < 2 || !choices[0].Linked || choices[0].Chat.SessionID != "newer" || choices[0].Current ||
		!choices[1].Current {
		t.Errorf("choices = %+v", choices)
	}
}

func TestOpenChatRefusesAChatRunningAsABackgroundSession(t *testing.T) {
	application, task, _ := pickFixture(t)
	fakeRunnerOf(application).Respond = func(command runner.Command) (string, error) {
		if command.Name == "ps" {
			return "/x/claude --bg-pty-host /tmp/cc-daemon-501/x/pty/newer.sock 144 50\n", nil
		}
		return newFakeTmuxServer().respond(command)
	}
	if _, err := application.OpenChat(context.Background(), task.ID, "newer"); err == nil ||
		!strings.Contains(err.Error(), "open outside this workspace") {
		t.Errorf("err = %v", err)
	}
}

func TestOpenChatSwitchesTheChatInAnOpenWindow(t *testing.T) {
	for _, agentWorking := range []bool{false, true} {
		application, task, _ := pickFixture(t)
		if agentWorking {
			main := mainChatOf(t, application, task.ID)
			main.State = store.ChatWorking
			_ = application.saveChat(task.ID, main)
		}
		server := newFakeTmuxServer()
		server.sessionExists = true
		server.windows[task.ID] = "@5"
		fakeRunnerOf(application).Respond = func(command runner.Command) (string, error) {
			if verb, _ := runnertest.TmuxVerb(command); command.Name == "tmux" && verb == "display-message" {
				return "900\n", nil
			}
			if command.Name == "ps" {
				return "  900     1 /bin/sh\n  901   900 /Users/me/.local/bin/claude\n", nil
			}
			return server.respond(command)
		}
		_, err := application.OpenChat(context.Background(), task.ID, "newer")
		respawn, respawned := fakeRunnerOf(application).Find("tmux -L taskdeck respawn-pane -k -t @5")
		switch {
		case agentWorking && (err == nil || respawned):
			t.Errorf("a working agent's window was replaced (err = %v)", err)
		case !agentWorking && (err != nil || !strings.HasSuffix(respawn.String(), "--resume newer")):
			t.Errorf("idle window not switched: err = %v, %s", err, respawn.String())
		}
	}
}
