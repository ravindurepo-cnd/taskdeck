package store

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"taskdeck/internal/timeutil"
)

// Group is a home-screen section; groups are shown in declaration order.
type Group int

// Home-screen groups.
const (
	GroupNeedsYou Group = iota
	GroupInProgress
	GroupParked
)

// Title is the section heading.
func (group Group) Title() string {
	switch group {
	case GroupNeedsYou:
		return "NEEDS YOU NOW"
	case GroupInProgress:
		return "IN PROGRESS"
	default:
		return "PARKED"
	}
}

// RankedTask is a task placed in a group, with the reason shown beside it, its live chats, and
// a row for each chat that needs the person when the task has more than one chat.
type RankedTask struct {
	Task     Task
	Group    Group
	Reason   string
	Chats    []Chat
	ChatRows []RankedChat
}

// RankedChat is a chat that needs the person, shown under its task with the reason.
type RankedChat struct {
	Chat   Chat
	Reason string
}

// Section is one group of the home screen, already sorted.
type Section struct {
	Group Group
	Tasks []RankedTask
}

// Rank places every open task in a group and sorts each group, as RankWithChats does for
// tasks without chats.
func Rank(tasks []Task, now time.Time, defaultStaleAfter time.Duration) []Section {
	return RankWithChats(tasks, nil, now, defaultStaleAfter)
}

// RankWithChats places every open task in a group by its own state and its chats' states, and
// sorts each group. Done tasks are dropped; all three sections are returned, empty or not, in
// display order. A task missing from chats (or whose chats could not be read) has none.
func RankWithChats(tasks []Task, chats map[string][]Chat, now time.Time, defaultStaleAfter time.Duration) []Section {
	sections := []Section{{Group: GroupNeedsYou}, {Group: GroupInProgress}, {Group: GroupParked}}
	for _, task := range tasks {
		if task.Done {
			continue
		}
		live := LiveChats(chats[task.ID])
		group, reason, rows := ClassifyWithChats(task, live, now, defaultStaleAfter)
		sections[group].Tasks = append(sections[group].Tasks,
			RankedTask{Task: task, Group: group, Reason: reason, Chats: live, ChatRows: rows})
	}
	for _, section := range sections {
		sort.SliceStable(section.Tasks, func(first, second int) bool {
			return ranksBefore(section.Tasks[first], section.Tasks[second], now)
		})
	}
	return sections
}

// Classify picks one task's group, as ClassifyWithChats does for a task without chats.
func Classify(task Task, now time.Time, defaultStaleAfter time.Duration) (Group, string) {
	group, reason, _ := ClassifyWithChats(task, nil, now, defaultStaleAfter)
	return group, reason
}

// ClassifyWithChats picks one task's group; the reason is the first condition that matched. A
// parked task stays parked whatever its chats or age say, because parking is the person saying
// "not now"; only a passed wake time brings it back (a chat that newly needs the person unparks
// the task when that need is recorded). Otherwise any live chat that needs the person puts the
// task in NEEDS YOU NOW, with a row per needing chat when the task has two or more live chats.
// Chat activity counts as touching the task.
func ClassifyWithChats(task Task, chats []Chat, now time.Time, defaultStaleAfter time.Duration) (Group, string, []RankedChat) {
	live := LiveChats(chats)
	needing := needingChatRows(live, now)
	age := now.Sub(latestTouch(task, live))
	wakePassed := task.WakeAt != nil && !task.WakeAt.After(now)
	if task.Parked {
		group, reason := parkedGroup(task, now, wakePassed)
		if len(needing) > 0 {
			reason += " · " + countText(len(needing), "chat needs you", "chats need you")
		}
		if group == GroupNeedsYou && len(live) >= 2 {
			return group, reason, needing
		}
		return group, reason, nil
	}
	if len(needing) > 0 {
		if len(live) >= 2 {
			verb := "need you"
			if len(needing) == 1 {
				verb = "needs you"
			}
			return GroupNeedsYou, fmt.Sprintf("%d of %d chats %s", len(needing), len(live), verb), needing
		}
		return GroupNeedsYou, needing[0].Reason, nil
	}
	if task.NeedsMe {
		return GroupNeedsYou, "waiting on you", nil
	}
	if wakePassed {
		return GroupNeedsYou, "time to check back", nil
	}
	if age > staleLimit(task, defaultStaleAfter) {
		return GroupNeedsYou, "untouched " + timeutil.FormatAge(age), nil
	}
	return GroupInProgress, inProgressReason(task, live, now, age), nil
}

