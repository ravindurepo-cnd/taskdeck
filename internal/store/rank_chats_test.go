package store

import (
	"reflect"
	"testing"
	"time"
)

func freshTask(id string) Task {
	return Task{ID: id, Title: "Task " + id, Kind: KindCode, LastTouched: now.Add(-time.Hour)}
}

func liveChat(id string, edit func(*Chat)) Chat {
	chat := Chat{ID: id, Name: "chat " + id, State: ChatIdle, LastActivity: now.Add(-2 * time.Hour)}
	if edit != nil {
		edit(&chat)
	}
	return chat
}

func TestSingleChatTaskLooksAsToday(t *testing.T) {
	chats := []Chat{liveChat("c1", func(chat *Chat) { chat.NeedsMe = true })}
	group, reason, rows := ClassifyWithChats(freshTask("a"), chats, now, day)
	if group != GroupNeedsYou || reason != "your move" || len(rows) != 0 {
		t.Errorf("group = %s, reason = %q, rows = %+v", group.Title(), reason, rows)
	}
}

func TestTwoChatsNeedingYouGetRows(t *testing.T) {
	chats := []Chat{
		liveChat("c1", nil),
		liveChat("c2", func(chat *Chat) { chat.NeedsMe = true }),
		liveChat("c3", func(chat *Chat) { chat.State = ChatBlocked }),
		liveChat("c4", nil),
	}
	group, reason, rows := ClassifyWithChats(freshTask("a"), chats, now, day)
	if group != GroupNeedsYou || reason != "2 of 4 chats need you" {
		t.Errorf("group = %s, reason = %q", group.Title(), reason)
	}
	if len(rows) != 2 || rows[0].Chat.ID != "c3" || rows[0].Reason != "asks you" || rows[1].Reason != "your move" {
		t.Errorf("rows = %+v", rows)
	}
}

func TestPermissionBlockReadsNeedsPermission(t *testing.T) {
	chats := []Chat{liveChat("c1", nil), liveChat("c2", func(chat *Chat) {
		chat.State, chat.WaitingFor = ChatBlocked, "permission prompt"
	})}
	_, _, rows := ClassifyWithChats(freshTask("a"), chats, now, day)
	if len(rows) != 1 || rows[0].Reason != "needs permission" {
		t.Errorf("rows = %+v", rows)
	}
}

func TestCheckBackPassedNeedsYou(t *testing.T) {
	passed := now.Add(-time.Minute)
	chats := []Chat{liveChat("c1", func(chat *Chat) { chat.CheckBackAt = &passed })}
	if group, reason, _ := ClassifyWithChats(freshTask("a"), chats, now, day); group != GroupNeedsYou ||
		reason != "time to check back" {
		t.Errorf("group = %s, reason = %q", group.Title(), reason)
	}
}

func TestRetiredChatsNeverNeedYou(t *testing.T) {
	chats := []Chat{liveChat("c1", func(chat *Chat) { chat.NeedsMe, chat.Retired = true, true }), liveChat("c2", nil)}
	if group, _, _ := ClassifyWithChats(freshTask("a"), chats, now, day); group != GroupInProgress {
		t.Errorf("group = %s", group.Title())
	}
}

func TestParkedTaskStaysParkedWithANeedingChat(t *testing.T) {
	task := freshTask("a")
	task.Parked = true
	chats := []Chat{liveChat("c1", func(chat *Chat) { chat.NeedsMe = true })}
	group, reason, rows := ClassifyWithChats(task, chats, now, day)
	if group != GroupParked || reason != "parked · 1 chat needs you" || len(rows) != 0 {
		t.Errorf("group = %s, reason = %q, rows = %+v", group.Title(), reason, rows)
	}
}

func TestChatActivityKeepsTaskFresh(t *testing.T) {
	task := freshTask("a")
	task.LastTouched = now.Add(-3 * day)
	chats := []Chat{liveChat("c1", func(chat *Chat) { chat.LastActivity = now.Add(-time.Hour) })}
	if group, reason, _ := ClassifyWithChats(task, chats, now, day); group != GroupInProgress {
		t.Errorf("group = %s, reason = %q", group.Title(), reason)
	}
}

