package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"taskdeck/internal/claude/claudetest"
	"taskdeck/internal/runner"
	"taskdeck/internal/runner/runnertest"
	"taskdeck/internal/store"
)

// codeTaskWithSession is a code task with one linked session in its worktree.
func codeTaskWithSession(t *testing.T, application *App, sessionID string) (*store.Task, string) {
	t.Helper()
	worktree := t.TempDir()
	task := createTask(t, application, store.Task{Title: "Retry logic", Kind: store.KindCode,
		Worktree: &worktree, Parked: true})
	if err := application.Store.LinkSession(task.ID, store.SessionLink{SessionID: sessionID,
		Created: testNow.Add(-2 * time.Hour), Worktree: worktree}); err != nil {
		t.Fatal(err)
	}
	return task, worktree
}

// ageTranscript makes a transcript look untouched for ten minutes, so it does not count as a
// chat open right now.
func ageTranscript(t *testing.T, path string) {
	t.Helper()
	old := time.Now().Add(-10 * time.Minute)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
}

func resumeWindowCommand(t *testing.T, application *App, taskID string) runner.Command {
	t.Helper()
	server := newFakeTmuxServer()
	fakeRunnerOf(application).Respond = server.respond
	if _, err := application.Resume(context.Background(), taskID); err != nil {
		t.Fatal(err)
	}
	command, ok := fakeRunnerOf(application).Find("tmux -L taskdeck new-session")
	if !ok {
		t.Fatal("no window opened")
	}
	return command
}

func TestAddCodeTaskLinksItsSession(t *testing.T) {
	application, _, _ := codeTaskFixture(t)
	result, err := application.Add(context.Background(), AddRequest{Title: "Linked",
		Kind: store.KindCode, Repo: "/typed/path"})
	if err != nil {
		t.Fatal(err)
	}
	window, _ := fakeRunnerOf(application).Find("tmux -L taskdeck new-session")
	sessionID := window.Arguments[len(window.Arguments)-1]
	links, _ := application.Store.Sessions(result.Task.ID)
	if len(links) != 1 || links[0].SessionID != sessionID || links[0].Worktree != *result.Task.Worktree {
		t.Errorf("links = %+v, window session = %s", links, sessionID)
	}
}

func TestResumeShortRecentSessionWithClaudeResume(t *testing.T) {
	application := newTestApp(t)
	task, worktree := codeTaskWithSession(t, application, "session-1")
	ageTranscript(t, claudetest.Write(t, application.ClaudeProjectsRoot, worktree, "session-1",
		claudetest.UserPrompt("go", testNow.Add(-time.Hour)),
		claudetest.AgentText("done?", testNow.Add(-time.Hour), "end_turn")))
	command := resumeWindowCommand(t, application, task.ID)
	rendered := command.String()
	if !strings.HasSuffix(rendered, "/usr/local/bin/claude --resume session-1") ||
		valueAfter(command.Arguments, "-c") != worktree {
		t.Errorf("window = %s", rendered)
	}
	if links, _ := application.Store.Sessions(task.ID); len(links) != 1 {
		t.Errorf("a resumed session should not add a link; links = %+v", links)
	}
}

