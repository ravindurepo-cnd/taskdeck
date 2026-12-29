package app

import (
	"context"
	"sort"
	"time"

	"taskdeck/internal/claude"
	"taskdeck/internal/store"
)

// ChatTurn is a chat of a task, as a sync saw it.
type ChatTurn struct {
	Task store.Task
	Chat store.Chat
}

type chatSyncOutcome struct {
	changed      bool
	finishedTurn bool
	nowWaiting   bool
	newlyNeeds   bool
}

// syncTaskChats brings every live chat of a task up to date under the task's lock: sessions
// started in its folders, each chat's state and activity, and finished turns. chats.json is
// written only when a chat changed, task.json only when a chat's new need unparks the task; a
// task whose chats cannot be read is left alone.
func (app *App) syncTaskChats(task *store.Task, snapshot stateSnapshot) (changed bool, finished, waiting []ChatTurn) {
	newlyNeeds := false
	err := app.updateChats(task.ID, func(chats []store.Chat) ([]store.Chat, error) {
		chats, discovered := app.discoverChats(*task, chats)
		counts := liveChatsPerDirectory(chats)
		for index := range chats {
			if chats[index].Retired {
				continue
			}
			outcome := app.syncChat(*task, &chats[index], snapshot, counts[comparablePath(chats[index].Directory)])
			changed = changed || outcome.changed
			newlyNeeds = newlyNeeds || outcome.newlyNeeds
			if outcome.finishedTurn {
				finished = append(finished, ChatTurn{Chat: chats[index]})
			}
			if outcome.nowWaiting {
				waiting = append(waiting, ChatTurn{Chat: chats[index]})
			}
		}
		changed = changed || discovered > 0
		if !changed {
			return nil, store.ErrNoChange
		}
		return chats, nil
	})
	if err != nil {
		return false, nil, nil
	}
	if newlyNeeds && task.Parked {
		if updated, unparkErr := app.unparkTask(task.ID); unparkErr == nil {
			*task = *updated
		}
	}
	for index := range finished {
		finished[index].Task = *task
	}
	for index := range waiting {
		waiting[index].Task = *task
	}
	return changed, finished, waiting
}

// syncChat records what the agent tool says about one chat, and takes the agent's latest
// message as the chat's status when it wrote something new. Typing into the chat (it works
// again) clears its need; a block makes it need the person. A turn that ended after the last
// reading is reported once, with the agent's last message as a first status; with readings
// turned off it is the person's move straight away.
func (app *App) syncChat(task store.Task, chat *store.Chat, snapshot stateSnapshot, liveInDirectory int) chatSyncOutcome {
	now := app.Now()
	session := app.describeSession(task, linkFromChat(*chat))
	state := snapshot.stateOf(*chat, liveInDirectory, session.summary, session.hasTranscript, now)
	var outcome chatSyncOutcome
	if state.State != chat.State || state.WaitingFor != chat.WaitingFor {
		previous := chat.State
		chat.State, chat.WaitingFor = state.State, state.WaitingFor
		outcome.changed = true
		if state.State == store.ChatWorking {
			chat.NeedsMe = false
		}
		if state.State == store.ChatBlocked && previous != store.ChatBlocked {
			if session.hasTranscript {
				chat.StatusLine = valueOr(StatusLineFrom(session.summary.LastAgentText), chat.StatusLine)
			}
			outcome.newlyNeeds = app.setChatNeed(task.ID, chat, true)
		}
	}
	if !session.hasTranscript {
		return outcome
	}
	summary := session.summary
	if summary.LastActivity.After(chat.LastActivity) {
		chat.LastActivity = summary.LastActivity.In(now.Location())
		chat.StatusLine = valueOr(StatusLineFrom(summary.LastAgentText), chat.StatusLine)
		outcome.changed = true
	}
	if summary.WaitingOnUser && summary.LastActivity.After(chat.ReadingBasedOn) {
		chat.StatusLine = valueOr(StatusLineFrom(summary.LastAgentText), chat.StatusLine)
		chat.ReadingBasedOn = summary.LastActivity.In(now.Location())
		outcome.changed, outcome.finishedTurn = true, true
		app.logEvent(task.ID, "sync", map[string]any{"chat": chat.ID, "status": chat.StatusLine,
			"agent": chat.State, "session_id": chat.SessionID})
		if !app.Config.AutoSummaryEnabled() && !chat.NeedsMe {
			outcome.newlyNeeds = app.setChatNeed(task.ID, chat, true) || outcome.newlyNeeds
			outcome.nowWaiting = true
		}
	}
	return outcome
}

