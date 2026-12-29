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
	"taskdeck/internal/orca"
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

// addCodeTask creates a branch and worktree for the task (through Orca, as a top-level
// workspace, when new chats start in Orca), the task folder, and its main chat, started with the
// brief, the investigation prompt, or nothing. Run from a chat, the repo defaults to the caller
// chat's repo, the task records where it was split from, and the branch must start from the
// repo's base; otherwise a missing base leaves the branch at the repo's current checkout.
func (app *App) addCodeTask(ctx context.Context, request AddRequest) (AddResult, error) {
	repo := strings.TrimSpace(request.Repo)
	if repo == "" && request.Caller != nil {
		callerRoot, err := app.repoRootOf(ctx, request.Caller.Task, valueOr(request.Caller.Chat.Directory, request.Caller.Task.WorkDir()))
		if err == nil {
			repo = callerRoot
		}
	}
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
	base, baseSource, baseErr := app.resolveBase(ctx, repoRoot, request.Base)
	if baseErr != nil && request.Caller != nil {
		return AddResult{}, baseErr
	}
	branch := Slug(request.Title)
	if branch == "" {
		branch = "task-" + app.Now().Format("20060102-150405")
	}
	surface := app.chosenSurface(ctx)
	if request.Caller != nil {
		surface = app.startingSurface(ctx, request.Caller.Chat)
	}
	worktree, orcaWorkspace, err := app.createTaskWorktree(ctx, surface.Name(), repoRoot, branch, base, request.Title)
	if err != nil {
		return AddResult{}, err
	}
	_ = config.UpdateState(app.Home, func(state *config.State) { state.LastRepo = repoRoot })
	task := app.newTask(request)
	task.Worktree = &worktree
	task.Repo = &repoRoot
	task.Ticket = strings.TrimSpace(request.TicketKey)
	task.Base = base
	if request.Caller != nil {
		task.SplitFrom = request.Caller.Task.ID
	}
	task.StatusLine = "waiting for your first instruction"
	if request.StartInvestigation {
		task.StatusLine = "investigating the ticket"
	}
	if err := app.Store.Create(task, app.Now()); err != nil {
		return AddResult{}, err
	}
	if err := app.writeTaskNotes(task, valueOr(request.Ticket, request.TicketKey)); err != nil {
		return AddResult{Task: task}, err
	}
	app.logEvent(task.ID, "add", map[string]any{"kind": task.Kind, "title": task.Title,
		"worktree": worktree, "branch": branch, "base": base, "split_from": task.SplitFrom})
	result, err := app.startMainChat(ctx, task, request, worktree, branch, surface.Name(), orcaWorkspace)
	if err != nil {
		return AddResult{Task: task}, fmt.Errorf("worktree %s is ready, but the agent did not "+
			"start: %w", worktree, err)
	}
	if base != "" {
		result.Message = fmt.Sprintf("added %s on %s from %s (%s)", task.Title, branch, base, baseSource)
	}
	return result, nil
}

// createTaskWorktree makes the task's branch and worktree: through Orca as a top-level
// workspace, or with git next to the repo. An empty base branches from the repo's checkout.
func (app *App) createTaskWorktree(ctx context.Context, surface, repoRoot, branch, base, title string) (string, string, error) {
	if surface == store.SurfaceOrca {
		created, err := app.Orca.CreateWorktree(ctx, orca.CreateWorktreeRequest{RepoPath: repoRoot, Name: branch,
			BaseBranch: base, NoParent: true, DisplayName: title})
		if err != nil {
			return "", "", err
		}
		return created.Path, created.ID, nil
	}
	worktree := filepath.Join(filepath.Dir(repoRoot), filepath.Base(repoRoot)+"-"+branch)
	if _, err := os.Stat(worktree); err == nil {
		return "", "", fmt.Errorf("%s already exists; pick another title", worktree)
	}
	arguments := []string{"-C", repoRoot, "worktree", "add", worktree, "-b", branch}
	if base != "" {
		arguments = append(arguments, base)
	}
	if _, err := app.git(ctx, arguments...); err != nil {
		return "", "", err
	}
	return worktree, "", nil
}

// startMainChat starts the new task's main chat in its worktree, with the brief when one was
// given, else the investigation prompt when asked for, else no prompt.
func (app *App) startMainChat(ctx context.Context, task *store.Task, request AddRequest, worktree, branch, surface,
	orcaWorkspace string) (AddResult, error) {
	chat := store.Chat{ID: "c1", Name: "main", Main: true, Directory: worktree, Branch: branch, Surface: surface,
		OrcaWorkspace: orcaWorkspace, State: store.ChatIdle, LastActivity: app.Now()}
	prompt := ""
	switch {
	case strings.TrimSpace(request.Brief) != "":
		briefPath, err := app.saveChatBrief(task.ID, chat.ID, strings.TrimSpace(request.Brief))
		if err != nil {
			return AddResult{}, err
		}
		chat.BriefPath = briefPath
		prompt = FirstPrompt(*task, chat, briefPath, GlossaryPaths(worktree))
	case request.StartInvestigation:
		prompt = app.investigationPrompt(valueOr(strings.TrimSpace(request.Ticket), task.Title))
	}
	started, _, err := app.startChat(ctx, *task, chat, prompt, request.Caller == nil)
	if err != nil {
		return AddResult{}, err
	}
	message := fmt.Sprintf("added %s: %s is running in %s", task.Title, started.Agent, worktree)
	if surface == store.SurfaceTmux && !app.Tmux.Inside() {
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
