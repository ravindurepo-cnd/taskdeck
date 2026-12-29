package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"taskdeck/internal/runner"
	"taskdeck/internal/store"
)

// flowFixture is a code task in repo with a main chat in its worktree on branch "feature",
// answering git, orca (up when orcaUp) and tmux like a real setup would.
func flowFixture(t *testing.T, surface string, orcaUp bool) (*App, *store.Task, Caller, string) {
	t.Helper()
	application := newTestApp(t)
	repo, worktree := t.TempDir(), t.TempDir()
	task := createTask(t, application, store.Task{Title: "Track 860", Kind: store.KindCode, Worktree: &worktree, Repo: &repo,
		Ticket: "TRACK-860"})
	main := store.Chat{ID: "c1", Name: "main", Main: true, Agent: store.AgentClaude, SessionID: firstSessionID,
		Directory: worktree, Branch: "feature", Surface: surface, LastActivity: testNow.Add(-time.Hour)}
	if err := application.Store.SaveChats(task.ID, []store.Chat{main}); err != nil {
		t.Fatal(err)
	}
	server := newFakeTmuxServer()
	fakeRunnerOf(application).Respond = func(command runner.Command) (string, error) {
		switch {
		case command.Name == "git" && strings.Contains(command.String(), "rev-parse --abbrev-ref HEAD"):
			return "feature\n", nil
		case command.Name == "git":
			return "", nil
		case command.Name == "orca":
			switch strings.Join(command.Arguments[:2], " ") {
			case "status --json":
				if !orcaUp {
					return "", os.ErrNotExist
				}
				return `{"ok":true,"result":{"runtime":{"reachable":true}}}`, nil
			case "worktree create":
				return `{"ok":true,"result":{"worktree":{"id":"r::` + repo + `-api-fix","path":"` + repo + `-api-fix","branch":"api-fix"}}}`, nil
			case "worktree ps":
				return `{"ok":true,"result":{"worktrees":[{"worktreeId":"r::` + worktree + `","path":"` + worktree + `"}]}}`, nil
			case "terminal list":
				return `{"ok":true,"result":{"terminals":[]}}`, nil
			case "terminal create":
				return `{"ok":true,"result":{"terminal":{"handle":"term_new"}}}`, nil
			case "agent launch":
				return `{"ok":true,"result":{"outcome":{"kind":"terminal","handle":"term_new","paneKey":"tab-n:leaf-n"}}}`, nil
			}
			return `{"ok":true,"result":{}}`, nil
		}
		return server.respond(command)
	}
	return application, task, Caller{Task: *task, Chat: main}, worktree
}

func TestNewChatInItsOwnWorktreeOnTmux(t *testing.T) {
	application, task, caller, _ := flowFixture(t, store.SurfaceTmux, false)
	chat, message, err := application.NewChat(context.Background(), NewChatRequest{Caller: caller, Name: "api fix",
		Brief: "Goal: fix the api"})
	if err != nil {
		t.Fatal(err)
	}
	repo := *task.Repo
	want := "git -C " + repo + " worktree add " + repo + "-track-860-api-fix -b track-860-api-fix feature"
	if _, added := fakeRunnerOf(application).Find(want); !added {
		t.Errorf("commands = %v", fakeRunnerOf(application).CommandLines())
	}
	if chat.ID != "c2" || chat.Directory != repo+"-track-860-api-fix" || chat.Branch != "track-860-api-fix" ||
		chat.ParentChat != "c1" || chat.Main || chat.Surface != store.SurfaceTmux || !strings.Contains(message, "api fix") {
		t.Errorf("chat = %+v, message = %q", chat, message)
	}
	if brief, _ := os.ReadFile(filepath.Join(application.Store.BriefsDir(task.ID), "c2.md")); strings.TrimSpace(string(brief)) != "Goal: fix the api" {
		t.Errorf("brief = %q", brief)
	}
	window, _ := fakeRunnerOf(application).Find("tmux -L taskdeck new-session")
	if !strings.Contains(window.String(), "TASKDECK_CHAT="+task.ID+"/c2") || !strings.Contains(window.String(), "--session-id "+chat.SessionID) {
		t.Errorf("window = %s", window.String())
	}
}

