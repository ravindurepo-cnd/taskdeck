package app

import (
	"context"
	"path/filepath"
	"time"

	"taskdeck/internal/orca"
	"taskdeck/internal/store"
)

// writeBackToOrca keeps the Orca workspaces of a task's chats in step with taskdeck, so Orca's
// sidebar and phone app show it: the comment is the task's shown status and next action, written
// only when it changes; the unread dot is set once for each new need of a chat in that
// workspace. taskdeck never clears the dot: Orca and the person do.
func (app *App) writeBackToOrca(ctx context.Context, task *store.Task, chats []store.Chat) {
	directories := orcaDirectories(chats)
	if len(directories) == 0 || !app.orcaAvailable(ctx) {
		return
	}
	now := app.Now()
	status, next := store.ShownStatus(*task, chats, now)
	comment := status
	switch {
	case status != "" && next != "":
		comment = status + " · next: " + next
	case next != "":
		comment = "next: " + next
	}
	changed := false
	if task.OrcaWritten == nil {
		task.OrcaWritten = map[string]store.OrcaFields{}
	}
	for _, directory := range directories {
		written := task.OrcaWritten[directory]
		if comment != "" && comment != written.Comment {
			text := comment
			if app.Orca.SetWorktree(ctx, directory, orcaUpdate(&text, nil)) == nil {
				written.Comment, changed = comment, true
			}
		}
		if need := newestNeedIn(chats, directory, now); need != "" && need != written.UnreadFor {
			unread := true
			if app.Orca.SetWorktree(ctx, directory, orcaUpdate(nil, &unread)) == nil {
				written.UnreadFor, changed = need, true
			}
		}
		task.OrcaWritten[directory] = written
	}
	if changed {
		written := task.OrcaWritten
		_, _ = app.Store.UpdateTask(task.ID, func(current *store.Task) error {
			if current.OrcaWritten == nil {
				current.OrcaWritten = map[string]store.OrcaFields{}
			}
			for directory, fields := range written {
				current.OrcaWritten[directory] = fields
			}
			return nil
		})
	}
}

// markOrcaWorkspacesCompleted sets the Orca workspaces of a finished task's chats to completed.
func (app *App) markOrcaWorkspacesCompleted(ctx context.Context, chats []store.Chat) {
	directories := orcaDirectories(chats)
	if len(directories) == 0 || !app.orcaAvailable(ctx) {
		return
	}
	completed := "completed"
	for _, directory := range directories {
		_ = app.Orca.SetWorktree(ctx, directory, orcaStatusUpdate(&completed))
	}
}

// orcaDirectories lists the folders of the live chats that run in Orca in a workspace of their
// own, each once; a workspace other chats and tasks share is never written to.
func orcaDirectories(chats []store.Chat) []string {
	seen := map[string]bool{}
	var directories []string
	for _, chat := range store.LiveChats(chats) {
		directory := filepath.Clean(chat.Directory)
		if chat.Surface != store.SurfaceOrca || chat.Directory == "" || seen[directory] || !ownsItsWorkspace(chat) {
			continue
		}
		seen[directory] = true
		directories = append(directories, directory)
	}
	return directories
}

// newestNeedIn names the newest need among the chats in directory, as "<chat>@<activity>", or ""
// when none of them needs the person.
func newestNeedIn(chats []store.Chat, directory string, now time.Time) string {
	newest := ""
	var newestAt time.Time
	for _, chat := range store.LiveChats(chats) {
		if filepath.Clean(chat.Directory) != directory || !store.ChatNeedsPerson(chat, now) {
			continue
		}
		if newest == "" || chat.LastActivity.After(newestAt) {
			newest, newestAt = chat.ID+"@"+chat.LastActivity.UTC().Format(time.RFC3339Nano), chat.LastActivity
		}
	}
	return newest
}

func orcaUpdate(comment *string, unread *bool) orca.WorktreeUpdate {
	return orca.WorktreeUpdate{Comment: comment, Unread: unread}
}

func orcaStatusUpdate(status *string) orca.WorktreeUpdate {
	return orca.WorktreeUpdate{WorkspaceStatus: status}
}
