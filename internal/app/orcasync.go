package app

import (
	"context"
	"os"
	"time"

	"taskdeck/internal/orca"
	"taskdeck/internal/store"
)

// orcaMissingGrace is how long Orca must keep not showing a chat before it counts as closed
// there: a refresh while Orca restarts can miss a chat that is still open.
const orcaMissingGrace = 60 * time.Second

// syncWithOrca keeps tasks in step with Orca's worktrees and chats: chats started in Orca in a
// task's folders become its chats, chats closed in Orca are retired, and a task whose worktree
// Orca listed before and no longer lists, its folder gone, moves to history. With Orca down or
// a list unreadable nothing changes. It returns the tasks it moved to history.
func (app *App) syncWithOrca(ctx context.Context, tasks []store.Task) map[string]bool {
	moved := map[string]bool{}
	if !app.orcaAvailable(ctx) {
		return moved
	}
	listContext, cancel := context.WithTimeout(ctx, stateSourceTimeout)
	defer cancel()
	worktrees, err := app.Orca.Worktrees(listContext)
	if err != nil {
		return moved
	}
	agents, err := app.Orca.Agents(listContext, "")
	if err != nil {
		return moved
	}
	listed := map[string]bool{}
	for _, worktree := range worktrees {
		listed[comparablePath(worktree.Path)] = true
	}
	for _, task := range tasks {
		if task.Worktree == nil || *task.Worktree == "" {
			continue
		}
		if !listed[comparablePath(*task.Worktree)] {
			if task.InOrca && !folderExists(*task.Worktree) {
				app.moveToHistory(task, "worktree removed in Orca")
				moved[task.ID] = true
			}
			continue
		}
		if !task.InOrca {
			_, _ = app.Store.UpdateTask(task.ID, func(current *store.Task) error {
				current.InOrca = true
				return nil
			})
		}
		app.syncOrcaChats(listContext, task, listed, agents)
	}
	return moved
}

// syncOrcaChats adds the chats Orca shows in the task's folders that no chat of the task holds,
// and retires chats Orca has stopped showing for orcaMissingGrace (never the main chat).
func (app *App) syncOrcaChats(ctx context.Context, task store.Task, listed map[string]bool, agents []orca.AgentSession) {
	chats, err := app.loadChats(task.ID)
	if err != nil {
		return
	}
	folders := map[string]bool{comparablePath(*task.Worktree): true}
	for _, chat := range store.LiveChats(chats) {
		if chat.Directory != "" && listed[comparablePath(chat.Directory)] {
			folders[comparablePath(chat.Directory)] = true
		}
	}
	panes := app.panesOfOlderChats(ctx, chats)
	for index := range chats {
		if pane, found := panes[chats[index].ID]; found {
			chats[index].OrcaPane = pane
		}
	}
	shown := map[string]bool{}
	for _, chat := range store.LiveChats(chats) {
		if chat.Surface == store.SurfaceOrca && (chat.OrcaSession != "" || chat.OrcaPane != "") {
			shown[chat.ID] = app.orcaShowsChat(ctx, chat, agents)
		}
	}
	now := app.Now()
	_ = app.updateChats(task.ID, func(current []store.Chat) ([]store.Chat, error) {
		changed := false
		held := map[string]bool{}
		for index := range current {
			chat := &current[index]
			if pane, found := panes[chat.ID]; found && chat.OrcaPane == "" {
				chat.OrcaPane, changed = pane, true
			}
			for _, key := range []string{"session:" + chat.OrcaSession, "pane:" + chat.OrcaPane, "pane:" + chat.WalkPane} {
				held[key] = true
			}
			visible, checked := shown[chat.ID]
			if !checked || chat.Retired {
				continue
			}
			switch {
			case visible && chat.OrcaMissingSince != nil:
				chat.OrcaMissingSince, changed = nil, true
			case !visible && chat.OrcaMissingSince == nil:
				missingSince := now
				chat.OrcaMissingSince, changed = &missingSince, true
			case !visible && !chat.Main && now.Sub(*chat.OrcaMissingSince) >= orcaMissingGrace:
				retiredAt := now
				chat.Retired, chat.RetiredAt, changed = true, &retiredAt, true
				app.logEvent(task.ID, "chat_retired", map[string]any{"chat": chat.ID, "reason": "closed in Orca"})
			}
		}
		for _, agent := range agents {
			if !folders[comparablePath(agent.WorktreePath)] || (agent.SessionID == "" && agent.PaneKey == "") ||
				(agent.SessionID != "" && held["session:"+agent.SessionID]) || (agent.PaneKey != "" && held["pane:"+agent.PaneKey]) {
				continue
			}
			added := store.Chat{ID: store.NextChatID(current), Name: valueOr(agent.Title, "Orca chat"), Agent: store.AgentClaude,
				Directory: agent.WorktreePath, Created: now, Surface: store.SurfaceOrca, State: store.ChatIdle, LastActivity: now,
				OrcaSession: agent.SessionID, OrcaKind: agent.Kind, SessionPending: true, FoundInOrca: true}
			if agent.Kind == "terminal" {
				added.OrcaPane = agent.PaneKey
			}
			if main, found := store.MainChat(current); found {
				added.ParentChat = main.ID
			} else if len(store.LiveChats(current)) == 0 {
				added.Main = true
			}
			current = append(current, added)
			held["session:"+agent.SessionID], held["pane:"+agent.PaneKey] = true, true
			changed = true
			app.logEvent(task.ID, "chat_found", map[string]any{"chat": added.ID, "orca_session": agent.SessionID, "found": "orca"})
		}
		if !changed {
			return nil, store.ErrNoChange
		}
		return current, nil
	})
}