func TestNewChatInOrcaIsAChildWorkspace(t *testing.T) {
	application, task, caller, worktree := flowFixture(t, store.SurfaceOrca, true)
	sub := store.Chat{ID: "c2", Name: "backfill", Agent: store.AgentClaude, SessionID: secondSessionID,
		Directory: t.TempDir(), Branch: "backfill", Surface: store.SurfaceOrca, ParentChat: "c1"}
	putChat(t, application, task.ID, sub)
	caller.Chat = sub
	chat, _, err := application.NewChat(context.Background(), NewChatRequest{Caller: caller, Name: "api fix", Brief: "Goal: x"})
	if err != nil {
		t.Fatal(err)
	}
	create, _ := fakeRunnerOf(application).Find("orca worktree create")
	if valueAfter(create.Arguments, "--parent-worktree") != "path:"+worktree || valueAfter(create.Arguments, "--base-branch") != "backfill" ||
		valueAfter(create.Arguments, "--name") != "api-fix" || valueAfter(create.Arguments, "--repo") != "path:"+*task.Repo {
		t.Errorf("create = %s", create.String())
	}
	if chat.Directory != *task.Repo+"-api-fix" || chat.OrcaWorkspace == "" || chat.Surface != store.SurfaceOrca || chat.OrcaPane != "tab-n:leaf-n" ||
		!chat.SessionPending {
		t.Errorf("chat = %+v", chat)
	}
	if launched, found := fakeRunnerOf(application).Find("orca agent launch"); !found || valueAfter(launched.Arguments, "--worktree") != "path:"+chat.Directory {
		t.Errorf("launch = %v", fakeRunnerOf(application).CommandLines())
	}
}

func TestNewChatSameWorktree(t *testing.T) {
	application, _, caller, worktree := flowFixture(t, store.SurfaceTmux, false)
	chat, _, err := application.NewChat(context.Background(), NewChatRequest{Caller: caller, Name: "reviewer",
		SameWorktree: true, Brief: "Goal: review"})
	if err != nil || chat.Directory != worktree || chat.Branch != "feature" {
		t.Errorf("chat = %+v, err = %v", chat, err)
	}
	if _, added := fakeRunnerOf(application).Find("git -C"); added {
		if command, _ := fakeRunnerOf(application).Find("git -C"); strings.Contains(command.String(), "worktree add") {
			t.Errorf("a worktree was created: %s", command.String())
		}
	}
}

func TestNewChatNeedsABrief(t *testing.T) {
	application, _, caller, _ := flowFixture(t, store.SurfaceTmux, false)
	if _, _, err := application.NewChat(context.Background(), NewChatRequest{Caller: caller, Name: "x", Brief: "  "}); err == nil ||
		!strings.Contains(err.Error(), "write a short brief") {
		t.Errorf("err = %v", err)
	}
}

func TestFirstPromptPointsAtBriefAndGlossary(t *testing.T) {
	directory := t.TempDir()
	_ = os.WriteFile(filepath.Join(directory, "GLOSSARY.md"), []byte("# terms"), 0o644)
	_ = os.MkdirAll(filepath.Join(directory, "docs", "adr"), 0o755)
	task := store.Task{Title: "Track 860", Ticket: "TRACK-860"}
	prompt := FirstPrompt(task, store.Chat{Name: "api fix"}, "/home/briefs/c2.md", GlossaryPaths(directory))
	want := "You are working on taskdeck task \"Track 860\" (ticket TRACK-860) as the chat \"api fix\".\n" +
		"Start by reading the brief: /home/briefs/c2.md\n" +
		"Shared language: " + filepath.Join(directory, "GLOSSARY.md") + ", " + filepath.Join(directory, "docs", "adr") + "\n" +
		"Then reply with your plan in two lines and wait for my go-ahead."
	if prompt != want {
		t.Errorf("prompt =\n%s\nwant\n%s", prompt, want)
	}
}

func TestFirstPromptWithoutGlossaryHasNoSharedLanguageLine(t *testing.T) {
	prompt := FirstPrompt(store.Task{Title: "Reply"}, store.Chat{Name: "main"}, "/b.md", GlossaryPaths(t.TempDir()))
	if strings.Contains(prompt, "Shared language") || strings.Contains(prompt, "(ticket") {
		t.Errorf("prompt = %q", prompt)
	}
}

func TestHandoffFromACommandNeverClosesItsTerminal(t *testing.T) {
	application, task, caller, worktree := flowFixture(t, store.SurfaceTmux, false)
	chat, message, err := application.Handoff(context.Background(), HandoffRequest{Caller: caller, Brief: "Goal: carry on"})
	if err != nil {
		t.Fatal(err)
	}
	if chat.Name != "main (2)" || chat.Directory != worktree || !chat.Main ||
		message != `Handed off to "main (2)". This chat is retired; close it when you're done reading.` {
		t.Errorf("chat = %+v, message = %q", chat, message)
	}
	if old := chatNamed(t, application, task.ID, "c1"); !old.Retired || old.Main {
		t.Errorf("old chat = %+v", old)
	}
	for _, line := range fakeRunnerOf(application).CommandLines() {
		if strings.Contains(line, "kill-window") || strings.Contains(line, "terminal close") {
			t.Errorf("the agent's own terminal was closed: %s", line)
		}
	}
}

