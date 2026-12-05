package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"taskdeck/internal/claude"
	"taskdeck/internal/runner"
	"taskdeck/internal/store"
)

// Status lines adopt writes when there is no agent message to use.
const (
	adoptedWithoutSession = "adopted, no previous session found"
	sessionStillOpen      = "session still open in another window"
)

// AdoptRequest names an existing worktree to bring in as a task.
type AdoptRequest struct {
	Path  string
	Title string
	Kind  string
}

// AdoptResult is the adopted task, or the task that already had this worktree.
type AdoptResult struct {
	Task           *store.Task
	AlreadyAdopted bool
	SessionsLinked int
	BriefError     error
}

// AdoptCandidate is a worktree that scan offers for adoption.
type AdoptCandidate struct {
	Worktree   Worktree
	LastCommit time.Time
	Sessions   int
	Missing    bool
}

// Adopt turns an existing git worktree into a parked code task: its Claude Code sessions
// are linked, a brief is written from the newest one, and last_touched is the last real
// activity, so the task ages honestly. It only reads the worktree and the transcripts.
func (app *App) Adopt(ctx context.Context, request AdoptRequest) (AdoptResult, error) {
	path, worktree, mainRepo, err := app.validateWorktree(ctx, request.Path)
	if err != nil {
		return AdoptResult{}, err
	}
	if existing, found := app.taskForWorktree(path); found {
		return AdoptResult{Task: existing, AlreadyAdopted: true}, nil
	}
	kind := valueOr(request.Kind, store.KindCode)
	if !store.IsKnownKind(kind) {
		return AdoptResult{}, fmt.Errorf("unknown kind %q", kind)
	}
	title := strings.TrimSpace(request.Title)
	if title == "" {
		title = titleFromBranch(worktree.BranchName())
	}
	sessions := app.sessionSummaries(path)
	task := &store.Task{Title: title, Kind: kind, StaleAfter: app.Config.StaleAfterDefault,
		Worktree: &path, Repo: &mainRepo}
	if err := app.Store.Create(task, app.Now()); err != nil {
		return AdoptResult{}, err
	}
	for _, session := range sessions {
		_ = app.Store.LinkSession(task.ID, store.SessionLink{SessionID: session.file.SessionID,
			Created: session.summary.FirstActivity, Worktree: path})
	}
	task.Parked = true
	task.LastTouched = app.adoptedLastTouched(ctx, path, sessions)
	task.StatusLine = app.adoptedStatusLine(ctx, path, sessions)
	result := AdoptResult{Task: task, SessionsLinked: len(sessions)}
	if err := app.Store.Save(task); err != nil {
		return result, err
	}
	result.BriefError = app.writeAdoptedBrief(ctx, task, len(sessions) > 0)
	if next := nextActionFromBrief(app.Store.BriefPath(task.ID)); next != "" {
		task.NextAction = next
		_ = app.Store.Save(task)
	}
	app.logEvent(task.ID, "adopted", map[string]any{"worktree": path, "branch": worktree.BranchName(),
		"sessions": len(sessions), "status": task.StatusLine})
	return result, nil
}

// validateWorktree checks that path is the top folder of a git worktree and returns it
// with its worktree entry and the main repository's path.
func (app *App) validateWorktree(ctx context.Context, requested string) (string, Worktree, string, error) {
	absolute, err := filepath.Abs(expandHome(strings.TrimSpace(requested)))
	if err != nil {
		return "", Worktree{}, "", err
	}
	if _, err := os.Stat(absolute); err != nil {
		return "", Worktree{}, "", fmt.Errorf("%s does not exist; if it was a worktree that was "+
			"deleted, run `git worktree prune` in its repository", absolute)
	}
	path, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return "", Worktree{}, "", err
	}
	if inside, err := app.git(ctx, "-C", path, "rev-parse", "--is-inside-work-tree"); err != nil || inside != "true" {
		return "", Worktree{}, "", fmt.Errorf("%s is not inside a git worktree", path)
	}
	top, err := app.git(ctx, "-C", path, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", Worktree{}, "", err
	}
	if filepath.Clean(top) != path {
		return "", Worktree{}, "", fmt.Errorf("%s is a folder inside the worktree %s; adopt %s", path, top, top)
	}
	worktrees, err := app.listWorktrees(ctx, path)
	if err != nil || len(worktrees) == 0 {
		return "", Worktree{}, "", fmt.Errorf("cannot list the worktrees of %s: %v", path, err)
	}
	for _, worktree := range worktrees {
		if filepath.Clean(worktree.Path) == path {
			return path, worktree, worktrees[0].Path, nil
		}
	}
	return "", Worktree{}, "", fmt.Errorf("%s is not in `git worktree list`", path)
}

// taskForWorktree finds an open task that already uses the worktree.
func (app *App) taskForWorktree(path string) (*store.Task, bool) {
	tasks, _, _ := app.Store.List()
	for index := range tasks {
		if tasks[index].Worktree != nil && filepath.Clean(*tasks[index].Worktree) == path {
			return &tasks[index], true
		}
	}
	return nil, false
}

type adoptedSession struct {
	file    claude.SessionFile
	summary claude.Summary
}

// sessionSummaries reads every session recorded in the worktree, newest first.
func (app *App) sessionSummaries(path string) []adoptedSession {
	var sessions []adoptedSession
	for _, file := range claude.SessionsRecordingDir(app.ClaudeProjectsRoot, path, nil) {
		summary, err := app.summaries.read(file.Path)
		if err != nil {
			continue
		}
		sessions = append(sessions, adoptedSession{file: file, summary: summary})
	}
	return sessions
}

