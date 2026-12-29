package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"taskdeck/internal/runner"
	"taskdeck/internal/store"
)

// snapshotsKept is how many turn snapshots each chat keeps; older ones are let go.
const snapshotsKept = 20

// snapshotIdentity names taskdeck as the author of snapshot commits, so they work in a repository
// with no user configured.
var snapshotIdentity = []string{"GIT_AUTHOR_NAME=taskdeck", "GIT_AUTHOR_EMAIL=taskdeck@localhost",
	"GIT_COMMITTER_NAME=taskdeck", "GIT_COMMITTER_EMAIL=taskdeck@localhost"}

// snapshotInBackground takes a snapshot of each finished turn's folder off the refresh path.
func (app *App) snapshotInBackground(turns []ChatTurn) {
	for _, turn := range turns {
		app.snapshotJobs.Add(1)
		go func(turn ChatTurn) {
			defer app.snapshotJobs.Done()
			if err := app.recordSnapshot(context.Background(), turn.Task.ID, turn.Chat); err != nil {
				app.logEvent(turn.Task.ID, "snapshot_failed", map[string]any{"chat": turn.Chat.ID, "error": err.Error()})
			}
		}(turn)
	}
}

// WaitForSnapshots blocks until background snapshots are done (tests and shutdown).
func (app *App) WaitForSnapshots() {
	app.snapshotJobs.Wait()
}

// recordSnapshot commits the chat's folder as it is now, untracked files included and ignored
// ones left out, through a temporary index so the person's files and index are never touched. A
// folder that has not changed since the newest snapshot is not recorded again. The commit is kept
// under refs/taskdeck/snapshots/<task>/<chat>/, and each chat keeps the newest 20.
func (app *App) recordSnapshot(ctx context.Context, taskID string, chat store.Chat) error {
	folder := chat.Directory
	if folder == "" {
		return nil
	}
	if inside, err := app.gitIn(ctx, folder, nil, "rev-parse", "--is-inside-work-tree"); err != nil || inside != "true" {
		return nil
	}
	head, err := app.gitIn(ctx, folder, nil, "rev-parse", "HEAD")
	if err != nil || head == "" {
		return nil
	}
	indexPath, err := temporaryIndexPath()
	if err != nil {
		return err
	}
	defer os.Remove(indexPath)
	withIndex := append(os.Environ(), "GIT_INDEX_FILE="+indexPath)
	for _, arguments := range [][]string{{"read-tree", "HEAD"}, {"add", "-A"}} {
		if _, err := app.gitIn(ctx, folder, withIndex, arguments...); err != nil {
			return err
		}
	}
	tree, err := app.gitIn(ctx, folder, withIndex, "write-tree")
	if err != nil || tree == "" {
		return errors.Join(errors.New("snapshot: no tree written"), err)
	}
	if count := len(chat.Snapshots); count > 0 {
		if newestTree, _ := app.gitIn(ctx, folder, nil, "rev-parse", chat.Snapshots[count-1].Commit+"^{tree}"); newestTree == tree {
			return nil
		}
	}
	commit, err := app.gitIn(ctx, folder, append(os.Environ(), snapshotIdentity...), "commit-tree", tree, "-p", head,
		"-m", "taskdeck snapshot")
	if err != nil || commit == "" {
		return errors.Join(errors.New("snapshot: no commit written"), err)
	}
	ref := fmt.Sprintf("refs/taskdeck/snapshots/%s/%s/%d", taskID, chat.ID, time.Now().UnixNano())
	if _, err := app.gitIn(ctx, folder, nil, "update-ref", ref, commit); err != nil {
		return err
	}
	var dropped []store.Snapshot
	if _, err := app.changeChat(taskID, chat.ID, func(current *store.Chat) error {
		current.Snapshots = append(current.Snapshots, store.Snapshot{At: app.Now(), Commit: commit, Ref: ref})
		if extra := len(current.Snapshots) - snapshotsKept; extra > 0 {
			dropped = append(dropped, current.Snapshots[:extra]...)
			current.Snapshots = append([]store.Snapshot(nil), current.Snapshots[extra:]...)
		}
		return nil
	}); err != nil {
		return err
	}
	for _, old := range dropped {
		_, _ = app.gitIn(ctx, folder, nil, "update-ref", "-d", old.Ref)
	}
	return nil
}

// gitIn runs git in folder, with environment when it is not nil, and returns its trimmed output.
func (app *App) gitIn(ctx context.Context, folder string, environment []string, arguments ...string) (string, error) {
	output, err := app.Runner.Run(ctx, runner.Command{Dir: folder, Name: "git", Arguments: arguments, Env: environment})
	return strings.TrimSpace(output), err
}

// temporaryIndexPath names a file git can create a fresh index in.
func temporaryIndexPath() (string, error) {
	file, err := os.CreateTemp("", "taskdeck-index-*")
	if err != nil {
		return "", err
	}
	path := file.Name()
	_ = file.Close()
	return path, os.Remove(path)
}
