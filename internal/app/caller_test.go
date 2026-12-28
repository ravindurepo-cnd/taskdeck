package app

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"taskdeck/internal/store"
)

// taskWithChats creates a code task and saves chats for it.
func taskWithChats(t *testing.T, application *App, title string, chats ...store.Chat) *store.Task {
	t.Helper()
	task := createTask(t, application, store.Task{Title: title, Kind: store.KindCode})
	if err := application.Store.SaveChats(task.ID, chats); err != nil {
		t.Fatal(err)
	}
	return task
}

func TestClaudeStartAndResumeCommands(t *testing.T) {
	agent := ClaudeAgent{Path: "/x/claude"}
	if got := agent.StartCommand("u1", "hi"); !reflect.DeepEqual(got, []string{"/x/claude", "--session-id", "u1", "--", "hi"}) {
		t.Errorf("StartCommand = %q", got)
	}
	if got := agent.StartCommand("u1", ""); !reflect.DeepEqual(got, []string{"/x/claude", "--session-id", "u1"}) {
		t.Errorf("StartCommand without prompt = %q", got)
	}
	if got := agent.ResumeCommand("u1"); !reflect.DeepEqual(got, []string{"/x/claude", "--resume", "u1"}) {
		t.Errorf("ResumeCommand = %q", got)
	}
	if agent.Kind() != store.AgentClaude {
		t.Errorf("Kind = %q", agent.Kind())
	}
}

func TestUnknownAgentKindIsRefused(t *testing.T) {
	application := newTestApp(t)
	if _, err := application.agentFor("codex"); err == nil || !strings.Contains(err.Error(), `no adapter for agent "codex"`) {
		t.Errorf("err = %v", err)
	}
	if agent, err := application.agentFor(""); err != nil || agent.Kind() != store.AgentClaude {
		t.Errorf("default agent = %v, %v", agent, err)
	}
}

func TestWithChatEnvironment(t *testing.T) {
	got := WithChatEnvironment("t1", "c2", []string{"claude", "--resume", "s"})
	if !reflect.DeepEqual(got, []string{"env", "TASKDECK_CHAT=t1/c2", "claude", "--resume", "s"}) {
		t.Errorf("command = %q", got)
	}
}

func TestCallerFromEnvironment(t *testing.T) {
	application := newTestApp(t)
	task := taskWithChats(t, application, "Env",
		store.Chat{ID: "c1", Name: "main", Main: true, Directory: "/work/a"},
		store.Chat{ID: "c2", Name: "api fix", Directory: "/work/b"})
	caller, err := application.ResolveCaller(task.ID+"/c2", "/somewhere/else", "")
	if err != nil || caller.Chat.ID != "c2" || caller.Task.ID != task.ID || caller.Assumed != "" {
		t.Errorf("caller = %+v, err = %v", caller, err)
	}
}

func TestCallerFromExplicitTask(t *testing.T) {
	application := newTestApp(t)
	task := taskWithChats(t, application, "Explicit",
		store.Chat{ID: "c1", Name: "old", Main: true, Retired: true},
		store.Chat{ID: "c2", Name: "main", Main: true, Directory: "/work/b"})
	caller, err := application.ResolveCaller("", "/elsewhere", task.ID[:12])
	if err != nil || caller.Chat.ID != "c2" {
		t.Errorf("caller = %+v, err = %v", caller, err)
	}
}

func TestCallerFromFolder(t *testing.T) {
	application := newTestApp(t)
	directory := t.TempDir()
	taskWithChats(t, application, "Other", store.Chat{ID: "c1", Name: "main", Main: true, Directory: t.TempDir()})
	task := taskWithChats(t, application, "Folder", store.Chat{ID: "c1", Name: "main", Main: true, Directory: directory})
	caller, err := application.ResolveCaller("", directory, "")
	if err != nil || caller.Task.ID != task.ID || caller.Chat.ID != "c1" || caller.Assumed != "" {
		t.Errorf("caller = %+v, err = %v", caller, err)
	}
}

func TestCallerPicksTheMostRecentInASharedFolder(t *testing.T) {
	application := newTestApp(t)
	directory := t.TempDir()
	taskWithChats(t, application, "Shared",
		store.Chat{ID: "c1", Name: "main", Main: true, Directory: directory, LastActivity: testNow.Add(-time.Hour)},
		store.Chat{ID: "c2", Name: "second", Directory: directory, LastActivity: testNow.Add(-time.Minute)},
		store.Chat{ID: "c3", Name: "gone", Directory: directory, Retired: true, LastActivity: testNow})
	caller, err := application.ResolveCaller("", directory, "")
	if err != nil || caller.Chat.ID != "c2" || !strings.Contains(caller.Assumed, `"second"`) ||
		!strings.Contains(caller.Assumed, `"Shared"`) {
		t.Errorf("caller = %+v, err = %v", caller, err)
	}
}

func TestCallerOutsideAnyChatIsAClearError(t *testing.T) {
	application := newTestApp(t)
	taskWithChats(t, application, "Somewhere", store.Chat{ID: "c1", Main: true, Directory: t.TempDir()})
	_, err := application.ResolveCaller("", "/tmp/elsewhere", "")
	if err == nil || !strings.Contains(err.Error(), "pass --task <id>") {
		t.Errorf("err = %v", err)
	}
}
