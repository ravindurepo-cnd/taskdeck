package app

import (
	"context"
	"errors"
	"os"
	"time"

	"taskdeck/internal/claude"
	"taskdeck/internal/config"
	"taskdeck/internal/orca"
	"taskdeck/internal/store"
)

// assistantIdleLimit is how long the assistant chat may sit quiet before it starts over.
const assistantIdleLimit = 30 * time.Minute

// assistantInstructions are appended to the assistant's system prompt: what taskdeck is and
// which files change how it reads and ranks work.
const assistantInstructions = `You are taskdeck's assistant, opened beside its home screen. taskdeck is the user's
terminal to-do list: coding tasks, each with a Claude Code chat in a git worktree, and plain
tasks such as emails and reviews. You run in its data folder (the current directory). Help the
user change how taskdeck reads and orders their work, or answer questions about their tasks.

Files you may change (plain text, read every time they are used):
- prompts/summary.md: how a finished agent turn becomes a task's status, next action, whose
  move it is, what it waits on and when to check back.
- prompts/update.md: how the user's typed updates are read.
- prompts/brief.md: how briefs (the Summary on each task card) are written.
- prompts/investigate.md: the first prompt of a new code task.
- prompts/preferences.md: the user's standing preferences, read with summary.md and update.md
  (for example "CircleCI usually takes 20 minutes").
- config.json: stale_after_default, resume_max_messages, resume_max_age, brief_every_turns,
  summary_model, auto_summary, notifications, mouse, default_repo.

Tasks are in tasks/<id>/ (task.json, brief.md, events.log, sessions/). Read them to answer
questions; change one only when asked, and keep the JSON valid.

The list order itself follows fixed rules: whose move it is (needs me, in progress, parked),
then due date, priority and least recently touched. You shape it through the prompts and
preferences above, not by changing taskdeck's code.

Keep edits small and say what you changed. This chat starts over after 30 minutes of quiet.`

// AssistantOpen reports whether the assistant pane is open beside the home screen.
func (app *App) AssistantOpen(ctx context.Context) bool {
	homeID, found, err := app.Tmux.FindHome(ctx)
	if err != nil || !found {
		return false
	}
	_, open, _ := app.Tmux.FindAssistantPane(ctx, homeID)
	return open
}

// ToggleAssistant opens the assistant beside the home screen, resuming its chat unless it has
// been quiet for 30 minutes, or closes it when it is open. It reports whether it is now open. In
// Orca it shows Ask as an Orca chat instead.
func (app *App) ToggleAssistant(ctx context.Context) (bool, error) {
	if app.Here == store.SurfaceOrca {
		return true, app.OpenAssistantInOrca(ctx, false)
	}
	homeID, paneID, open, err := app.assistantPane(ctx)
	if err != nil {
		return false, err
	}
	if open {
		return false, app.Tmux.KillPane(ctx, paneID)
	}
	_, err = app.Tmux.OpenAssistantPane(ctx, homeID, app.Home, app.assistantCommand(false))
	return err == nil, err
}

// ClearAssistant starts the assistant over with an empty chat, opening it if needed.
func (app *App) ClearAssistant(ctx context.Context) error {
	homeID, paneID, open, err := app.assistantPane(ctx)
	if err != nil {
		return err
	}
	if open {
		return app.Tmux.RespawnPane(ctx, paneID, app.Home, app.assistantCommand(true))
	}
	_, err = app.Tmux.OpenAssistantPane(ctx, homeID, app.Home, app.assistantCommand(true))
	return err
}

// clearIdleAssistant starts an open assistant over once it has been quiet for 30 minutes.
func (app *App) clearIdleAssistant(ctx context.Context) {
	_, paneID, open, err := app.assistantPane(ctx)
	if err != nil || !open || !app.isAssistantIdle() {
		return
	}
	_ = app.Tmux.RespawnPane(ctx, paneID, app.Home, app.assistantCommand(true))
}

func (app *App) assistantPane(ctx context.Context) (homeID, paneID string, open bool, err error) {
	if !app.Tmux.Inside() {
		return "", "", false, errors.New("the assistant opens inside the taskdeck workspace; run taskdeck")
	}
	homeID, found, err := app.Tmux.FindHome(ctx)
	if err != nil || !found {
		return "", "", false, errors.New("the home window is not open")
	}
	paneID, open, err = app.Tmux.FindAssistantPane(ctx, homeID)
	return homeID, paneID, open, err
}

// isAssistantIdle reports whether the assistant's chat was last written (or, unused, started)
// more than 30 minutes ago.
func (app *App) isAssistantIdle() bool {
	state := config.LoadState(app.Home)
	if state.AssistantSession == "" {
		return true
	}
	lastActive := state.AssistantStarted
	if path, found := claude.TranscriptPath(app.ClaudeProjectsRoot, app.Home, state.AssistantSession); found {
		if info, err := os.Stat(path); err == nil && info.ModTime().After(lastActive) {
			lastActive = info.ModTime()
		}
	}
	return app.Now().Sub(lastActive) > assistantIdleLimit
}

// assistantCommand resumes the assistant's chat, or starts a new one when asked to or when it
// has been quiet too long; a new chat is remembered in state.json.
func (app *App) assistantCommand(fresh bool) []string {
	state := config.LoadState(app.Home)
	arguments := []string{"--append-system-prompt", assistantInstructions}
	if !fresh && !app.isAssistantIdle() {
		return app.claudeCommand(append(arguments, "--resume", state.AssistantSession)...)
	}
	session, started := NewSessionID(), app.Now()
	_ = config.UpdateState(app.Home, func(state *config.State) {
		state.AssistantSession, state.AssistantStarted = session, started
	})
	return app.claudeCommand(append(arguments, "--session-id", session)...)
}

// OpenAssistantInOrca shows Ask in Orca: an Orca chat in the taskdeck folder, in the view the
// person's Chat | CLI setting picks, with the assistant's instructions as its first message. An
// open Ask is brought back (Orca cannot switch to a chat-view tab, so for one it shows the
// taskdeck folder); fresh starts a new one.
func (app *App) OpenAssistantInOrca(ctx context.Context, fresh bool) error {
	if err := app.requireTaskdeckFolder(ctx); err != nil {
		return err
	}
	state := config.LoadState(app.Home)
	if !fresh {
		surface := orcaSurface{app: app}
		ask := store.Chat{Directory: app.Home, OrcaHome: app.Home, OrcaSession: state.AskOrcaSession, OrcaPane: state.AskOrcaPane}
		place, found, err := surface.find(ctx, ask)
		if err != nil {
			return err
		}
		if found {
			if place.chatView {
				return app.Orca.ActivateWorktree(ctx, app.Home)
			}
			return app.Orca.SwitchTo(ctx, place.terminal.Handle)
		}
	}
	launched, err := app.Orca.LaunchAgent(ctx, orca.LaunchRequest{Agent: store.AgentClaude, WorktreePath: app.Home,
		Prompt: assistantInstructions + "\n\nSay in one short line what you can help with.", Focus: true})
	if err != nil {
		return err
	}
	return config.UpdateState(app.Home, func(state *config.State) {
		state.AskOrcaSession, state.AskOrcaPane = launched.SessionID, launched.PaneKey
	})
}
