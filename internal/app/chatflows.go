package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"taskdeck/internal/claude"
	"taskdeck/internal/config"
	"taskdeck/internal/orca"
	"taskdeck/internal/runner"
	"taskdeck/internal/store"
)

// NewChatRequest asks for a sub-chat of the caller's task: in its own worktree branched from the
// caller's branch, or with SameWorktree in the caller's folder.
type NewChatRequest struct {
	Caller       Caller
	Name         string
	SameWorktree bool
	Agent        string
	Brief        string
	Focus        bool
}

// NewChat adds a sub-chat to the caller's task and starts its agent with the brief. A new
// worktree is a child of the task's main workspace in Orca, or a git worktree next to the repo
// with tmux. It returns the chat and a one-line message.
func (app *App) NewChat(ctx context.Context, request NewChatRequest) (store.Chat, string, error) {
	name, brief := strings.TrimSpace(request.Name), strings.TrimSpace(request.Brief)
	if name == "" {
		return store.Chat{}, "", errors.New("give the new chat a name")
	}
	if brief == "" {
		return store.Chat{}, "", errors.New("write a short brief for the new chat (goal, done, next action, open questions, key files)")
	}
	task, caller := request.Caller.Task, request.Caller.Chat
	chats, err := app.loadChats(task.ID)
	if err != nil {
		return store.Chat{}, "", err
	}
	surface := app.surfaceFor(ctx, caller)
	if caller.ID == "" {
		surface = app.defaultSurface(ctx)
	}
	chat := store.Chat{ID: store.NextChatID(chats), Name: name, Agent: valueOr(request.Agent, store.AgentClaude),
		ParentChat: caller.ID, Created: app.Now(), Surface: surface.Name(), State: store.ChatIdle, LastActivity: app.Now()}
	sourceDirectory := valueOr(caller.Directory, task.WorkDir())
	if request.SameWorktree {
		chat.Directory, chat.Branch = sourceDirectory, caller.Branch
	} else if err := app.createChatWorktree(ctx, task, chats, caller, sourceDirectory, &chat); err != nil {
		return store.Chat{}, "", err
	}
	if _, err := app.agentFor(chat.Agent); err != nil {
		return store.Chat{}, "", err
	}
	briefPath, err := app.saveChatBrief(task.ID, chat.ID, brief)
	if err != nil {
		return store.Chat{}, "", err
	}
	chat.BriefPath = briefPath
	prompt := FirstPrompt(task, chat, briefPath, GlossaryPaths(sourceDirectory))
	started, _, err := app.startChat(ctx, task, chat, prompt, request.Focus)
	if err != nil {
		return started, "", err
	}
	app.logEvent(task.ID, "chat_new", map[string]any{"chat": started.ID, "name": name, "directory": started.Directory})
	return started, fmt.Sprintf("started chat %q of %q in %s (%s)", name, task.Title, tildePath(started.Directory),
		started.Surface), nil
}

// createChatWorktree makes the new chat's worktree, branched from the caller's branch: through
// Orca as a child of the task's main workspace, or with git next to the repo.
func (app *App) createChatWorktree(ctx context.Context, task store.Task, chats []store.Chat, caller store.Chat,
	sourceDirectory string, chat *store.Chat) error {
	if sourceDirectory == "" {
		return errors.New("the task has no folder to branch a worktree from; use --same-worktree or give it a repo")
	}
	branch := caller.Branch
	if branch == "" {
		current, err := app.git(ctx, "-C", sourceDirectory, "rev-parse", "--abbrev-ref", "HEAD")
		if err != nil {
			return err
		}
		branch = current
	}
	repoRoot, err := app.repoRootOf(ctx, task, sourceDirectory)
	if err != nil {
		return err
	}
	if chat.Surface == store.SurfaceOrca {
		parent := sourceDirectory
		if main, ok := store.MainChat(chats); ok && main.Directory != "" {
			parent = main.Directory
		}
		worktree, err := app.Orca.CreateWorktree(ctx, orca.CreateWorktreeRequest{RepoPath: repoRoot, Name: Slug(chat.Name),
			BaseBranch: branch, ParentPath: parent, DisplayName: chat.Name})
		if err != nil {
			return err
		}
		chat.Directory, chat.Branch, chat.OrcaWorkspace = worktree.Path, worktree.Branch, worktree.ID
		return nil
	}
	chatBranch := Slug(task.Title) + "-" + Slug(chat.Name)
	path := repoRoot + "-" + chatBranch
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("%s already exists; pick another name", path)
	}
	if _, err := app.git(ctx, "-C", repoRoot, "worktree", "add", path, "-b", chatBranch, branch); err != nil {
		return err
	}
	chat.Directory, chat.Branch = path, chatBranch
	return nil
}

