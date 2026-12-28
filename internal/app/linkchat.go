package app

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"taskdeck/internal/claude"
	"taskdeck/internal/store"
)

// linkableChatAge is how far back Link chat looks.
const linkableChatAge = 14 * 24 * time.Hour

// ChatChoice is a chat offered for linking, with how often it mentions the task's folder.
type ChatChoice struct {
	Chat     claude.ChatInfo
	Mentions int
	Linked   bool
	Current  bool
}

// ChatsToLink lists recent chats not linked to the task yet. When the task has a folder,
// chats that mention it come first, most mentions first, because a chat can work on a
// worktree from another folder (an Orca workspace, say); the rest follow newest first.
func (app *App) ChatsToLink(taskID string) ([]ChatChoice, error) {
	task, err := app.Store.Load(taskID)
	if err != nil {
		return nil, err
	}
	chats, _ := app.loadChats(task.ID)
	linked := map[string]bool{}
	for _, chat := range chats {
		linked[chat.SessionID] = true
		for _, previous := range chat.PreviousSessions {
			linked[previous] = true
		}
	}
	var choices []ChatChoice
	for _, chat := range app.refreshedChatIndex().Recent(time.Now().Add(-linkableChatAge)) {
		if linked[chat.SessionID] {
			continue
		}
		choice := ChatChoice{Chat: chat}
		if task.WorkDir() != "" {
			choice.Mentions = claude.CountMentions(chat.Path, task.WorkDir())
		}
		choices = append(choices, choice)
	}
	sort.SliceStable(choices, func(first, second int) bool {
		if choices[first].Mentions != choices[second].Mentions {
			return choices[first].Mentions > choices[second].Mentions
		}
		return choices[first].Chat.ModTime.After(choices[second].Chat.ModTime)
	})
	return choices, nil
}

// LinkChatToTask links a chosen chat and reads it straight away, so the task's status and
// agent state come from it without waiting for the next refresh.
func (app *App) LinkChatToTask(taskID, sessionID string) (*store.Task, error) {
	chat, found := app.refreshedChatIndex().Get(sessionID)
	if !found {
		return nil, errors.New("that chat is no longer on disk")
	}
	if err := app.linkChat(taskID, chat, "picked"); err != nil {
		return nil, err
	}
	task, err := app.Store.Load(taskID)
	if err != nil {
		return nil, err
	}
	app.refreshTaskChats(context.Background(), task)
	if session, ok := app.currentSession(*task); ok && session.hasTranscript &&
		(task.StatusLine == "" || task.StatusLine == adoptedWithoutSession) {
		task.StatusLine = StatusLineFrom(session.summary.LastAgentText)
		_ = app.Store.Save(task)
	}
	return task, nil
}

// ChatsForTask lists the task's linked chats first (newest first, the one it opens marked
// Current), then the other recent chats Link chat would offer.
func (app *App) ChatsForTask(taskID string) ([]ChatChoice, error) {
	task, err := app.Store.Load(taskID)
	if err != nil {
		return nil, err
	}
	current, hasCurrent := app.currentSession(*task)
	chats, _ := app.loadChats(task.ID)
	index := app.refreshedChatIndex()
	var linked []ChatChoice
	for _, taskChat := range chats {
		chat, found := index.Get(taskChat.SessionID)
		if !found {
			continue
		}
		linked = append(linked, ChatChoice{Chat: chat, Linked: true,
			Current: hasCurrent && current.link.SessionID == taskChat.SessionID})
	}
	sort.SliceStable(linked, func(first, second int) bool {
		return linked[first].Chat.ModTime.After(linked[second].Chat.ModTime)
	})
	others, err := app.ChatsToLink(taskID)
	return append(linked, others...), err
}

// OpenChat makes the chosen chat the task's chat, linking it first if needed, and opens it.
// When the task's window already runs another chat, that chat is replaced, unless its agent
// is working.
func (app *App) OpenChat(ctx context.Context, taskID, sessionID string) (ResumeResult, error) {
	task, err := app.Store.Load(taskID)
	if err != nil {
		return ResumeResult{}, err
	}
	chat, found := app.refreshedChatIndex().Get(sessionID)
	if !found {
		return ResumeResult{}, errors.New("that chat is no longer on disk")
	}
	if err := app.linkChat(task.ID, chat, "picked"); err != nil {
		return ResumeResult{}, err
	}
	previous, hadPrevious := app.currentSession(*task)
	if err := app.makeMainChat(task.ID, sessionID); err != nil {
		return ResumeResult{}, err
	}
	windowID, hasWindow, err := app.Tmux.FindWindow(ctx, task.ID)
	if err != nil {
		return ResumeResult{}, err
	}
	isSwitching := hasWindow && (!hadPrevious || previous.link.SessionID != sessionID)
	if !isSwitching || app.chatHasEnded(ctx, *task, windowID) {
		return app.Resume(ctx, task.ID)
	}
	if hadPrevious && previous.chat.State == store.ChatWorking {
		return ResumeResult{}, errors.New("the agent in this task's window is still working; let it finish " +
			"(or /exit it), then pick the chat again")
	}
	plan := app.planWindow(*task)
	if app.chatOpenElsewhere(ctx, plan) {
		return ResumeResult{}, fmt.Errorf("that chat is open outside this workspace; close it there first")
	}
	if err := app.Tmux.RespawnWindow(ctx, windowID, plan.dir, plan.command); err != nil {
		return ResumeResult{}, err
	}
	return app.Resume(ctx, task.ID)
}

// makeMainChat makes the live chat running sessionID the task's main chat.
func (app *App) makeMainChat(taskID, sessionID string) error {
	chats, err := app.loadChats(taskID)
	if err != nil {
		return err
	}
	for index := range chats {
		chats[index].Main = chats[index].SessionID == sessionID && !chats[index].Retired
	}
	return app.Store.SaveChats(taskID, chats)
}
