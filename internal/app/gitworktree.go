package app

import (
	"context"
	"strings"
	"time"
)

// Worktree is one entry of `git worktree list --porcelain`.
type Worktree struct {
	Path     string
	Head     string
	Branch   string
	Detached bool
	Bare     bool
	Prunable bool
}

// BranchName is the branch without refs/heads/, or "detached at <sha>".
func (worktree Worktree) BranchName() string {
	if worktree.Branch != "" {
		return strings.TrimPrefix(worktree.Branch, "refs/heads/")
	}
	if len(worktree.Head) >= 7 {
		return "detached at " + worktree.Head[:7]
	}
	return "detached"
}

// parseWorktreeList reads porcelain output: blocks separated by blank lines, the first
// block being the main worktree.
func parseWorktreeList(output string) []Worktree {
	var worktrees []Worktree
	var current *Worktree
	for _, line := range strings.Split(output, "\n") {
		field, value, _ := strings.Cut(strings.TrimRight(line, "\r"), " ")
		switch field {
		case "worktree":
			worktrees = append(worktrees, Worktree{Path: value})
			current = &worktrees[len(worktrees)-1]
		case "HEAD":
			if current != nil {
				current.Head = value
			}
		case "branch":
			if current != nil {
				current.Branch = value
			}
		case "detached":
			if current != nil {
				current.Detached = true
			}
		case "bare":
			if current != nil {
				current.Bare = true
			}
		case "prunable":
			if current != nil {
				current.Prunable = true
			}
		}
	}
	return worktrees
}

func (app *App) listWorktrees(ctx context.Context, repo string) ([]Worktree, error) {
	output, err := app.git(ctx, "-C", repo, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	return parseWorktreeList(output), nil
}

// lastCommitTime is when the worktree's HEAD was committed, zero if unknown.
func (app *App) lastCommitTime(ctx context.Context, path string) time.Time {
	output, err := app.git(ctx, "-C", path, "log", "-1", "--format=%cI")
	if err != nil {
		return time.Time{}
	}
	moment, err := time.Parse(time.RFC3339, strings.TrimSpace(output))
	if err != nil {
		return time.Time{}
	}
	return moment
}