func TestHandoffFromTheHomeScreenClosesTheOldTerminal(t *testing.T) {
	application, task, caller, _ := flowFixture(t, store.SurfaceTmux, false)
	server := newFakeTmuxServer()
	server.sessionExists = true
	server.windows[task.ID] = "@3"
	previous := fakeRunnerOf(application).Respond
	fakeRunnerOf(application).Respond = func(command runner.Command) (string, error) {
		if command.Name == "tmux" {
			return server.respond(command)
		}
		return previous(command)
	}
	if _, _, err := application.Handoff(context.Background(), HandoffRequest{Caller: caller, Brief: "Goal: carry on",
		CloseOldChat: true}); err != nil {
		t.Fatal(err)
	}
	lines := strings.Join(fakeRunnerOf(application).CommandLines(), "\n")
	started, closed := strings.Index(lines, "new-window"), strings.Index(lines, "kill-window -t @3")
	if started < 0 || closed < 0 || closed < started {
		t.Errorf("want the new chat started, then the old window closed:\n%s", lines)
	}
}

func TestHandoffWithoutABriefWritesOne(t *testing.T) {
	application, task, caller, _ := flowFixture(t, store.SurfaceTmux, false)
	previous := fakeRunnerOf(application).Respond
	fakeRunnerOf(application).Respond = func(command runner.Command) (string, error) {
		if len(command.Arguments) > 0 && command.Arguments[0] == "-p" {
			return "Goal: written by taskdeck\nNext action: test", nil
		}
		return previous(command)
	}
	chat, _, err := application.Handoff(context.Background(), HandoffRequest{Caller: caller})
	if err != nil {
		t.Fatal(err)
	}
	if brief, _ := os.ReadFile(filepath.Join(application.Store.BriefsDir(task.ID), chat.ID+".md")); !strings.Contains(string(brief), "written by taskdeck") {
		t.Errorf("brief = %q", brief)
	}
}

func TestCannotRetireTheLastLiveChat(t *testing.T) {
	application, task, _, _ := flowFixture(t, store.SurfaceTmux, false)
	if err := application.RetireChat(context.Background(), task.ID, "c1", false); err == nil ||
		!strings.Contains(err.Error(), "hand off instead") {
		t.Errorf("err = %v", err)
	}
}

func TestRetireLeavesTheWorktreeAndPromotesAMain(t *testing.T) {
	application, task, _, _ := flowFixture(t, store.SurfaceTmux, false)
	putChat(t, application, task.ID, store.Chat{ID: "c2", Name: "api fix", Agent: store.AgentClaude, SessionID: secondSessionID,
		Directory: t.TempDir(), Surface: store.SurfaceTmux, LastActivity: testNow})
	if err := application.RetireChat(context.Background(), task.ID, "c1", true); err != nil {
		t.Fatal(err)
	}
	if old := chatNamed(t, application, task.ID, "c1"); !old.Retired || old.Main {
		t.Errorf("old = %+v", old)
	}
	if promoted := chatNamed(t, application, task.ID, "c2"); !promoted.Main {
		t.Errorf("the remaining chat should become main: %+v", promoted)
	}
	for _, line := range fakeRunnerOf(application).CommandLines() {
		if strings.Contains(line, "worktree remove") || strings.Contains(line, "worktree rm") {
			t.Errorf("a worktree was removed: %s", line)
		}
	}
	if err := application.RestoreChat(task.ID, "c1"); err != nil {
		t.Fatal(err)
	}
	if restored := chatNamed(t, application, task.ID, "c1"); restored.Retired || restored.Main {
		t.Errorf("restored = %+v", restored)
	}
}

func TestToggleChatNeedFlips(t *testing.T) {
	application, task, _, _ := flowFixture(t, store.SurfaceTmux, false)
	task.Parked = true
	_ = application.Store.Save(task)
	chat, err := application.ToggleChatNeed(task.ID, "c1")
	if err != nil || !chat.NeedsMe || loadTask(t, application, task.ID).Parked {
		t.Errorf("chat = %+v, err = %v", chat, err)
	}
	if chat, _ = application.ToggleChatNeed(task.ID, "c1"); chat.NeedsMe {
		t.Errorf("second toggle: %+v", chat)
	}
}