// setChatNeed is the one place a chat starts or stops needing the person. It reports whether
// the chat newly needs them, which unparks its task (see unparkTask), as a finished agent turn
// always has.
func (app *App) setChatNeed(taskID string, chat *store.Chat, needs bool) bool {
	newly := needs && !chat.NeedsMe
	if newly {
		app.logEvent(taskID, "chat_needs_you", map[string]any{"chat": chat.ID})
	}
	chat.NeedsMe = needs
	return newly
}

// discoverChats finds sessions started in the task's folders that no chat knows yet. A session
// that starts after a chat's own session has ended (for example after /clear) continues that
// chat; any other becomes a new sub-chat named from its title. The repo itself is never
// searched: it is shared by many tasks, so its chats cannot be told apart.
func (app *App) discoverChats(task store.Task, chats []store.Chat) ([]store.Chat, int) {
	known := map[string]bool{}
	for _, chat := range chats {
		known[chat.SessionID] = true
		for _, previous := range chat.PreviousSessions {
			known[previous] = true
		}
	}
	index := app.refreshedChatIndex()
	placed := 0
	for _, directory := range app.discoveryDirectories(task, chats) {
		var found []discoveredSession
		for _, info := range index.ChatsRecording(directory) {
			if !known[info.SessionID] {
				found = append(found, app.datedSession(info))
			}
		}
		sort.SliceStable(found, func(first, second int) bool {
			if !found[first].firstActivity.Equal(found[second].firstActivity) {
				return found[first].firstActivity.Before(found[second].firstActivity)
			}
			return found[first].info.ModTime.Before(found[second].info.ModTime)
		})
		for _, session := range found {
			known[session.info.SessionID] = true
			var wasPlaced bool
			if chats, wasPlaced = app.placeDiscoveredSession(task, chats, session); wasPlaced {
				placed++
			}
		}
	}
	return chats, placed
}

// discoveredSession is a transcript no chat knows yet, with when it was first and last written.
type discoveredSession struct {
	info          claude.ChatInfo
	firstActivity time.Time
	lastActivity  time.Time
}

func (app *App) datedSession(info claude.ChatInfo) discoveredSession {
	session := discoveredSession{info: info, firstActivity: info.ModTime, lastActivity: info.ModTime}
	if summary, err := app.summaries.read(info.Path); err == nil {
		if !summary.FirstActivity.IsZero() {
			session.firstActivity = summary.FirstActivity
		}
		if !summary.LastActivity.IsZero() {
			session.lastActivity = summary.LastActivity
		}
	}
	return session
}

// discoveryDirectories are the folders searched for new sessions: the task's worktree and the
// worktrees taskdeck made for its chats (a chat with its own branch). A folder a chat only
// started in, such as the parent of many worktrees, is never searched, since other tasks'
// sessions start there too; nor is the repo itself.
func (app *App) discoveryDirectories(task store.Task, chats []store.Chat) []string {
	repo := ""
	if task.Repo != nil {
		repo = comparablePath(*task.Repo)
	}
	seen := map[string]bool{}
	var directories []string
	add := func(directory string) {
		if directory == "" || seen[comparablePath(directory)] || comparablePath(directory) == repo {
			return
		}
		seen[comparablePath(directory)] = true
		directories = append(directories, directory)
	}
	if task.Worktree != nil {
		add(*task.Worktree)
	}
	for _, chat := range store.LiveChats(chats) {
		if chat.Branch != "" {
			add(chat.Directory)
		}
	}
	return directories
}

