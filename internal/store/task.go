// Package store keeps tasks as folders on disk and ranks them for the home screen.
package store

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Task kinds.
const (
	KindCode   = "code"
	KindReview = "review"
	KindEmail  = "email"
	KindOther  = "other"
)

// Kinds lists every task kind, in the order they are offered.
var Kinds = []string{KindCode, KindReview, KindEmail, KindOther}

// DefaultPriority is used when task.json has no priority; 1 is the highest.
const DefaultPriority = 2

// IDLayout is the local-timestamp format of task ids.
const IDLayout = "20060102-150405.000"

var idCharacters = regexp.MustCompile(`^[0-9][0-9.-]*$`)

// Task is the content of task.json.
type Task struct {
	ID          string     `json:"id"`
	Title       string     `json:"title"`
	Kind        string     `json:"kind"`
	NextAction  string     `json:"next_action"`
	StatusLine  string     `json:"status_line"`
	NeedsMe     bool       `json:"needs_me"`
	Priority    int        `json:"priority"`
	Due         *time.Time `json:"due"`
	Parked      bool       `json:"parked"`
	WakeAt      *time.Time `json:"wake_at"`
	StaleAfter  string     `json:"stale_after"`
	LastTouched time.Time  `json:"last_touched"`
	Created     time.Time  `json:"created"`
	Done        bool       `json:"done"`
	Worktree    *string    `json:"worktree"`
	Repo        *string    `json:"repo"`
	WaitingOn   string     `json:"waiting_on,omitempty"`
	AgentState  string     `json:"agent_state,omitempty"`
	ChatSession string     `json:"chat_session,omitempty"`
	Ticket      string     `json:"ticket,omitempty"`
	Base        string     `json:"base,omitempty"`
	// InOrca is set once Orca lists the task's worktree, so its later removal there is noticed.
	InOrca    bool      `json:"in_orca,omitempty"`
	SplitFrom string    `json:"split_from,omitempty"`
	StatusAt  time.Time `json:"status_at,omitempty"`
	// OrcaWritten remembers, per Orca workspace folder, what taskdeck last wrote there, so it
	// writes only changes and sets the unread dot once per need.
	OrcaWritten map[string]OrcaFields `json:"orca_written,omitempty"`
}

// OrcaFields is what taskdeck last wrote to one Orca workspace.
type OrcaFields struct {
	Comment   string `json:"comment"`
	UnreadFor string `json:"unread_for,omitempty"`
}

// Agent states sync records from a task's chat.
const (
	AgentWorking = "working"
	AgentIdle    = "idle"
)

// IsKnownKind reports whether kind is one of Kinds.
func IsKnownKind(kind string) bool {
	for _, known := range Kinds {
		if kind == known {
			return true
		}
	}
	return false
}

// WorkDir is where the task's agent runs: its worktree, else its repo, else "".
func (task Task) WorkDir() string {
	if task.Worktree != nil && *task.Worktree != "" {
		return *task.Worktree
	}
	if task.Repo != nil && *task.Repo != "" {
		return *task.Repo
	}
	return ""
}

// Broken is a task folder whose task.json cannot be read; it is shown, never hidden.
type Broken struct {
	ID     string
	Reason string
}

// Store reads and writes task folders under a taskdeck root.
type Store struct {
	Root string
}

// New returns a store rooted at root (normally ~/.taskdeck).
func New(root string) *Store {
	return &Store{Root: root}
}

// TasksDir holds open tasks.
func (store *Store) TasksDir() string { return filepath.Join(store.Root, "tasks") }

// ArchiveDir holds finished tasks.
func (store *Store) ArchiveDir() string { return filepath.Join(store.Root, "archive") }

// Dir is the folder of an open task.
func (store *Store) Dir(id string) string { return filepath.Join(store.TasksDir(), id) }

// BriefPath is the task's rolling summary.
func (store *Store) BriefPath(id string) string {
	return filepath.Join(store.Dir(id), "brief.md")
}

// NewID formats a task id from a local timestamp.
func NewID(now time.Time) string {
	return now.Format(IDLayout)
}

// Load reads one open task.
func (store *Store) Load(id string) (*Task, error) {
	if !idCharacters.MatchString(id) {
		return nil, fmt.Errorf("invalid task id %q", id)
	}
	data, err := os.ReadFile(filepath.Join(store.Dir(id), "task.json"))
	if errors.Is(err, fs.ErrNotExist) {
		if _, statErr := os.Stat(store.Dir(id)); statErr != nil {
			return nil, fmt.Errorf("no task %s", id)
		}
		return nil, errors.New("task.json missing")
	}
	if err != nil {
		return nil, fmt.Errorf("task.json unreadable: %w", err)
	}
	var task Task
	if err := json.Unmarshal(data, &task); err != nil {
		return nil, fmt.Errorf("task.json unreadable: %w", err)
	}
	if task.ID == "" {
		task.ID = id
	}
	if task.ID != id {
		return nil, fmt.Errorf("task.json id %q does not match its folder", task.ID)
	}
	if task.Priority == 0 {
		task.Priority = DefaultPriority
	}
	return &task, nil
}