// panesOfOlderChats finds the panes of live chats saved before taskdeck kept panes (they have
// only a terminal handle), by looking their handle up in Orca's tab list.
func (app *App) panesOfOlderChats(ctx context.Context, chats []store.Chat) map[string]string {
	panes := map[string]string{}
	listed := map[string][]orca.Terminal{}
	for _, chat := range store.LiveChats(chats) {
		if chat.Surface != store.SurfaceOrca || chat.OrcaTerminal == "" || chat.OrcaPane != "" {
			continue
		}
		home := valueOr(chat.OrcaHome, chat.Directory)
		if _, read := listed[home]; !read {
			listed[home], _ = app.Orca.Terminals(ctx, home)
		}
		for _, terminal := range listed[home] {
			if terminal.Handle == chat.OrcaTerminal && terminal.PaneKey != "" {
				panes[chat.ID] = terminal.PaneKey
			}
		}
	}
	return panes
}

// orcaShowsChat reports whether Orca still shows the chat: in its agent list by session or pane,
// or, for a terminal chat, as a tab with its pane (a terminal agent drops off the list after Orca
// restarts until it reports again). An unreadable tab list counts as shown.
func (app *App) orcaShowsChat(ctx context.Context, chat store.Chat, agents []orca.AgentSession) bool {
	for _, agent := range agents {
		if (chat.OrcaSession != "" && agent.SessionID == chat.OrcaSession) || (chat.OrcaPane != "" && agent.PaneKey == chat.OrcaPane) {
			return true
		}
	}
	if chat.OrcaPane == "" {
		return false
	}
	terminals, err := app.Orca.Terminals(ctx, valueOr(chat.OrcaHome, chat.Directory))
	if err != nil {
		return true
	}
	for _, terminal := range terminals {
		if terminal.PaneKey == chat.OrcaPane {
			return true
		}
	}
	return false
}

// moveToHistory archives a task taskdeck noticed was ended elsewhere, saying why in its status.
func (app *App) moveToHistory(task store.Task, reason string) {
	_, _ = app.Store.UpdateTask(task.ID, func(current *store.Task) error {
		current.StatusLine = reason
		return nil
	})
	if err := app.Store.Archive(task.ID); err == nil {
		app.logEvent(task.ID, "moved_to_history", map[string]any{"reason": reason})
	}
}

// folderExists reports whether path is a folder on disk.
func folderExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
