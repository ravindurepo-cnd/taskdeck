package app

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"taskdeck/internal/config"
	"taskdeck/internal/store"
)

// OrcaWorktree is an Orca worktree no task holds, for the "not in taskdeck" list.
type OrcaWorktree struct {
	Path     string
	Name     string
	Branch   string
	RepoPath string
}

// UnlinkedWorktrees lists Orca's worktrees that belong to no task (live or in history), leaving
// out each project's own checkout, the taskdeck folder and the worktrees the person ignored.
func (app *App) UnlinkedWorktrees(ctx context.Context) ([]OrcaWorktree, error) {
	if !app.orcaAvailable(ctx) {
		return nil, nil
	}
	worktrees, err := app.Orca.Worktrees(ctx)
	if err != nil {
		return nil, err
	}
	repos, err := app.Orca.Repos(ctx)
	if err != nil {
		return nil, err
	}
	skipped := map[string]bool{comparablePath(app.Home): true}
	repoPaths := map[string]string{}
	for _, repo := range repos {
		skipped[comparablePath(repo.Path)] = true
		repoPaths[repo.ID] = repo.Path
	}
	for _, ignored := range config.LoadState(app.Home).OrcaIgnored {
		skipped[comparablePath(ignored)] = true
	}
	for _, folder := range app.taskFolders() {
		skipped[comparablePath(folder)] = true
	}
	var unlinked []OrcaWorktree
	for _, worktree := range worktrees {
		if worktree.IsMain || skipped[comparablePath(worktree.Path)] {
			continue
		}
		unlinked = append(unlinked, OrcaWorktree{Path: worktree.Path, Name: valueOr(worktree.DisplayName, worktree.Branch),
			Branch: worktree.Branch, RepoPath: repoPaths[worktree.RepoID]})
	}
	sort.SliceStable(unlinked, func(first, second int) bool { return unlinked[first].Name < unlinked[second].Name })
	return unlinked, nil
}

// taskFolders are the worktrees and chat folders of every task, live or in history.
func (app *App) taskFolders() []string {
	tasks, _, _ := app.Store.List()
	tasks = append(tasks, app.Store.ListArchived()...)
	var folders []string
	for _, task := range tasks {
		if task.Worktree != nil {
			folders = append(folders, *task.Worktree)
		}
		chats, _ := app.loadChats(task.ID)
		for _, chat := range chats {
			folders = append(folders, chat.Directory)
		}
	}
	return folders
}

// BringIn makes a task of an Orca worktree; the chats Orca shows there join it on the next
// refresh.
func (app *App) BringIn(_ context.Context, worktree OrcaWorktree) (*store.Task, error) {
	task := app.newTask(AddRequest{Title: worktree.Name, Kind: store.KindCode})
	path := worktree.Path
	task.Worktree, task.InOrca, task.StatusLine = &path, true, "brought in from Orca"
	if worktree.RepoPath != "" {
		repo := worktree.RepoPath
		task.Repo = &repo
	}
	if err := app.Store.Create(task, app.Now()); err != nil {
		return nil, err
	}
	app.logEvent(task.ID, "brought_in", map[string]any{"worktree": path})
	return task, nil
}

// DeleteOrcaWorktree removes a worktree from Orca, discarding what is unsaved in it.
func (app *App) DeleteOrcaWorktree(ctx context.Context, path string) error {
	return app.Orca.RemoveWorktree(ctx, path, true)
}

// IgnoreWorktree hides an Orca worktree from taskdeck for good.
func (app *App) IgnoreWorktree(path string) error {
	return config.UpdateState(app.Home, func(state *config.State) { state.OrcaIgnored = append(state.OrcaIgnored, path) })
}

// SetOrcaChecklistDone records that the person sorted Orca's worktrees once.
func (app *App) SetOrcaChecklistDone() error {
	return config.UpdateState(app.Home, func(state *config.State) { state.OrcaChecklistDone = true })
}

// OrcaChecklistNeeded reports whether the home in Orca should first show the checklist of
// Orca's worktrees: never shown yet, and there is something to sort.
func (app *App) OrcaChecklistNeeded(ctx context.Context) bool {
	if app.Here != store.SurfaceOrca || config.LoadState(app.Home).OrcaChecklistDone {
		return false
	}
	unlinked, err := app.UnlinkedWorktrees(ctx)
	return err == nil && len(unlinked) > 0
}

