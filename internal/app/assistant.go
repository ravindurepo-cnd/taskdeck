package app

import (
	"context"
	"errors"
	"os"
	"taskdeck/internal/orca"
	"time"

	"taskdeck/internal/claude"
	"taskdeck/internal/config"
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
// been quiet for 30 minutes, or closes it when it is open. It reports whether it is now open.
func (app *App) ToggleAssistant(ctx context.Context) (bool, error) {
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
	state.AssistantSession, state.AssistantStarted = NewSessionID(), app.Now()
	_ = config.SaveState(app.Home, state)
	return app.claudeCommand(append(arguments, "--session-id", state.AssistantSession)...)
}

// OpenAssistantInOrca opens the assistant in an Orca terminal titled "✦ Ask" in the Orca
// workspace that contains the taskdeck folder, starting it fresh when asked; an open one is
// brought to the front instead of opening another.
func (app *App) OpenAssistantInOrca(ctx context.Context, fresh bool) error {
	home, found := app.orcaHomeFor(ctx, app.Home)
	if !found {
		return errors.New("Add the folder ~/.taskdeck to Orca to use Ask here")
	}
	if app.askTerminal != "" {
		if terminals, err := app.Orca.Terminals(ctx, home); err == nil {
			for _, terminal := range terminals {
				if terminal.Handle != app.askTerminal {
					continue
				}
				if !fresh {
					return app.Orca.SwitchTo(ctx, terminal.Handle)
				}
				_ = app.Orca.CloseTerminal(ctx, terminal.Handle)
			}
		}
	}
	terminal, err := app.Orca.CreateTerminal(ctx, home, "✦ Ask", orca.InFolder(app.Home, app.assistantCommand(fresh)), true)
	if err == nil {
		app.askTerminal = terminal.Handle
	}
	return err
}
