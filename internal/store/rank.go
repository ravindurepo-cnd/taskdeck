package store

import (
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

// RankedTask is a task placed in a group, with the reason shown in brackets.
type RankedTask struct {
	Task   Task
	Group  Group
	Reason string
}

// Section is one group of the home screen, already sorted.
type Section struct {
	Group Group
	Tasks []RankedTask
}

// Rank places every open task in a group and sorts each group. Done tasks are dropped;
// all three sections are returned, empty or not, in display order.
func Rank(tasks []Task, now time.Time, defaultStaleAfter time.Duration) []Section {
	sections := []Section{{Group: GroupNeedsYou}, {Group: GroupInProgress}, {Group: GroupParked}}
	for _, task := range tasks {
		if task.Done {
			continue
		}
		group, reason := Classify(task, now, defaultStaleAfter)
		sections[group].Tasks = append(sections[group].Tasks,
			RankedTask{Task: task, Group: group, Reason: reason})
	}
	for _, section := range sections {
		sort.SliceStable(section.Tasks, func(first, second int) bool {
			return ranksBefore(section.Tasks[first].Task, section.Tasks[second].Task)
		})
	}
	return sections
}

// Classify picks one task's group; the reason is the first condition that matched. A parked
// task stays parked whatever its age or needs-me flag, because parking is the user saying
// "not now"; only a passed wake time brings it back.
func Classify(task Task, now time.Time, defaultStaleAfter time.Duration) (Group, string) {
	age := now.Sub(task.LastTouched)
	wakePassed := task.WakeAt != nil && !task.WakeAt.After(now)
	if task.Parked {
		switch {
		case wakePassed:
			return GroupNeedsYou, "woke " + timeutil.FormatWhen(*task.WakeAt, now)
		case task.WakeAt != nil:
			return GroupParked, "wakes " + timeutil.FormatWhen(*task.WakeAt, now)
		default:
			return GroupParked, "parked"
		}
	}
	if task.NeedsMe {
		return GroupNeedsYou, "waiting on you"
	}
	if wakePassed {
		return GroupNeedsYou, "time to check back"
	}
	if age > staleLimit(task, defaultStaleAfter) {
		return GroupNeedsYou, "untouched " + timeutil.FormatAge(age)
	}
	return GroupInProgress, inProgressReason(task, now, age)
}

// inProgressReason says what an in-progress task is doing, and only claims the agent is
// working while its chat is actually mid-turn.
func inProgressReason(task Task, now time.Time, age time.Duration) string {
	switch {
	case task.WakeAt != nil:
		return "back " + timeutil.FormatCheckBack(*task.WakeAt, now)
	case task.AgentState == AgentWorking:
		return "agent working"
	case task.WaitingOn != "":
		return "waiting on " + task.WaitingOn
	}
	return "updated " + timeutil.FormatAge(age) + " ago"
}

func staleLimit(task Task, defaultStaleAfter time.Duration) time.Duration {
	if limit, err := timeutil.ParseDuration(task.StaleAfter); err == nil && limit > 0 {
		return limit
	}
	return defaultStaleAfter
}

// ranksBefore orders tasks within a group: needs-me first, then earliest due date (none
// last), then lower priority number, then least recently touched. The id breaks ties so the
// order never flickers between refreshes.
func ranksBefore(first, second Task) bool {
	if first.NeedsMe != second.NeedsMe {
		return first.NeedsMe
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
