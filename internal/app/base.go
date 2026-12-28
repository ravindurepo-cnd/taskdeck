package app

import (
	"context"
	"fmt"
	"strings"
)

// resolveBase is the branch a new ticket's worktree starts from, and where that choice came
// from: the requested base; else base_branches in config.json (the same folder however its path
// is spelled); else the remote's default branch. A new ticket is independent work, so it never starts from the caller's branch.
func (app *App) resolveBase(ctx context.Context, repoRoot, requested string) (string, string, error) {
	if base := strings.TrimSpace(requested); base != "" {
		return base, "--base", nil
	}
	for configuredRepo, base := range app.Config.BaseBranches {
		if strings.TrimSpace(base) != "" && comparablePath(expandHome(configuredRepo)) == comparablePath(repoRoot) {
			return strings.TrimSpace(base), "base_branches in config.json", nil
		}
	}
	if remoteHead, err := app.git(ctx, "-C", repoRoot, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); err == nil && remoteHead != "" {
		return strings.TrimPrefix(remoteHead, "origin/"), "the remote's default branch", nil
	}
	return "", "", fmt.Errorf("no base branch for %s; pass --base", repoRoot)
}
