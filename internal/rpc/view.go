package rpc

import (
	"time"

	"taskdeck/internal/app"
	"taskdeck/internal/store"
)

// BoardView is the home list as faces draw it: sections of rows, numbered 1-9 from the top the
// way the terminal home numbers them, with a row for each chat that needs the person.
type BoardView struct {
	NeedsYou int           `json:"needsYou"`
	Problems []string      `json:"problems"`
	Sections []SectionView `json:"sections"`
}

// SectionView is one non-empty group of the home list.
type SectionView struct {
	Title string    `json:"title"`
	Count int       `json:"count"`
	Rows  []RowView `json:"rows"`
}

// RowView is a task row, or a chat row under its task; Number is 0 past the ninth row.
type RowView struct {
	Kind     string `json:"kind"`
	Number   int    `json:"number"`
	TaskID   string `json:"taskId"`
	ChatID   string `json:"chatId,omitempty"`
	TaskKind string `json:"taskKind"`
	Title    string `json:"title"`
	Hint     string `json:"hint"`
	Reason   string `json:"reason"`
	Group    string `json:"group"`
}

// CardView is the selected task's card.
type CardView struct {
	TaskID   string     `json:"taskId"`
	Title    string     `json:"title"`
	Kind     string     `json:"kind"`
	Ticket   string     `json:"ticket"`
	Why      string     `json:"why"`
	Summary  string     `json:"summary"`
	Status   string     `json:"status"`
	Next     string     `json:"next"`
	Due      string     `json:"due"`
	Priority int        `json:"priority"`
	Recent   []string   `json:"recent"`
	Chats    []ChatView `json:"chats"`
}

// ChatView is one chat on a card; Surface says where it runs, "orca" or "tmux".
type ChatView struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	State     string `json:"state"`
	Status    string `json:"status"`
	Directory string `json:"directory"`
	Main      bool   `json:"main"`
	Retired   bool   `json:"retired"`
	NeedsYou  bool   `json:"needsYou"`
	Surface   string `json:"surface"`
}

// BoardViewOf turns a ranked board into the view faces draw.
func BoardViewOf(board app.Board, now time.Time) BoardView {
	view := BoardView{Problems: board.Problems, Sections: []SectionView{}}
	number := 0
	nextNumber := func() int {
		number++
		if number > 9 {
			return 0
		}
		return number
	}
	for _, section := range board.Sections {
		if len(section.Tasks) == 0 {
			continue
		}
		if section.Group == store.GroupNeedsYou {
			view.NeedsYou = len(section.Tasks)
		}
		sectionView := SectionView{Title: section.Group.Title(), Count: len(section.Tasks)}
		for _, ranked := range section.Tasks {
			status, next := store.ShownStatus(ranked.Task, ranked.Chats, now)
			sectionView.Rows = append(sectionView.Rows, RowView{Kind: "task", Number: nextNumber(), TaskID: ranked.Task.ID,
				TaskKind: ranked.Task.Kind, Title: ranked.Task.Title, Hint: firstNonEmpty(next, status), Reason: ranked.Reason,
				Group: section.Group.Title()})
			for _, row := range ranked.ChatRows {
				sectionView.Rows = append(sectionView.Rows, RowView{Kind: "chat", Number: nextNumber(), TaskID: ranked.Task.ID,
					ChatID: row.Chat.ID, TaskKind: ranked.Task.Kind, Title: row.Chat.Name,
					Hint: firstNonEmpty(row.Chat.NextAction, row.Chat.StatusLine), Reason: row.Reason, Group: section.Group.Title()})
			}
		}
		view.Sections = append(view.Sections, sectionView)
	}
	return view
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// chatViewOf is one chat as a card shows it.
func chatViewOf(chat store.Chat, now time.Time) ChatView {
	surface := chat.Surface
	if surface != store.SurfaceOrca {
		surface = store.SurfaceTmux
	}
	return ChatView{ID: chat.ID, Name: chat.Name, State: chat.State, Status: firstNonEmpty(chat.StatusLine, chat.NextAction),
		Directory: chat.Directory, Main: chat.Main, Retired: chat.Retired, NeedsYou: store.ChatNeedsPerson(chat, now),
		Surface: surface}
}