func TestResumeLongSessionStartsFreshFromBrief(t *testing.T) {
	application := newTestApp(t)
	application.Config.ResumeMaxMessages = 2
	task, worktree := codeTaskWithSession(t, application, "session-1")
	if err := os.WriteFile(application.Store.BriefPath(task.ID), []byte("Goal: stop double retries\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	transcript := claudetest.Write(t, application.ClaudeProjectsRoot, worktree, "session-1",
		claudetest.UserPrompt("one", testNow.Add(-time.Hour)),
		claudetest.AgentText("two", testNow.Add(-time.Hour), "end_turn"),
		claudetest.UserPrompt("three", testNow.Add(-time.Hour)))
	command := resumeWindowCommand(t, application, task.ID)
	arguments := command.Arguments
	prompt := arguments[len(arguments)-1]
	newSessionID := arguments[len(arguments)-3]
	if arguments[len(arguments)-4] != "--session-id" || arguments[len(arguments)-2] != "--" ||
		!strings.Contains(prompt, "Goal: stop double retries") || !strings.Contains(prompt, transcript) {
		t.Errorf("window arguments = %q", arguments)
	}
	links, _ := application.Store.Sessions(task.ID)
	if len(links) != 2 || links[1].SessionID != newSessionID {
		t.Errorf("new session not linked: %+v", links)
	}
	if !strings.Contains(eventNames(t, application, task.ID), "link_session") {
		t.Errorf("events = %s", eventNames(t, application, task.ID))
	}
}

func TestResumeOldSessionStartsFresh(t *testing.T) {
	application := newTestApp(t)
	task, worktree := codeTaskWithSession(t, application, "session-1")
	transcript := claudetest.Write(t, application.ClaudeProjectsRoot, worktree, "session-1",
		claudetest.UserPrompt("one", testNow.Add(-100*time.Hour)))
	staleTime := testNow.Add(-100 * time.Hour)
	if err := os.Chtimes(transcript, staleTime, staleTime); err != nil {
		t.Fatal(err)
	}
	command := resumeWindowCommand(t, application, task.ID)
	if strings.Contains(command.String(), "--resume") {
		t.Errorf("a 100h-old session was resumed: %s", command.String())
	}
}

func TestResumeWithMissingTranscriptStartsFresh(t *testing.T) {
	application := newTestApp(t)
	task, _ := codeTaskWithSession(t, application, "never-used")
	command := resumeWindowCommand(t, application, task.ID)
	prompt := command.Arguments[len(command.Arguments)-1]
	if !strings.Contains(prompt, "(never-used) has no transcript on disk") {
		t.Errorf("prompt = %q", prompt)
	}
}

func TestNewSessionsInWorktreeAreLinkedAndUsed(t *testing.T) {
	application := newTestApp(t)
	task, worktree := codeTaskWithSession(t, application, "original")
	original := claudetest.Write(t, application.ClaudeProjectsRoot, worktree, "original",
		claudetest.AgentText("Old news.", testNow.Add(-3*time.Hour), "end_turn"))
	earlier := testNow.Add(-3 * time.Hour)
	if err := os.Chtimes(original, earlier, earlier); err != nil {
		t.Fatal(err)
	}
	claudetest.Write(t, application.ClaudeProjectsRoot, worktree, "after-clear",
		claudetest.AgentText("Fixed the retry loop; tests pass.", testNow.Add(-time.Minute), "end_turn"))
	if linked := application.LinkNewSessions(*task); linked != 1 {
		t.Fatalf("linked %d sessions; want 1", linked)
	}
	if linked := application.LinkNewSessions(*task); linked != 0 {
		t.Errorf("relinked %d sessions", linked)
	}
	parked, err := application.Park(task.ID, ParkRequest{})
	if err != nil || parked.StatusLine != "Fixed the retry loop; tests pass." {
		t.Errorf("parked = %+v, %v", parked, err)
	}
}

func TestResumeRefusesWhenTheChatIsOpenElsewhere(t *testing.T) {
	application := newTestApp(t)
	task, worktree := codeTaskWithSession(t, application, "session-1")
	claudetest.Write(t, application.ClaudeProjectsRoot, worktree, "session-1",
		claudetest.UserPrompt("go", testNow.Add(-time.Hour)))
	server := newFakeTmuxServer()
	fakeRunnerOf(application).Respond = func(command runner.Command) (string, error) {
		if command.Name == "lsof" {
			return "p4242\nn" + worktree + "\n", nil
		}
		return server.respond(command)
	}
	_, err := application.Resume(context.Background(), task.ID)
	if err == nil || !strings.Contains(err.Error(), "open outside this workspace") {
		t.Fatalf("err = %v", err)
	}
	if _, opened := fakeRunnerOf(application).Find("tmux -L taskdeck new-"); opened {
		t.Error("a second chat was started")
	}
	if !loadTask(t, application, task.ID).Parked {
		t.Error("task unparked although nothing opened")
	}
}

func TestResumeRestartsAChatThatWasExited(t *testing.T) {
	for _, claudeRunning := range []bool{false, true} {
		application := newTestApp(t)
		task, worktree := codeTaskWithSession(t, application, "session-1")
		claudetest.Write(t, application.ClaudeProjectsRoot, worktree, "session-1",
			claudetest.UserPrompt("go", testNow.Add(-time.Hour)))
		server := newFakeTmuxServer()
		server.sessionExists = true
		server.windows[task.ID] = "@4"
		fakeRunnerOf(application).Respond = func(command runner.Command) (string, error) {
			if verb, _ := runnertest.TmuxVerb(command); command.Name == "tmux" && verb == "display-message" {
				return "500\n", nil
			}
			if command.Name == "ps" {
				processes := "  500     1 /bin/sh\n  501   500 /bin/zsh\n"
				if claudeRunning {
					processes = "  500     1 /bin/sh\n  501   500 /Users/me/.local/bin/claude\n"
				}
				return processes, nil
			}
			return server.respond(command)
		}
		result, err := application.Resume(context.Background(), task.ID)
		if err != nil {
			t.Fatal(err)
		}
		respawn, respawned := fakeRunnerOf(application).Find("tmux -L taskdeck respawn-pane -k -t @4 -c " + worktree)
		switch {
		case claudeRunning && respawned:
			t.Error("a running chat was restarted")
		case !claudeRunning && (!respawned || !strings.HasSuffix(respawn.String(), "--resume session-1")):
			t.Errorf("ended chat not restarted: %v", fakeRunnerOf(application).CommandLines())
		case !claudeRunning && !strings.HasPrefix(result.Started, "claude --resume"):
			t.Errorf("started = %q", result.Started)
		}
		if _, opened := fakeRunnerOf(application).Find("tmux -L taskdeck new-"); opened {
			t.Error("a second window was opened")
		}
	}
}

func TestCodeTaskWithoutAChatStartsClaudeNotAShell(t *testing.T) {
	application := newTestApp(t)
	worktree := t.TempDir()
	task := createTask(t, application, store.Task{Title: "No chat yet", Kind: store.KindCode, Worktree: &worktree})
	command := resumeWindowCommand(t, application, task.ID)
	if !strings.Contains(command.String(), "/usr/local/bin/claude --session-id") ||
		valueAfter(command.Arguments, "-c") != worktree {
		t.Errorf("window = %s", command.String())
	}
	if links, _ := application.Store.Sessions(task.ID); len(links) != 1 {
		t.Errorf("new chat not linked: %+v", links)
	}
}

func TestChatsThatMovedIntoTheWorktreeAreLinkedAndResumedFromTheirFolder(t *testing.T) {
	application := newTestApp(t)
	worktree := t.TempDir()
	parent := filepath.Dir(worktree)
	task := createTask(t, application, store.Task{Title: "Moved", Kind: store.KindCode, Worktree: &worktree})
	path := claudetest.Write(t, application.ClaudeProjectsRoot, parent, "moved-chat",
		claudetest.UserPrompt("start in the parent", testNow.Add(-2*time.Hour)))
	file, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	_, _ = file.WriteString(`{"type":"assistant","cwd":"` + worktree + `","timestamp":"` +
		testNow.Add(-time.Hour).UTC().Format(time.RFC3339) + `","message":{"content":[{"type":"text","text":"Done in the worktree."}],"stop_reason":"end_turn"}}` + "\n")
	_ = file.Close()
	old := time.Now().Add(-10 * time.Minute)
	_ = os.Chtimes(path, old, old)
	if linked := application.LinkNewSessions(*task); linked != 1 {
		t.Fatalf("linked %d chats", linked)
	}
	links, _ := application.Store.Sessions(task.ID)
	if links[0].SessionID != "moved-chat" || links[0].Worktree != parent {
		t.Errorf("link = %+v", links[0])
	}
	command := resumeWindowCommand(t, application, task.ID)
	if !strings.HasSuffix(command.String(), "--resume moved-chat") || valueAfter(command.Arguments, "-c") != parent {
		t.Errorf("window = %s", command.String())
	}
}

func TestResumeRefusesAChatWrittenMomentsAgo(t *testing.T) {
	application := newTestApp(t)
	task, worktree := codeTaskWithSession(t, application, "session-1")
	claudetest.Write(t, application.ClaudeProjectsRoot, worktree, "session-1",
		claudetest.UserPrompt("still typing in Orca", testNow.Add(-time.Minute)))
	server := newFakeTmuxServer()
	fakeRunnerOf(application).Respond = server.respond
	if _, err := application.Resume(context.Background(), task.ID); err == nil ||
		!strings.Contains(err.Error(), "open outside this workspace") {
		t.Errorf("err = %v", err)
	}
}
