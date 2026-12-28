package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"taskdeck/internal/store"
)

// AddRequest is what the add flow collected.
type AddRequest struct {
	Title              string
	Kind               string
	NextAction         string
	Ticket             string
	Due                *time.Time
	Priority           int
	Repo               string
	StartInvestigation bool
	TicketKey          string
	Base               string
	Brief              string
	Caller             *Caller
}

// AddResult reports what Add created; Message says where the agent's window is.
type AddResult struct {
	Task    *store.Task
	Message string
}

// Add creates a task. The pasted ticket is kept in ticket.md, and a first brief is written
// so even a task that is never worked on can be resumed with context. Code tasks also get a
// worktree and a running agent.
func (app *App) Add(ctx context.Context, request AddRequest) (AddResult, error) {
	request.Title = strings.TrimSpace(request.Title)
	if request.Title == "" {
		return AddResult{}, errors.New("a task needs a title")
	}
	if request.Kind == "" {
		request.Kind = store.KindOther
	}
	if !store.IsKnownKind(request.Kind) {
		return AddResult{}, fmt.Errorf("unknown kind %q (use %s)", request.Kind,
			strings.Join(store.Kinds, ", "))
	}
	if request.Kind == store.KindCode {
		return app.addCodeTask(ctx, request)
	}
	task := app.newTask(request)
	if err := app.Store.Create(task, app.Now()); err != nil {
		return AddResult{}, err
	}
	if err := app.writeTaskNotes(task, request.Ticket); err != nil {
		return AddResult{Task: task}, err
	}
	app.logEvent(task.ID, "add", map[string]any{"kind": task.Kind, "title": task.Title})
	return AddResult{Task: task, Message: "added " + task.Title}, nil
}

func (app *App) newTask(request AddRequest) *store.Task {
	return &store.Task{
		Title:      request.Title,
		Kind:       request.Kind,
		NextAction: strings.TrimSpace(request.NextAction),
		Priority:   request.Priority,
		Due:        request.Due,
		StaleAfter: app.Config.StaleAfterDefault,
	}
}

// writeTaskNotes stores the ticket text in ticket.md and writes the first brief.
func (app *App) writeTaskNotes(task *store.Task, ticket string) error {
	ticket = strings.TrimSpace(ticket)
	lines := []string{"Goal: " + task.Title}
	if task.NextAction != "" {
		lines = append(lines, "Next action: "+task.NextAction)
	}
	if ticket != "" {
		ticketPath := filepath.Join(app.Store.Dir(task.ID), "ticket.md")
		if err := os.WriteFile(ticketPath, []byte(ticket+"\n"), 0o644); err != nil {
			return err
		}
		lines = append(lines, "Ticket: "+firstLine(ticket)+" (full text in "+ticketPath+")")
	}
	return writeFileAtomically(app.Store.BriefPath(task.ID), strings.Join(lines, "\n")+"\n")
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	runes := []rune(line)
	if len(runes) > 100 {
		return string(runes[:99]) + "…"
	}
	return line
}

func writeFileAtomically(path, content string) error {
	if err := os.WriteFile(path+".tmp", []byte(content), 0o644); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}