// placeDiscoveredSession gives a found transcript to its chat, and reports false when it is
// left for a later refresh because it is unclear whose it is.
func (app *App) placeDiscoveredSession(task store.Task, chats []store.Chat, session discoveredSession) ([]store.Chat, bool) {
	info, firstActivity := session.info, session.firstActivity
	pending, hold := app.pendingChatFor(chats, session)
	if hold {
		return chats, false
	}
	if pending >= 0 {
		chat := &chats[pending]
		chat.SessionID, chat.SessionPending = info.SessionID, false
		app.logEvent(task.ID, "chat_linked", map[string]any{"chat": chat.ID, "session_id": info.SessionID})
		return chats, true
	}
	if continued := app.chatEndedBefore(task, chats, info.ResumeDir, firstActivity); continued >= 0 {
		chat := &chats[continued]
		chat.PreviousSessions = append(chat.PreviousSessions, chat.SessionID)
		chat.SessionID = info.SessionID
		app.logEvent(task.ID, "chat_continued", map[string]any{"chat": chat.ID, "session_id": info.SessionID})
		return chats, true
	}
	sub := store.Chat{ID: store.NextChatID(chats), Name: info.Title, Agent: store.AgentClaude, SessionID: info.SessionID,
		Directory: info.ResumeDir, Created: app.Now(), Surface: store.SurfaceTmux, State: store.ChatIdle,
		LastActivity: info.ModTime.In(app.Now().Location())}
	if sub.Name == "" {
		sub.Name = "chat " + shortSessionID(info.SessionID)
	}
	if main, ok := store.MainChat(chats); ok {
		sub.ParentChat, sub.Surface = main.ID, main.Surface
	} else if len(store.LiveChats(chats)) == 0 {
		sub.Main, sub.Name = true, valueOr(info.Title, "main")
	}
	app.logEvent(task.ID, "chat_found", map[string]any{"chat": sub.ID, "session_id": info.SessionID})
	return append(chats, sub), true
}

// pendingLinkAllowance is how much earlier than its chat a transcript may seem to start (clocks
// and file times differ a little).
const pendingLinkAllowance = 2 * time.Minute

// orcaFoundLinkWindow is how recently a transcript must have been written to be taken by a chat
// found running in Orca.
const orcaFoundLinkWindow = 10 * time.Minute

// pendingChatFor picks the live chat in the transcript's folder still waiting for its Claude
// session. A chat taskdeck started takes a transcript that began after it did (the one started
// last before it). A chat found running in Orca takes only a transcript written in the last
// orcaFoundLinkWindow, and only when it is the one such chat in the folder; with several, hold
// says to wait, since it is unclear whose the transcript is. -1 when no pending chat takes it.
func (app *App) pendingChatFor(chats []store.Chat, session discoveredSession) (int, bool) {
	started, found, foundCount := -1, -1, 0
	for index, chat := range chats {
		if chat.Retired || !chat.SessionPending || comparablePath(chat.Directory) != comparablePath(session.info.ResumeDir) {
			continue
		}
		if chat.FoundInOrca {
			found, foundCount = index, foundCount+1
			continue
		}
		if session.firstActivity.Before(chat.Created.Add(-pendingLinkAllowance)) {
			continue
		}
		if started < 0 || chat.Created.After(chats[started].Created) {
			started = index
		}
	}
	switch {
	case started >= 0:
		return started, false
	case foundCount == 0 || app.Now().Sub(session.lastActivity) > orcaFoundLinkWindow:
		return -1, false
	case foundCount == 1:
		return found, false
	}
	return -1, true
}

// chatEndedBefore is the index of the live chat in directory whose session has ended (no
// process carries it and its transcript is quiet) before firstActivity, the most recently
// active such chat; -1 when there is none.
func (app *App) chatEndedBefore(task store.Task, chats []store.Chat, directory string, firstActivity time.Time) int {
	best := -1
	for index, chat := range chats {
		if chat.Retired || comparablePath(chat.Directory) != comparablePath(directory) || !firstActivity.After(chat.LastActivity) {
			continue
		}
		if app.isSessionRunning(context.Background(), chat.SessionID) {
			continue
		}
		if session := app.describeSession(task, linkFromChat(chat)); session.hasTranscript && app.isTranscriptRecent(session.transcriptPath) {
			continue
		}
		if best < 0 || chat.LastActivity.After(chats[best].LastActivity) {
			best = index
		}
	}
	return best
}

// refreshTaskChats syncs one task's chats now, for flows that just linked or started a chat.
func (app *App) refreshTaskChats(ctx context.Context, task *store.Task) {
	app.syncTaskChats(task, app.takeStateSnapshot(ctx))
}
