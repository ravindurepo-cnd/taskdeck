package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Chat states, as the agent tool reports them (taskdeck never decides them itself).
const (
	ChatWorking = "working"
	ChatBlocked = "blocked"
	ChatDone    = "done"
	ChatIdle    = "idle"
	ChatExited  = "exited"
)

// Surfaces a chat can run on.
const (
	SurfaceOrca = "orca"
	SurfaceTmux = "tmux"
)

// AgentClaude is the only agent kind with an adapter today.
const AgentClaude = "claude"

// Chat is one agent conversation working on a task: a line of work that can span several
// sessions (after /clear), with what the agent tool reports about it and the chat's own reading
// of its last finished turn.
type Chat struct {
	ID               string     `json:"id"`
	Name             string     `json:"name"`
	Main             bool       `json:"main"`
	Agent            string     `json:"agent"`
	SessionID        string     `json:"session_id"`
	PreviousSessions []string   `json:"previous_sessions,omitempty"`
	Directory        string     `json:"directory"`
	Branch           string     `json:"branch,omitempty"`
	ParentChat       string     `json:"parent_chat,omitempty"`
	Created          time.Time  `json:"created"`
	Retired          bool       `json:"retired,omitempty"`
	RetiredAt        *time.Time `json:"retired_at,omitempty"`
	Surface          string     `json:"surface"`
	OrcaWorkspace    string     `json:"orca_workspace,omitempty"`
	OrcaHome         string     `json:"orca_home,omitempty"`
	Snapshots        []Snapshot `json:"snapshots,omitempty"`
	OrcaTerminal     string     `json:"orca_terminal,omitempty"`
	// OrcaPane, OrcaSession and OrcaKind say where the chat lives in Orca by Orca's own lasting
	// ids: a terminal's pane key, or a chat-view session; OrcaKind is "terminal" or "chat".
	OrcaPane    string `json:"orca_pane,omitempty"`
	OrcaSession string `json:"orca_session,omitempty"`
	OrcaKind    string `json:"orca_kind,omitempty"`
	// SessionPending marks a chat Orca started, whose Claude session is linked once its
	// transcript appears in the chat's folder.
	SessionPending bool `json:"session_pending,omitempty"`
	// FoundInOrca marks a chat taskdeck found running in Orca rather than started itself.
	FoundInOrca bool `json:"found_in_orca,omitempty"`
	// OrcaMissingSince is when Orca stopped showing the chat; it is retired once that lasts.
	OrcaMissingSince *time.Time `json:"orca_missing_since,omitempty"`
	// WalkPane is the pane key of the chat's walkthrough tab in Orca.
	WalkPane       string     `json:"walk_pane,omitempty"`
	BriefPath      string     `json:"brief_path,omitempty"`
	State          string     `json:"state,omitempty"`
	WaitingFor     string     `json:"waiting_for,omitempty"`
	LastActivity   time.Time  `json:"last_activity"`
	StatusLine     string     `json:"status_line,omitempty"`
	NextAction     string     `json:"next_action,omitempty"`
	WhoseMove      string     `json:"whose_move,omitempty"`
	WaitingOn      string     `json:"waiting_on,omitempty"`
	CheckBackAt    *time.Time `json:"check_back_at,omitempty"`
	NeedsMe        bool       `json:"needs_me,omitempty"`
	ReadingBasedOn time.Time  `json:"reading_based_on,omitempty"`
}

func (store *Store) chatsPath(taskID string) string {
	return filepath.Join(store.Dir(taskID), "chats.json")
}

// BriefsDir holds the briefs new chats of the task started from.
func (store *Store) BriefsDir(taskID string) string {
	return filepath.Join(store.Dir(taskID), "briefs")
}

// ChatsExist reports whether the task has a chats.json.
func (store *Store) ChatsExist(taskID string) bool {
	_, err := os.Stat(store.chatsPath(taskID))
	return err == nil
}

// LoadChats reads the task's chats.json; a task without one has no chats.
func (store *Store) LoadChats(taskID string) ([]Chat, error) {
	data, err := os.ReadFile(store.chatsPath(taskID))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("chats.json unreadable: %w", err)
	}
	var chats []Chat
	if err := json.Unmarshal(data, &chats); err != nil {
		return nil, fmt.Errorf("chats.json unreadable: %w", err)
	}
	return chats, nil
}

// SaveChats writes chats.json atomically: a temporary file, then a rename.
func (store *Store) SaveChats(taskID string, chats []Chat) error {
	data, err := json.MarshalIndent(chats, "", "  ")
	if err != nil {
		return err
	}
	return WriteFileAtomically(store.chatsPath(taskID), append(data, '\n'))
}

// NextChatID is "c" followed by one more than the highest chat number in use.
func NextChatID(chats []Chat) string {
	highest := 0
	for _, chat := range chats {
		if number, err := strconv.Atoi(strings.TrimPrefix(chat.ID, "c")); err == nil && number > highest {
			highest = number
		}
	}
	return "c" + strconv.Itoa(highest+1)
}

// LiveChats are the chats that are not retired, in their original order.
func LiveChats(chats []Chat) []Chat {
	var live []Chat
	for _, chat := range chats {
		if !chat.Retired {
			live = append(live, chat)
		}
	}
	return live
}

// MainChat is the task's live main chat, when it has one.
func MainChat(chats []Chat) (Chat, bool) {
	for _, chat := range chats {
		if chat.Main && !chat.Retired {
			return chat, true
		}
	}
	return Chat{}, false
}

// Snapshot is a commit of a chat's folder taken when its agent finished a turn, kept under Ref so
// git does not collect it.
type Snapshot struct {
	At     time.Time `json:"at"`
	Commit string    `json:"commit"`
	Ref    string    `json:"ref"`
}
