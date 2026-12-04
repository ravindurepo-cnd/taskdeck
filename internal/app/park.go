package app

import (
	"fmt"
	"strings"
	"time"

	"taskdeck/internal/claude"
	"taskdeck/internal/store"
	"taskdeck/internal/timeutil"
)

// StatusLineLimit is the longest status line taskdeck writes.
const StatusLineLimit = 120

// ParkPromptLabel is the one-line prompt the TUI shows on park.
const ParkPromptLabel = `note (optional) | wake (optional, e.g. "12/10/26 09:00"): `

// ParkRequest is what the park prompt collected.
type ParkRequest struct {
	Note   string
	WakeAt *time.Time
}

// ParseParkLine reads "note | wake". Without a "|", text that reads as a future time is the
// wake time and anything else is the note, so typing "thu 09:00" alone parks until Thursday.
func ParseParkLine(line string, now time.Time) (ParkRequest, error) {
	note, wakeText, hasSeparator := strings.Cut(line, "|")
	note = strings.TrimSpace(note)
	wakeText = strings.TrimSpace(wakeText)
	if !hasSeparator {
		if wakeAt, err := timeutil.ParseTime(note, now); err == nil && wakeAt.After(now) {
			return ParkRequest{WakeAt: &wakeAt}, nil
		}
		return ParkRequest{Note: note}, nil
	}
	request := ParkRequest{Note: note}
	if wakeText == "" {
		return request, nil
	}
	wakeAt, err := ParseWakeTime(wakeText, now)
	if err != nil {
		return ParkRequest{}, err
	}
	request.WakeAt = &wakeAt
	return request, nil
}

// ParseWakeTime reads a wake time and rejects one that has already passed.
func ParseWakeTime(text string, now time.Time) (time.Time, error) {
	wakeAt, err := timeutil.ParseTime(text, now)
	if err != nil {
		return time.Time{}, err
	}
	if !wakeAt.After(now) {
		return time.Time{}, fmt.Errorf("wake time %s has already passed",
			wakeAt.Format("01/02/06 15:04"))
	}
	return wakeAt, nil
}

// Park sets a task aside and records why. An empty note becomes the last agent message of the
// latest linked session, or the last user message, so parking never needs typing.
func (app *App) Park(id string, request ParkRequest) (*store.Task, error) {
	task, err := app.Store.Load(id)
	if err != nil {
		return nil, err
	}
	now := app.Now()
	note := request.Note
	automatic := false
	if note == "" {
		note = app.automaticNote(*task)
		automatic = note != ""
	}
	if note != "" {
		task.StatusLine = StatusLineFrom(note)
	}
	task.Parked = true
	task.WakeAt = request.WakeAt
	task.LastTouched = now
	if err := app.Store.Save(task); err != nil {
		return nil, err
	}
	details := map[string]any{"status": task.StatusLine, "automatic_note": automatic}
	if request.WakeAt != nil {
		details["wake_at"] = request.WakeAt.Format(time.RFC3339)
	}
	app.logEvent(task.ID, "park", details)
	return task, nil
}

// DescribePark is the one-line confirmation shown after parking.
func DescribePark(task store.Task, now time.Time) string {
	text := "parked " + task.Title
	if task.WakeAt != nil {
		text += " until " + timeutil.FormatWhen(*task.WakeAt, now)
	}
	if task.StatusLine != "" {
		text += ": " + task.StatusLine
	}
	return text
}

func (app *App) automaticNote(task store.Task) string {
	summary, ok := app.latestTranscript(task)
	if !ok {
		return ""
	}
	if summary.LastAgentText != "" {
		return summary.LastAgentText
	}
	return summary.LastUserText
}

// latestTranscript reads the transcript of the task's most recently linked session.
func (app *App) latestTranscript(task store.Task) (claude.Summary, bool) {
	link, ok := app.Store.LatestSession(task.ID)
	if !ok {
		return claude.Summary{}, false
	}
	return app.readTranscript(task, link)
}

func (app *App) readTranscript(task store.Task, link store.SessionLink) (claude.Summary, bool) {
	workDir := link.Worktree
	if workDir == "" {
		workDir = task.WorkDir()
	}
	path, ok := claude.TranscriptPath(app.ClaudeProjectsRoot, workDir, link.SessionID)
	if !ok {
		return claude.Summary{}, false
	}
	summary, err := claude.Read(path)
	return summary, err == nil
}

// StatusLineFrom turns a message into a status line of at most StatusLineLimit characters.
// A closing question is what the user must answer, so it wins; otherwise the first line,
// which is usually the summary.
func StatusLineFrom(message string) string {
	var lines []string
	for _, line := range strings.Split(message, "\n") {
		if cleaned := stripMarkdown(line); cleaned != "" {
			lines = append(lines, cleaned)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	chosen := lines[0]
	if last := lines[len(lines)-1]; strings.HasSuffix(last, "?") {
		chosen = last
	}
	runes := []rune(chosen)
	if len(runes) > StatusLineLimit {
		chosen = string(runes[:StatusLineLimit-1]) + "…"
	}
	return chosen
}

func stripMarkdown(line string) string {
	line = strings.TrimSpace(line)
	line = strings.TrimLeft(line, "#>*- ")
	line = strings.NewReplacer("**", "", "`", "", "__", "").Replace(line)
	return strings.Join(strings.Fields(line), " ")
}

// logEvent appends to events.log; a failed log line never fails the flow that wrote it.
func (app *App) logEvent(id, event string, details map[string]any) {
	_ = app.Store.Log(id, app.Now(), event, details)
}
