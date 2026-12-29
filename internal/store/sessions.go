package store

import (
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

var sessionFileNamePattern = regexp.MustCompile(`^[A-Za-z0-9-]+$`)

// SessionLink is sessions/<session-id>.json: a Claude Code session linked to the task and the
// directory it runs in. Links are archived with the task, never deleted.
type SessionLink struct {
	SessionID string    `json:"session_id"`
	Created   time.Time `json:"created"`
	Worktree  string    `json:"worktree"`
}

// LinkSession records a session; linking the same session again keeps the first record.
func (store *Store) LinkSession(id string, link SessionLink) error {
	if !sessionFileNamePattern.MatchString(link.SessionID) {
		return fmt.Errorf("invalid session id %q", link.SessionID)
	}
	// Mkdir, not MkdirAll: when done has just moved the task to archive/, recreating
	// tasks/<id>/ would leave a folder without task.json, listed as a broken task.
	folder := filepath.Join(store.Dir(id), "sessions")
	if err := os.Mkdir(folder, 0o755); errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("no open task %s", id)
	} else if err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	path := filepath.Join(folder, link.SessionID+".json")
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	data, err := json.MarshalIndent(link, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(path+".tmp", append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

// Sessions lists the task's linked sessions, oldest first; unreadable link files are skipped.
func (store *Store) Sessions(id string) ([]SessionLink, error) {
	entries, err := os.ReadDir(filepath.Join(store.Dir(id), "sessions"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var links []SessionLink
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(store.Dir(id), "sessions", entry.Name()))
		if err != nil {
			continue
		}
		var link SessionLink
		if json.Unmarshal(data, &link) != nil || link.SessionID == "" {
			continue
		}
		links = append(links, link)
	}
	sort.SliceStable(links, func(first, second int) bool {
		return links[first].Created.Before(links[second].Created)
	})
	return links, nil
}

// LatestSession is the most recently linked session, if any.
func (store *Store) LatestSession(id string) (SessionLink, bool) {
	links, err := store.Sessions(id)
	if err != nil || len(links) == 0 {
		return SessionLink{}, false
	}
	return links[len(links)-1], true
}