// List reads every open task; folders that cannot be read come back as Broken.
func (store *Store) List() ([]Task, []Broken, error) {
	entries, err := os.ReadDir(store.TasksDir())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var tasks []Task
	var broken []Broken
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		task, err := store.Load(entry.Name())
		if err != nil {
			broken = append(broken, Broken{ID: entry.Name(), Reason: err.Error()})
			continue
		}
		tasks = append(tasks, *task)
	}
	return tasks, broken, nil
}

// Save writes task.json atomically: a temporary file, then a rename.
func (store *Store) Save(task *Task) error {
	data, err := json.MarshalIndent(task, "", "  ")
	if err != nil {
		return err
	}
	return WriteFileAtomically(filepath.Join(store.Dir(task.ID), "task.json"), append(data, '\n'))
}

// Create gives the task a fresh id, makes its folder and saves it. Ids that are already
// taken move forward one millisecond, so two tasks added at once both get a folder.
func (store *Store) Create(task *Task, now time.Time) error {
	if err := os.MkdirAll(store.TasksDir(), 0o755); err != nil {
		return err
	}
	for {
		id := NewID(now)
		err := os.Mkdir(store.Dir(id), 0o755)
		if errors.Is(err, fs.ErrExist) {
			now = now.Add(time.Millisecond)
			continue
		}
		if err != nil {
			return err
		}
		task.ID = id
		break
	}
	if err := os.MkdirAll(filepath.Join(store.Dir(task.ID), "sessions"), 0o755); err != nil {
		return err
	}
	if task.Priority == 0 {
		task.Priority = DefaultPriority
	}
	task.Created = now
	task.LastTouched = now
	return store.Save(task)
}

// Resolve turns a full id or a unique prefix of one into an open task's id.
func (store *Store) Resolve(idOrPrefix string) (string, error) {
	if !idCharacters.MatchString(idOrPrefix) {
		return "", fmt.Errorf("invalid task id %q", idOrPrefix)
	}
	if info, err := os.Stat(store.Dir(idOrPrefix)); err == nil && info.IsDir() {
		return idOrPrefix, nil
	}
	entries, err := os.ReadDir(store.TasksDir())
	if err != nil {
		return "", err
	}
	var matches []string
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), idOrPrefix) {
			matches = append(matches, entry.Name())
		}
	}
	switch len(matches) {
	case 0:
		return "", fmt.Errorf("no task %s", idOrPrefix)
	case 1:
		return matches[0], nil
	default:
		sort.Strings(matches)
		return "", fmt.Errorf("%s matches %d tasks: %s", idOrPrefix, len(matches),
			strings.Join(matches, ", "))
	}
}

// Log appends one line to the task's events.log: time, event name, then JSON details.
func (store *Store) Log(id string, now time.Time, event string, details map[string]any) error {
	encodedDetails := []byte("{}")
	if len(details) > 0 {
		var err error
		if encodedDetails, err = json.Marshal(details); err != nil {
			return err
		}
	}
	file, err := os.OpenFile(filepath.Join(store.Dir(id), "events.log"),
		os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	_, writeErr := fmt.Fprintf(file, "%s %s %s\n", now.Format(time.RFC3339), event, encodedDetails)
	closeErr := file.Close()
	return errors.Join(writeErr, closeErr)
}

// Event is one parsed line of events.log.
type Event struct {
	Time    time.Time
	Name    string
	Details map[string]any
}

// Events reads the task's events.log, skipping lines it cannot parse.
func (store *Store) Events(id string) ([]Event, error) {
	file, err := os.Open(filepath.Join(store.Dir(id), "events.log"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var events []Event
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		parts := strings.SplitN(scanner.Text(), " ", 3)
		if len(parts) < 2 {
			continue
		}
		moment, err := time.Parse(time.RFC3339, parts[0])
		if err != nil {
			continue
		}
		event := Event{Time: moment, Name: parts[1]}
		if len(parts) == 3 {
			_ = json.Unmarshal([]byte(parts[2]), &event.Details)
		}
		events = append(events, event)
	}
	return events, scanner.Err()
}

// Archive moves a task's folder to archive/<id>; the caller marks it done first.
func (store *Store) Archive(id string) error {
	if !idCharacters.MatchString(id) {
		return fmt.Errorf("invalid task id %q", id)
	}
	if err := os.MkdirAll(store.ArchiveDir(), 0o755); err != nil {
		return err
	}
	target := filepath.Join(store.ArchiveDir(), id)
	if _, err := os.Stat(target); err == nil {
		return fmt.Errorf("%s is already archived", id)
	}
	return os.Rename(store.Dir(id), target)
}

// ListArchived reads finished tasks, skipping folders that cannot be read.
func (store *Store) ListArchived() []Task {
	entries, err := os.ReadDir(store.ArchiveDir())
	if err != nil {
		return nil
	}
	var tasks []Task
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(store.ArchiveDir(), entry.Name(), "task.json"))
		if err != nil {
			continue
		}
		var task Task
		if json.Unmarshal(data, &task) == nil {
			tasks = append(tasks, task)
		}
	}
	return tasks
}