func (app *App) adoptedLastTouched(ctx context.Context, path string, sessions []adoptedSession) time.Time {
	var latest time.Time
	for _, session := range sessions {
		if session.summary.LastActivity.After(latest) {
			latest = session.summary.LastActivity
		}
	}
	if latest.IsZero() {
		latest = app.lastCommitTime(ctx, path)
	}
	if latest.IsZero() {
		return app.Now()
	}
	return latest.In(app.Now().Location())
}

func (app *App) adoptedStatusLine(ctx context.Context, path string, sessions []adoptedSession) string {
	if app.isClaudeRunningIn(ctx, path) {
		return sessionStillOpen
	}
	for _, session := range sessions {
		if status := StatusLineFrom(session.summary.LastAgentText); status != "" {
			return status
		}
	}
	return adoptedWithoutSession
}

// isClaudeRunningIn reports whether a claude process has path as its working directory.
func (app *App) isClaudeRunningIn(ctx context.Context, path string) bool {
	output, err := app.Runner.Run(ctx, runner.Command{Name: "lsof",
		Arguments: []string{"-a", "-d", "cwd", "-c", "claude", "-Fn"}})
	if err != nil && output == "" {
		return false
	}
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, "n") && filepath.Clean(line[1:]) == path {
			return true
		}
	}
	return false
}

// writeAdoptedBrief writes the brief from the newest session. Without sessions it writes
// the plain first brief; when claude fails the brief is left empty (the failure is logged).
func (app *App) writeAdoptedBrief(ctx context.Context, task *store.Task, hasSessions bool) error {
	if !hasSessions {
		return app.writeTaskNotes(task, "")
	}
	if err := writeFileAtomically(app.Store.BriefPath(task.ID), ""); err != nil {
		return err
	}
	return app.WriteBrief(ctx, task.ID)
}

// nextActionFromBrief takes the "Next action:" line of a brief, if it names one.
func nextActionFromBrief(briefPath string) string {
	data, err := os.ReadFile(briefPath)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		cleaned := strings.TrimLeft(stripMarkdown(line), "*_ ")
		label, value, found := strings.Cut(cleaned, ":")
		if !found || !strings.EqualFold(strings.TrimSpace(label), "next action") {
			continue
		}
		value = strings.TrimSpace(value)
		if value == "" || strings.HasPrefix(strings.ToLower(value), "none") {
			return ""
		}
		return StatusLineFrom(value)
	}
	return ""
}

func titleFromBranch(branch string) string {
	return strings.Join(strings.Fields(strings.NewReplacer("-", " ", "_", " ").Replace(branch)), " ")
}

// ScanAdoptable lists the worktrees of repo that could be adopted: every worktree except the
// main one and those already linked to a task.
func (app *App) ScanAdoptable(ctx context.Context, repo string) ([]AdoptCandidate, error) {
	absolute, err := filepath.Abs(expandHome(repo))
	if err != nil {
		return nil, err
	}
	worktrees, err := app.listWorktrees(ctx, absolute)
	if err != nil {
		return nil, err
	}
	var candidates []AdoptCandidate
	for index, worktree := range worktrees {
		if index == 0 || worktree.Bare {
			continue
		}
		if _, adopted := app.taskForWorktree(filepath.Clean(worktree.Path)); adopted {
			continue
		}
		candidate := AdoptCandidate{Worktree: worktree}
		if _, err := os.Stat(worktree.Path); err != nil || worktree.Prunable {
			candidate.Missing = true
		} else {
			candidate.LastCommit = app.lastCommitTime(ctx, worktree.Path)
			candidate.Sessions = len(claude.SessionsRecordingDir(app.ClaudeProjectsRoot, worktree.Path, nil))
		}
		candidates = append(candidates, candidate)
	}
	return candidates, nil
}

// ParseSelection reads "1,3-5" or "all" into 1-based positions, in order, without repeats.
func ParseSelection(text string, count int) ([]int, error) {
	text = strings.TrimSpace(strings.ToLower(text))
	if text == "" {
		return nil, nil
	}
	if text == "all" {
		selection := make([]int, count)
		for index := range selection {
			selection[index] = index + 1
		}
		return selection, nil
	}
	seen := map[int]bool{}
	var selection []int
	for _, part := range strings.Split(text, ",") {
		part = strings.TrimSpace(part)
		first, last, isRange := strings.Cut(part, "-")
		start, err := strconv.Atoi(strings.TrimSpace(first))
		end := start
		if err == nil && isRange {
			end, err = strconv.Atoi(strings.TrimSpace(last))
		}
		if err != nil || start < 1 || end > count || start > end {
			return nil, fmt.Errorf("%q is not a number or range between 1 and %d", part, count)
		}
		for position := start; position <= end; position++ {
			if !seen[position] {
				seen[position] = true
				selection = append(selection, position)
			}
		}
	}
	return selection, nil
}

// SortedCandidates orders scan results by most recent commit first, missing ones last.
func SortedCandidates(candidates []AdoptCandidate) []AdoptCandidate {
	sorted := append([]AdoptCandidate(nil), candidates...)
	sort.SliceStable(sorted, func(first, second int) bool {
		if sorted[first].Missing != sorted[second].Missing {
			return !sorted[first].Missing
		}
		return sorted[first].LastCommit.After(sorted[second].LastCommit)
	})
	return sorted
}