func parkedGroup(task Task, now time.Time, wakePassed bool) (Group, string) {
	switch {
	case wakePassed:
		return GroupNeedsYou, "woke " + timeutil.FormatWhen(*task.WakeAt, now)
	case task.WakeAt != nil:
		return GroupParked, "wakes " + timeutil.FormatWhen(*task.WakeAt, now)
	default:
		return GroupParked, "parked"
	}
}

// ChatNeedsPerson reports whether a live chat waits on the person: it is blocked, its reading
// says it is their move, or its own check-back time has passed.
func ChatNeedsPerson(chat Chat, now time.Time) bool {
	if chat.Retired {
		return false
	}
	return chat.State == ChatBlocked || chat.NeedsMe || (chat.CheckBackAt != nil && !chat.CheckBackAt.After(now))
}

// needingChatRows lists the chats that need the person, most urgent first: blocked, then their
// move, then a passed check-back time, newest activity first within each.
func needingChatRows(chats []Chat, now time.Time) []RankedChat {
	var rows []RankedChat
	for _, chat := range chats {
		if ChatNeedsPerson(chat, now) {
			rows = append(rows, RankedChat{Chat: chat, Reason: chatReason(chat)})
		}
	}
	sort.SliceStable(rows, func(first, second int) bool {
		firstUrgency, secondUrgency := chatUrgency(rows[first].Chat), chatUrgency(rows[second].Chat)
		if firstUrgency != secondUrgency {
			return firstUrgency < secondUrgency
		}
		return rows[first].Chat.LastActivity.After(rows[second].Chat.LastActivity)
	})
	return rows
}

func chatUrgency(chat Chat) int {
	switch {
	case chat.State == ChatBlocked:
		return 0
	case chat.NeedsMe:
		return 1
	default:
		return 2
	}
}

func chatReason(chat Chat) string {
	switch {
	case chat.State == ChatBlocked && strings.Contains(chat.WaitingFor, "permission"):
		return "needs permission"
	case chat.State == ChatBlocked:
		return "asks you"
	case chat.NeedsMe:
		return "your move"
	default:
		return "time to check back"
	}
}

// ShownStatus is the status line and next action a task row and card show: the chat that most
// needs the person; else the task's own update when it is newer than every chat reading; else
// the main chat's; else the task's own.
func ShownStatus(task Task, chats []Chat, now time.Time) (status, next string) {
	live := LiveChats(chats)
	if rows := needingChatRows(live, now); len(rows) > 0 {
		return statusOf(task, rows[0].Chat)
	}
	newestReading := time.Time{}
	for _, chat := range live {
		if chat.ReadingBasedOn.After(newestReading) {
			newestReading = chat.ReadingBasedOn
		}
	}
	if len(live) == 0 || task.StatusAt.After(newestReading) {
		return task.StatusLine, task.NextAction
	}
	if main, ok := MainChat(live); ok {
		return statusOf(task, main)
	}
	return task.StatusLine, task.NextAction
}

func statusOf(task Task, chat Chat) (string, string) {
	if chat.StatusLine == "" && chat.NextAction == "" {
		return task.StatusLine, task.NextAction
	}
	return chat.StatusLine, chat.NextAction
}

