package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"taskdeck/internal/claude"
	"taskdeck/internal/config"
	"taskdeck/internal/runner"
	"taskdeck/internal/store"
)

// BriefTimeout bounds one claude -p brief run.
const BriefTimeout = 60 * time.Second

const (
	briefLineLimit       = 15
	briefTranscriptLines = 20
	briefStatusLines     = 10
)

// BriefDue reports whether parking at parkTime should rewrite brief.md: the brief predates
// the park, and the user has typed at least brief_every_turns prompts since it was written.
func (app *App) BriefDue(task store.Task, parkTime time.Time) bool {
	var briefTime time.Time
	if info, err := os.Stat(app.Store.BriefPath(task.ID)); err == nil {
		briefTime = info.ModTime()
	}
	if !briefTime.Before(parkTime) {
		return false
	}
	chats, _ := app.loadChats(task.ID)
	turns := 0
	for _, chat := range store.LiveChats(chats) {
		if session := app.describeSession(task, linkFromChat(chat)); session.hasTranscript {
			turns += session.summary.PromptsSince(briefTime)
		}
	}
	return turns >= app.Config.BriefEveryTurns
}

// WriteBrief rewrites brief.md with claude -p, using prompts/brief.md as the instructions and
// the old brief, recent status lines and the last transcript lines as input. It runs in the
// taskdeck root so no project settings load and Claude Code keeps one project folder for all
// briefs, and it saves no session of its own. On failure the old brief stays and the error
// goes to events.log.
func (app *App) WriteBrief(ctx context.Context, id string) error {
	task, err := app.Store.Load(id)
	if err != nil {
		return err
	}
	timeoutContext, cancel := context.WithTimeout(ctx, BriefTimeout)
	defer cancel()
	output, err := app.Runner.Run(timeoutContext, runner.Command{
		Dir:       app.Home,
		Stdin:     app.briefInput(*task),
		Name:      app.claudePath(),
		Arguments: []string{"-p", "--no-session-persistence", "--tools", ""},
	})
	brief := cleanBrief(output)
	if err == nil && brief == "" {
		err = errors.New("claude returned an empty brief")
	}
	if err == nil {
		err = writeFileAtomically(app.Store.BriefPath(id), brief+"\n")
	}
	if err != nil {
		app.logEvent(id, "brief_failed", map[string]any{"error": err.Error()})
		return err
	}
	app.logEvent(id, "brief", map[string]any{"lines": strings.Count(brief, "\n") + 1})
	return nil
}

func (app *App) briefInput(task store.Task) string {
	instructions := config.ReadPrompt(app.Home, "brief.md", config.DefaultBriefPrompt)
	existingBrief, _ := os.ReadFile(app.Store.BriefPath(task.ID))
	sections := []string{
		strings.TrimSpace(instructions),
		fmt.Sprintf("Task: %s (%s)\nNext action: %s\nCurrent status line: %s",
			task.Title, task.Kind, valueOr(task.NextAction, "-"), valueOr(task.StatusLine, "-")),
		"Existing brief:\n" + valueOr(strings.TrimSpace(string(existingBrief)), "(none)"),
		"Recent status lines, oldest first:\n" + valueOr(app.recentStatusLines(task.ID), "(none)"),
		"Last transcript lines:\n" + valueOr(app.recentTranscriptLines(task), "(no transcript)"),
	}
	if session, ok := app.currentSession(task); ok && session.hasTranscript {
		sections = append(sections, "Full transcript, to mention by path if useful: "+session.transcriptPath)
	}
	return strings.Join(sections, "\n\n") + "\n"
}

func (app *App) recentStatusLines(id string) string {
	events, _ := app.Store.Events(id)
	var lines []string
	for _, event := range events {
		if status, ok := event.Details["status"].(string); ok && status != "" {
			lines = append(lines, "- "+event.Time.Format("01/02/06 15:04")+" "+status)
		}
	}
	if len(lines) > briefStatusLines {
		lines = lines[len(lines)-briefStatusLines:]
	}
	return strings.Join(lines, "\n")
}

func (app *App) recentTranscriptLines(task store.Task) string {
	session, ok := app.currentSession(task)
	if !ok || !session.hasTranscript {
		return ""
	}
	lines, _ := claude.Tail(session.transcriptPath, briefTranscriptLines)
	return strings.Join(lines, "\n")
}

// cleanBrief trims the model's reply, drops a wrapping code fence and caps its length.
func cleanBrief(output string) string {
	text := strings.TrimSpace(output)
	if strings.HasPrefix(text, "```") && strings.HasSuffix(text, "```") {
		text = strings.TrimSuffix(text, "```")
		if newline := strings.Index(text, "\n"); newline >= 0 {
			text = text[newline+1:]
		}
		text = strings.TrimSpace(text)
	}
	lines := strings.Split(text, "\n")
	if len(lines) > briefLineLimit {
		lines = lines[:briefLineLimit]
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// claudePath resolves claude_bin on taskdeck's PATH, falling back to the configured name.
func (app *App) claudePath() string {
	if resolved, err := app.LookPath(app.Config.ClaudeBin); err == nil {
		return resolved
	}
	return app.Config.ClaudeBin
}

// SpawnDetachedBrief starts "taskdeck brief <id>" in its own session so it outlives the TUI
// or CLI that parked the task; a goroutine reaps it if the parent is still running.
func SpawnDetachedBrief(id string) error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	command := exec.Command(executable, "brief", id)
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := command.Start(); err != nil {
		return err
	}
	go func() { _ = command.Wait() }()
	return nil
}

func valueOr(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}