func TestInProgressCountsWorkingChats(t *testing.T) {
	chats := []Chat{liveChat("c1", func(chat *Chat) { chat.State = ChatWorking }), liveChat("c2", nil), liveChat("c3", nil)}
	if _, reason, _ := ClassifyWithChats(freshTask("a"), chats, now, day); reason != "3 chats · 1 working" {
		t.Errorf("reason = %q", reason)
	}
	single := []Chat{liveChat("c1", func(chat *Chat) { chat.State = ChatWorking })}
	if _, reason, _ := ClassifyWithChats(freshTask("b"), single, now, day); reason != "agent working" {
		t.Errorf("single chat reason = %q", reason)
	}
}

func TestInProgressShowsAChatsCheckBackAndWait(t *testing.T) {
	later := now.Add(20 * time.Minute)
	chats := []Chat{liveChat("c1", func(chat *Chat) { chat.CheckBackAt, chat.WaitingOn = &later, "CircleCI" })}
	if _, reason, _ := ClassifyWithChats(freshTask("a"), chats, now, day); reason != "back 00:49" {
		t.Errorf("reason = %q", reason)
	}
	waiting := []Chat{liveChat("c1", func(chat *Chat) { chat.WaitingOn = "CircleCI" })}
	if _, reason, _ := ClassifyWithChats(freshTask("b"), waiting, now, day); reason != "waiting on CircleCI" {
		t.Errorf("reason = %q", reason)
	}
}

func TestShownStatusPrefersTheNeedingChat(t *testing.T) {
	chats := []Chat{
		liveChat("c1", func(chat *Chat) { chat.Main, chat.StatusLine = true, "A" }),
		liveChat("c2", func(chat *Chat) { chat.NeedsMe, chat.StatusLine, chat.NextAction = true, "B", "Reply" }),
	}
	if status, next := ShownStatus(freshTask("a"), chats, now); status != "B" || next != "Reply" {
		t.Errorf("status = %q, next = %q", status, next)
	}
}

func TestShownStatusPrefersANewerTaskUpdate(t *testing.T) {
	task := freshTask("a")
	task.StatusLine, task.StatusAt = "my words", now
	chats := []Chat{liveChat("c1", func(chat *Chat) {
		chat.Main, chat.StatusLine, chat.ReadingBasedOn = true, "chat words", now.Add(-time.Hour)
	})}
	if status, _ := ShownStatus(task, chats, now); status != "my words" {
		t.Errorf("status = %q", status)
	}
	task.StatusAt = now.Add(-2 * time.Hour)
	if status, _ := ShownStatus(task, chats, now); status != "chat words" {
		t.Errorf("older task update: status = %q", status)
	}
}

func TestNeedingChatRanksTaskFirst(t *testing.T) {
	stale, needing := freshTask("a"), freshTask("b")
	stale.LastTouched = now.Add(-3 * day)
	chats := map[string][]Chat{"b": {liveChat("c1", func(chat *Chat) { chat.State = ChatBlocked })}}
	section := RankWithChats([]Task{stale, needing}, chats, now, day)[GroupNeedsYou]
	if len(section.Tasks) != 2 || section.Tasks[0].Task.ID != "b" || len(section.Tasks[0].Chats) != 1 {
		t.Errorf("tasks = %+v", section.Tasks)
	}
}

func TestRankWithoutChatsIsUnchanged(t *testing.T) {
	stale := freshTask("s")
	stale.LastTouched = now.Add(-3 * day)
	parked := freshTask("p")
	parked.Parked = true
	tasks := []Task{freshTask("a"), stale, parked, {ID: "n", Title: "Mine", NeedsMe: true, LastTouched: now}}
	if withChats, plain := RankWithChats(tasks, nil, now, day), Rank(tasks, now, day); !reflect.DeepEqual(withChats, plain) {
		t.Errorf("RankWithChats(nil) = %+v\nRank = %+v", withChats, plain)
	}
}