// repoRootOf is the task's repo, or the main checkout of the git repository directory is in.
func (app *App) repoRootOf(ctx context.Context, task store.Task, directory string) (string, error) {
	if task.Repo != nil && *task.Repo != "" {
		return *task.Repo, nil
	}
	commonDir, err := app.git(ctx, "-C", directory, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}
	return filepath.Dir(strings.TrimSpace(commonDir)), nil
}

func (app *App) saveChatBrief(taskID, chatID, brief string) (string, error) {
	if err := os.MkdirAll(app.Store.BriefsDir(taskID), 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(app.Store.BriefsDir(taskID), chatID+".md")
	return path, writeFileAtomically(path, brief+"\n")
}

// HandoffRequest asks to replace the caller's chat with a fresh one. FromAgent is set when the
// chat itself asked, so its own terminal is left for the person to close.
type HandoffRequest struct {
	Caller    Caller
	Brief     string
	FromAgent bool
}

// Handoff starts a fresh chat in the caller's folder from a brief (taskdeck writes one from the
// chat's transcript when none is given), makes it main when the caller was, and retires the
// caller. The new chat is saved and started before anything else changes; the caller's
// terminal is closed only when the person, not the chat, asked.
func (app *App) Handoff(ctx context.Context, request HandoffRequest) (store.Chat, string, error) {
	task, caller := request.Caller.Task, request.Caller.Chat
	if caller.ID == "" {
		return store.Chat{}, "", errors.New("hand off which chat? run it from the chat, or pass --task")
	}
	brief := strings.TrimSpace(request.Brief)
	if brief == "" {
		written, err := app.writeChatBrief(ctx, task, caller)
		if err != nil {
			return store.Chat{}, "", fmt.Errorf("could not write a brief: %w", err)
		}
		brief = written
	}
	chats, err := app.loadChats(task.ID)
	if err != nil {
		return store.Chat{}, "", err
	}
	fresh := store.Chat{ID: store.NextChatID(chats), Name: nextHandoffName(caller.Name, chats),
		Agent: caller.Agent, Directory: caller.Directory, Branch: caller.Branch, ParentChat: caller.ParentChat,
		Created: app.Now(), Surface: caller.Surface, OrcaWorkspace: caller.OrcaWorkspace, State: store.ChatIdle,
		LastActivity: app.Now()}
	briefPath, err := app.saveChatBrief(task.ID, fresh.ID, brief)
	if err != nil {
		return store.Chat{}, "", err
	}
	fresh.BriefPath = briefPath
	prompt := FirstPrompt(task, fresh, briefPath, GlossaryPaths(valueOr(caller.Directory, task.WorkDir())))
	started, _, err := app.startChat(ctx, task, fresh, prompt, !request.FromAgent)
	if err != nil {
		return started, "", err
	}
	if err := app.passOnChat(task.ID, caller.ID, &started); err != nil {
		return started, "", err
	}
	app.logEvent(task.ID, "handoff", map[string]any{"from": caller.ID, "to": started.ID})
	if request.FromAgent {
		return started, fmt.Sprintf("Handed off to %q. This chat is retired; close it when you're done reading.", started.Name), nil
	}
	_ = app.surfaceFor(ctx, caller).Close(ctx, task, caller)
	return started, fmt.Sprintf("handed off %q to %q", caller.Name, started.Name), nil
}

// passOnChat retires the chat a handoff came from and makes the new chat main when the old one
// was. The new chat starts as a plain chat, so its window is never mistaken for the old main
// chat's window from before windows were tagged with their chat.
func (app *App) passOnChat(taskID, fromID string, to *store.Chat) error {
	chats, err := app.loadChats(taskID)
	if err != nil {
		return err
	}
	retiredAt := app.Now()
	for index := range chats {
		if chats[index].ID == fromID {
			to.Main = chats[index].Main
			chats[index].Retired, chats[index].RetiredAt, chats[index].Main = true, &retiredAt, false
		}
	}
	for index := range chats {
		if chats[index].ID == to.ID {
			chats[index].Main = to.Main
		}
	}
	return app.Store.SaveChats(taskID, chats)
}

// nextHandoffName is name followed by " (2)", " (3)" and so on, the first one no chat uses.
func nextHandoffName(name string, chats []store.Chat) string {
	base := name
	if open := strings.LastIndex(name, " ("); open > 0 && strings.HasSuffix(name, ")") {
		base = name[:open]
	}
	used := map[string]bool{}
	for _, chat := range chats {
		used[chat.Name] = true
	}
	for number := 2; ; number++ {
		if candidate := fmt.Sprintf("%s (%d)", base, number); !used[candidate] {
			return candidate
		}
	}
}

// writeChatBrief writes a handoff brief from one chat's transcript, with the brief prompt.
func (app *App) writeChatBrief(ctx context.Context, task store.Task, chat store.Chat) (string, error) {
	session := app.describeSession(task, linkFromChat(chat))
	transcript := "(no transcript)"
	if session.hasTranscript {
		lines, _ := claude.Tail(session.transcriptPath, briefTranscriptLines)
		transcript = strings.Join(lines, "\n")
	}
	input := strings.Join([]string{
		strings.TrimSpace(config.ReadPrompt(app.Home, "brief.md", config.DefaultBriefPrompt)),
		fmt.Sprintf("Task: %s (%s)\nChat: %s\nNext action: %s\nCurrent status line: %s", task.Title, task.Kind, chat.Name,
			valueOr(chat.NextAction, "-"), valueOr(chat.StatusLine, "-")),
		"Last transcript lines:\n" + transcript,
	}, "\n\n") + "\n"
	timeoutContext, cancel := context.WithTimeout(ctx, BriefTimeout)
	defer cancel()
	output, err := app.Runner.Run(timeoutContext, runner.Command{Dir: app.Home, Stdin: input, Name: app.claudePath(),
		Arguments: []string{"-p", "--no-session-persistence", "--tools", ""}})
	if err != nil {
		return "", err
	}
	brief := cleanBrief(output)
	if brief == "" {
		return "", errors.New("claude returned an empty brief")
	}
	return brief, nil
}

// RetireChat takes a chat off the task's live chats, keeping its transcript and never touching
// its worktree; with closeTerminal its window or terminal is closed too. A code task keeps at
// least one live chat, and when the main chat is retired the most recently active remaining
// chat becomes main.
func (app *App) RetireChat(ctx context.Context, taskID, chatID string, closeTerminal bool) error {
	task, chat, err := app.chatByID(taskID, chatID)
	if err != nil {
		return err
	}
	chats, err := app.loadChats(taskID)
	if err != nil {
		return err
	}
	live := store.LiveChats(chats)
	if task.Kind == store.KindCode && len(live) == 1 && live[0].ID == chatID {
		return errors.New("a code task needs one live chat; hand off instead")
	}
	retiredAt := app.Now()
	var successor *store.Chat
	for index := range chats {
		switch {
		case chats[index].ID == chatID:
			chats[index].Retired, chats[index].RetiredAt, chats[index].Main = true, &retiredAt, false
		case chat.Main && !chats[index].Retired && (successor == nil || chats[index].LastActivity.After(successor.LastActivity)):
			successor = &chats[index]
		}
	}
	if successor != nil {
		successor.Main = true
	}
	if err := app.Store.SaveChats(taskID, chats); err != nil {
		return err
	}
	app.logEvent(taskID, "chat_retired", map[string]any{"chat": chatID})
	if closeTerminal {
		return app.surfaceFor(ctx, chat).Close(ctx, task, chat)
	}
	return nil
}

// ToggleChatNeed flips whether a chat waits on the person, for when they say so themselves.
func (app *App) ToggleChatNeed(taskID, chatID string) (store.Chat, error) {
	task, chat, err := app.chatByID(taskID, chatID)
	if err != nil {
		return chat, err
	}
	wasParked := task.Parked
	app.setChatNeed(&task, &chat, !chat.NeedsMe)
	if err := app.saveChat(taskID, chat); err != nil {
		return chat, err
	}
	if task.Parked != wasParked {
		return chat, app.Store.Save(&task)
	}
	return chat, nil
}