// UnsavedWork says what in folder is not saved elsewhere: uncommitted files and commits on no
// remote ("" when nothing, or when the folder is not a git checkout).
func (app *App) UnsavedWork(ctx context.Context, folder string) string {
	status, err := app.gitIn(ctx, folder, nil, "status", "--porcelain")
	if err != nil {
		return ""
	}
	files := 0
	for _, line := range strings.Split(status, "\n") {
		if strings.TrimSpace(line) != "" {
			files++
		}
	}
	unpushed, err := app.gitIn(ctx, folder, nil, "rev-list", "--count", "@{upstream}..HEAD")
	if err != nil {
		unpushed, _ = app.gitIn(ctx, folder, nil, "rev-list", "--count", "HEAD", "--not", "--remotes")
	}
	commits, _ := strconv.Atoi(strings.TrimSpace(unpushed))
	var parts []string
	if files > 0 {
		parts = append(parts, countOf(files, "unsaved file"))
	}
	if commits > 0 {
		parts = append(parts, countOf(commits, "unpushed commit"))
	}
	return strings.Join(parts, " and ")
}

// countOf is "1 thing" or "1,234 things".
func countOf(count int, noun string) string {
	digits := strconv.Itoa(count)
	for index := len(digits) - 3; index > 0; index -= 3 {
		digits = digits[:index] + "," + digits[index:]
	}
	if count == 1 {
		return digits + " " + noun
	}
	return digits + " " + noun + "s"
}

// RemoveTaskWorktree removes a finished task's Orca worktree. Without anyway, a worktree with
// unsaved work is kept and what is unsaved is returned, so the person can be asked. A folder
// that is not the task's alone is never removed; every error says the worktree is kept and why.
func (app *App) RemoveTaskWorktree(ctx context.Context, task store.Task, anyway bool) (string, error) {
	if task.Worktree == nil || !task.InOrca {
		return "", nil
	}
	if reason := app.removalRefusal(ctx, task); reason != "" {
		return "", errors.New("its worktree is kept: " + reason)
	}
	if !anyway {
		if unsaved := app.UnsavedWork(ctx, *task.Worktree); unsaved != "" {
			return unsaved, nil
		}
	}
	if err := app.Orca.RemoveWorktree(ctx, *task.Worktree, anyway); err != nil {
		return "", fmt.Errorf("its worktree is kept: %w", err)
	}
	return "", nil
}

// removalRefusal says why the task's worktree must not be removed: it is the taskdeck folder, a
// project's own checkout, or a folder another live task or chat works in; or Orca could not be
// asked. "" when it may go.
func (app *App) removalRefusal(ctx context.Context, task store.Task) string {
	folder := comparablePath(*task.Worktree)
	if folder == comparablePath(app.Home) {
		return "it is the taskdeck folder"
	}
	repos, repoErr := app.Orca.Repos(ctx)
	worktrees, worktreeErr := app.Orca.Worktrees(ctx)
	if repoErr != nil || worktreeErr != nil {
		return "Orca could not be asked about it"
	}
	for _, repo := range repos {
		if comparablePath(repo.Path) == folder {
			return "it is the project's own checkout"
		}
	}
	for _, worktree := range worktrees {
		if worktree.IsMain && comparablePath(worktree.Path) == folder {
			return "it is the project's own checkout"
		}
	}
	tasks, _, _ := app.Store.List()
	for _, other := range tasks {
		if other.ID == task.ID {
			continue
		}
		if other.Worktree != nil && comparablePath(*other.Worktree) == folder {
			return "“" + other.Title + "” works in it too"
		}
		chats, _ := app.loadChats(other.ID)
		for _, chat := range store.LiveChats(chats) {
			if comparablePath(chat.Directory) == folder {
				return "a chat of “" + other.Title + "” works in it"
			}
		}
	}
	return ""
}

// Delete throws a task away: it goes to history marked deleted, and its Orca worktree is
// removed, unsaved work included (the person confirmed that first).
func (app *App) Delete(ctx context.Context, id string) (*store.Task, error) {
	task, err := app.Store.UpdateTask(id, func(current *store.Task) error {
		current.StatusLine = "deleted"
		current.LastTouched = app.Now()
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := app.Store.Archive(task.ID); err != nil {
		return nil, err
	}
	app.logEvent(task.ID, "deleted", nil)
	_, err = app.RemoveTaskWorktree(ctx, *task, true)
	return task, err
}
