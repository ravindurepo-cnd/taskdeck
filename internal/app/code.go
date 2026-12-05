package app

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"taskdeck/internal/config"
	"taskdeck/internal/runner"
	"taskdeck/internal/store"
)

const slugLimit = 40

var nonSlugCharacters = regexp.MustCompile(`[^a-z0-9]+`)

// keepWindowOpenScript runs the command given as arguments, then a login shell, so the
// window stays in the worktree after claude exits.
const keepWindowOpenScript = `"$@"; exec "${SHELL:-/bin/zsh}" -l`

// Slug turns a title into a branch-safe name, e.g. "Retry logic: investigate!" becomes
// "retry-logic-investigate".
func Slug(title string) string {
	slug := strings.Trim(nonSlugCharacters.ReplaceAllString(strings.ToLower(title), "-"), "-")
	if len(slug) > slugLimit {
		slug = strings.TrimRight(slug[:slugLimit], "-")
	}
	return slug
}

// NewSessionID returns a random version 4 UUID, the form Claude Code session ids take.
func NewSessionID() string {
	var bytes [16]byte
	_, _ = rand.Read(bytes[:])
	bytes[6] = bytes[6]&0x0f | 0x40
	bytes[8] = bytes[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", bytes[0:4], bytes[4:6], bytes[6:8], bytes[8:10], bytes[10:16])
}

// RememberedRepo is the repo offered for a new code task: the last one used, else
// default_repo from config.json.
func (app *App) RememberedRepo() string {
	if last := config.LoadState(app.Home).LastRepo; last != "" {
		return last
	}
	return app.Config.DefaultRepo
}

// SuggestedRepo is the repo to offer when importing: the remembered one, else the repo of
// an open task.
func (app *App) SuggestedRepo() string {
	if repo := app.RememberedRepo(); repo != "" {
		return repo
	}
	tasks, _, _ := app.Store.List()
	for _, task := range tasks {
		if task.Repo != nil && *task.Repo != "" {
			return *task.Repo
		}
	}
	return ""
}

// addCodeTask creates a branch and worktree next to the repo, the task folder, and a tmux
// window running claude in the worktree, with the investigation prompt when asked for.
func (app *App) addCodeTask(ctx context.Context, request AddRequest) (AddResult, error) {
	repo := strings.TrimSpace(request.Repo)
	if repo == "" {
		repo = app.RememberedRepo()
	}
	if repo == "" {
		return AddResult{}, errors.New("a code task needs a repo: give its path, or set " +
			"default_repo in config.json")
	}
	repoRoot, err := app.git(ctx, "-C", expandHome(repo), "rev-parse", "--show-toplevel")
	if err != nil {
		return AddResult{}, err
	}
	branch := Slug(request.Title)
	if branch == "" {
		branch = "task-" + app.Now().Format("20060102-150405")
	}
	worktree := filepath.Join(filepath.Dir(repoRoot), filepath.Base(repoRoot)+"-"+branch)
	if _, err := os.Stat(worktree); err == nil {
		return AddResult{}, fmt.Errorf("%s already exists; pick another title", worktree)
	}
	if _, err := app.git(ctx, "-C", repoRoot, "worktree", "add", worktree, "-b", branch); err != nil {
		return AddResult{}, err
	}
	_ = config.SaveState(app.Home, config.State{LastRepo: repoRoot})
	task := app.newTask(request)
	task.Worktree = &worktree
	task.Repo = &repoRoot
	task.StatusLine = "waiting for your first instruction"
	if request.StartInvestigation {
		task.StatusLine = "investigating the ticket"
	}
	if err := app.Store.Create(task, app.Now()); err != nil {
		return AddResult{}, err
	}
	if err := app.writeTaskNotes(task, request.Ticket); err != nil {
		return AddResult{Task: task}, err
	}
	app.logEvent(task.ID, "add", map[string]any{"kind": task.Kind, "title": task.Title,
		"worktree": worktree, "branch": branch})
	result, err := app.startAgent(ctx, task, request)
	if err != nil {
		return AddResult{Task: task}, fmt.Errorf("worktree %s is ready, but the agent did not "+
			"start: %w", worktree, err)
	}
	return result, nil
}

// startAgent opens the task's window running a new claude session and shows it.
func (app *App) startAgent(ctx context.Context, task *store.Task, request AddRequest) (AddResult, error) {
	sessionID := NewSessionID()
	arguments := []string{"--session-id", sessionID}
	if request.StartInvestigation {
		ticket := strings.TrimSpace(request.Ticket)
		if ticket == "" {
			ticket = task.Title
		}
		arguments = append(arguments, "--", app.investigationPrompt(ticket))
	}
	windowID, err := app.openTaskWindow(ctx, *task, *task.Worktree, app.claudeCommand(arguments...))
	if err != nil {
		return AddResult{}, err
	}
	app.linkStartedSession(task.ID, sessionID, *task.Worktree)
	if err := app.Tmux.Select(ctx, windowID); err != nil {
		return AddResult{}, err
	}
	message := fmt.Sprintf("added %s: claude is running in %s", task.Title, *task.Worktree)
	if !app.Tmux.Inside() {
		message += "; run: " + app.Tmux.AttachCommand()
	}
	return AddResult{Task: task, Message: message}, nil
}

// investigationPrompt fills prompts/investigate.md with the ticket; a template without the
// {{ticket}} placeholder gets the ticket appended.
func (app *App) investigationPrompt(ticket string) string {
	template := config.ReadPrompt(app.Home, "investigate.md", config.DefaultInvestigatePrompt)
	if strings.Contains(template, config.TicketPlaceholder) {
		return strings.ReplaceAll(template, config.TicketPlaceholder, ticket)
	}
	return strings.TrimRight(template, "\n") + "\n\n" + ticket + "\n"
}

// claudeCommand is the window command that runs claude with arguments. claude is resolved
// on taskdeck's PATH because the tmux server may have been started with a different one.
func (app *App) claudeCommand(arguments ...string) []string {
	command := []string{"/bin/sh", "-c", keepWindowOpenScript, "taskdeck", app.claudePath()}
	return append(command, arguments...)
}

func (app *App) git(ctx context.Context, arguments ...string) (string, error) {
	output, err := app.Runner.Run(ctx, runner.Command{Name: "git", Arguments: arguments})
	return strings.TrimSpace(output), err
}

func expandHome(path string) string {
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	return filepath.Join(userHome, strings.TrimPrefix(path, "~"))
}
