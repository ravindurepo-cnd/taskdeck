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
	// Here is set by the home screen and the panel: the chat starts where the person is, not
	// where the caller chat runs.
	Here bool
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
	agentKind := valueOr(request.Agent, store.AgentClaude)
	if _, err := app.agentFor(agentKind); err != nil {
		return store.Chat{}, "", err
	}
	surface := app.startingSurface(ctx, caller)
	if request.Here {
		surface = app.chosenSurface(ctx)
	}
	chat, err := app.addChat(task.ID, store.Chat{Name: name, Agent: agentKind, ParentChat: caller.ID, Created: app.Now(),
		Surface: surface.Name(), State: store.ChatIdle, LastActivity: app.Now()})
	if err != nil {
		return store.Chat{}, "", err
	}
	sourceDirectory := valueOr(caller.Directory, task.WorkDir())
	if request.SameWorktree {
		chat.Directory, chat.Branch = sourceDirectory, caller.Branch
	} else {
		chats, _ := app.Store.LoadChats(task.ID)
		if err := app.createChatWorktree(ctx, task, chats, caller, sourceDirectory, &chat); err != nil {
			_ = app.removeChat(task.ID, chat.ID)
			return store.Chat{}, "", err
		}
	}
	briefPath, err := app.saveChatBrief(task.ID, chat.ID, brief)
	if err != nil {
		_ = app.removeChat(task.ID, chat.ID)
		return store.Chat{}, "", err
	}
	prepared := chat
	prepared.BriefPath = briefPath
	if chat, err = app.changeChat(task.ID, chat.ID, func(current *store.Chat) error {
		current.Directory, current.Branch, current.OrcaWorkspace = prepared.Directory, prepared.Branch, prepared.OrcaWorkspace
		current.BriefPath = prepared.BriefPath
		return nil
	}); err != nil {
		return store.Chat{}, "", err
	}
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
		request := orca.CreateWorktreeRequest{RepoPath: repoRoot, Name: Slug(chat.Name), BaseBranch: branch, DisplayName: chat.Name}
		request.ParentPath = app.parentWorkspace(ctx, chats, sourceDirectory)
		request.NoParent = request.ParentPath == ""
		worktree, err := app.Orca.CreateWorktree(ctx, request)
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

// parentWorkspace is the Orca workspace a new chat's workspace sits under: the one holding the
// task's main chat (its own folder, or the workspace containing it), else none.
func (app *App) parentWorkspace(ctx context.Context, chats []store.Chat, sourceDirectory string) string {
	folder := sourceDirectory
	if main, ok := store.MainChat(chats); ok && main.Directory != "" {
		if main.OrcaHome != "" {
			return main.OrcaHome
		}
		folder = main.Directory
	}
	if home, found := app.orcaHomeFor(ctx, folder); found {
		return home
	}
	return ""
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

// HandoffRequest asks to replace the caller's chat with a fresh one. CloseOldChat is set by the
// home screen and the panel: the old chat's terminal is closed and the new one brought to the
// front. Commands leave both alone, since an agent may be handing itself off.
type HandoffRequest struct {
	Caller       Caller
	Brief        string
	CloseOldChat bool
}

// Handoff starts a fresh chat in the caller's folder from a brief (taskdeck writes one from the
// chat's transcript when none is given), makes it main when the caller was, and retires the
// caller. The new chat is saved and started before anything else changes; the caller's
// terminal is closed only when CloseOldChat asks.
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
	var fresh store.Chat
	if err := app.updateChats(task.ID, func(chats []store.Chat) ([]store.Chat, error) {
		fresh = newChatIn(chats, store.Chat{Name: nextHandoffName(caller.Name, chats), Agent: caller.Agent,
			Directory: caller.Directory, Branch: caller.Branch, ParentChat: caller.ParentChat, Created: app.Now(),
			Surface: caller.Surface, OrcaWorkspace: caller.OrcaWorkspace, State: store.ChatIdle, LastActivity: app.Now()}, app.Now())
		return append(chats, fresh), nil
	}); err != nil {
		return store.Chat{}, "", err
	}
	briefPath, err := app.saveChatBrief(task.ID, fresh.ID, brief)
	if err != nil {
		_ = app.removeChat(task.ID, fresh.ID)
		return store.Chat{}, "", err
	}
	if fresh, err = app.changeChat(task.ID, fresh.ID, func(current *store.Chat) error {
		current.BriefPath = briefPath
		return nil
	}); err != nil {
		return store.Chat{}, "", err
	}
	prompt := FirstPrompt(task, fresh, briefPath, GlossaryPaths(valueOr(caller.Directory, task.WorkDir())))
	started, _, err := app.startChat(ctx, task, fresh, prompt, request.CloseOldChat)
	if err != nil {
		return started, "", err
	}
	if err := app.passOnChat(task.ID, caller.ID, &started); err != nil {
		return started, "", err
	}
	app.logEvent(task.ID, "handoff", map[string]any{"from": caller.ID, "to": started.ID})
	if !request.CloseOldChat {
		return started, fmt.Sprintf("Handed off to %q. This chat is retired; close it when you're done reading.", started.Name), nil
	}
	_ = app.surfaceFor(ctx, caller).Close(ctx, task, caller)
	return started, fmt.Sprintf("handed off %q to %q", caller.Name, started.Name), nil
}

// passOnChat retires the chat a handoff came from and makes the new chat main when the old one
// was. The new chat starts as a plain chat, so its window is never mistaken for the old main
// chat's window from before windows were tagged with their chat.
func (app *App) passOnChat(taskID, fromID string, to *store.Chat) error {
	retiredAt := app.Now()
	return app.updateChats(taskID, func(chats []store.Chat) ([]store.Chat, error) {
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
		return chats, nil
	})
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
	retiredAt := app.Now()
	if err := app.updateChats(taskID, func(chats []store.Chat) ([]store.Chat, error) {
		live := store.LiveChats(chats)
		if task.Kind == store.KindCode && len(live) == 1 && live[0].ID == chatID {
			return nil, errors.New("a code task needs one live chat; hand off instead")
		}
		wasMain := false
		for _, current := range chats {
			if current.ID == chatID {
				wasMain = current.Main
			}
		}
		var successor *store.Chat
		for index := range chats {
			switch {
			case chats[index].ID == chatID:
				chats[index].Retired, chats[index].RetiredAt, chats[index].Main = true, &retiredAt, false
			case wasMain && !chats[index].Retired && (successor == nil || chats[index].LastActivity.After(successor.LastActivity)):
				successor = &chats[index]
			}
		}
		if successor != nil {
			successor.Main = true
		}
		return chats, nil
	}); err != nil {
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
	newly := false
	chat, err := app.changeChat(taskID, chatID, func(current *store.Chat) error {
		newly = app.setChatNeed(taskID, current, !current.NeedsMe)
		return nil
	})
	if err != nil {
		return chat, err
	}
	if newly {
		_, err = app.unparkTask(taskID)
	}
	return chat, err
}

// HandoffSuggested says whether a chat has grown long (resume_max_messages) or old
// (resume_max_age) enough that a handoff would serve better than resuming it.
func (app *App) HandoffSuggested(task store.Task, chat store.Chat) bool {
	if chat.Retired || chat.SessionID == "" {
		return false
	}
	session := app.describeSession(task, linkFromChat(chat))
	if !session.hasTranscript {
		return false
	}
	maxAge := app.Config.ResumeMaxAgeDuration()
	return session.summary.Messages >= app.Config.ResumeMaxMessages ||
		(maxAge > 0 && app.Now().Sub(session.summary.LastActivity) > maxAge)
}