func latestTouch(task Task, chats []Chat) time.Time {
	latest := task.LastTouched
	for _, chat := range chats {
		if chat.LastActivity.After(latest) {
			latest = chat.LastActivity
		}
	}
	return latest
}

func countText(count int, singular, plural string) string {
	if count == 1 {
		return "1 " + singular
	}
	return fmt.Sprintf("%d %s", count, plural)
}

// inProgressReason says what an in-progress task is doing, and only claims an agent is working
// while a chat is actually mid-turn. The check-back time is the task's own or its chats'
// soonest; without chats it reads the task's own agent state.
func inProgressReason(task Task, chats []Chat, now time.Time, age time.Duration) string {
	working := 0
	for _, chat := range chats {
		if chat.State == ChatWorking {
			working++
		}
	}
	checkBack, waitingOn := task.WakeAt, task.WaitingOn
	for _, chat := range chats {
		if chat.CheckBackAt != nil && (checkBack == nil || chat.CheckBackAt.Before(*checkBack)) {
			checkBack = chat.CheckBackAt
		}
		if waitingOn == "" {
			waitingOn = chat.WaitingOn
		}
	}
	switch {
	case checkBack != nil:
		return "back " + timeutil.FormatCheckBack(*checkBack, now)
	case len(chats) >= 2 && working > 0:
		return fmt.Sprintf("%d chats · %d working", len(chats), working)
	case len(chats) == 1 && working == 1:
		return "agent working"
	case len(chats) == 0 && task.AgentState == AgentWorking:
		return "agent working"
	case waitingOn != "":
		return "waiting on " + waitingOn
	}
	return "updated " + timeutil.FormatAge(age) + " ago"
}

func staleLimit(task Task, defaultStaleAfter time.Duration) time.Duration {
	if limit, err := timeutil.ParseDuration(task.StaleAfter); err == nil && limit > 0 {
		return limit
	}
	return defaultStaleAfter
}

// ranksBefore orders tasks within a group: needs-me first (the task's own flag or a chat that
// needs the person), then earliest due date (none last), then lower priority number, then least
// recently touched. The id breaks ties so the order never flickers between refreshes.
func ranksBefore(firstRanked, secondRanked RankedTask, now time.Time) bool {
	first, second := firstRanked.Task, secondRanked.Task
	firstNeeds, secondNeeds := needsPerson(firstRanked, now), needsPerson(secondRanked, now)
	if firstNeeds != secondNeeds {
		return firstNeeds
	}
	if (first.Due == nil) != (second.Due == nil) {
		return first.Due != nil
	}
	if first.Due != nil && !first.Due.Equal(*second.Due) {
		return first.Due.Before(*second.Due)
	}
	if priorityOf(first) != priorityOf(second) {
		return priorityOf(first) < priorityOf(second)
	}
	if !first.LastTouched.Equal(second.LastTouched) {
		return first.LastTouched.Before(second.LastTouched)
	}
	return first.ID < second.ID
}

func needsPerson(ranked RankedTask, now time.Time) bool {
	if ranked.Task.NeedsMe {
		return true
	}
	for _, chat := range ranked.Chats {
		if ChatNeedsPerson(chat, now) {
			return true
		}
	}
	return false
}

func priorityOf(task Task) int {
	if task.Priority == 0 {
		return DefaultPriority
	}
	return task.Priority
}

// Filter keeps tasks whose title or next action contains query, ignoring case.
func Filter(sections []Section, query string) []Section {
	if query == "" {
		return sections
	}
	filtered := make([]Section, len(sections))
	for index, section := range sections {
		filtered[index].Group = section.Group
		for _, ranked := range section.Tasks {
			if containsFold(ranked.Task.Title, query) || containsFold(ranked.Task.NextAction, query) {
				filtered[index].Tasks = append(filtered[index].Tasks, ranked)
			}
		}
	}
	return filtered
}

func containsFold(text, query string) bool {
	return strings.Contains(strings.ToLower(text), strings.ToLower(query))
}
