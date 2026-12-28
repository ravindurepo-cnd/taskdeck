package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// ErrNoChange, returned by an UpdateChats change, leaves chats.json as it was.
var ErrNoChange = errors.New("no change")

// withTaskLock runs change while holding the task's lock file, so read-modify-write of its
// task.json or chats.json by several processes (the home screen, rpc, agents' commands) never
// loses an update. Locks are never nested: change must not take the lock again.
func (store *Store) withTaskLock(taskID string, change func() error) error {
	if !idCharacters.MatchString(taskID) {
		return fmt.Errorf("invalid task id %q", taskID)
	}
	file, err := os.OpenFile(filepath.Join(store.Dir(taskID), ".lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return fmt.Errorf("no open task %s", taskID)
	}
	defer file.Close()
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
	return change()
}

// UpdateChats reads the task's chats, lets change edit them, and saves the result, all under
// the task's lock. An unreadable chats.json is returned as an error and left untouched.
func (store *Store) UpdateChats(taskID string, change func([]Chat) ([]Chat, error)) error {
	return store.withTaskLock(taskID, func() error {
		chats, err := store.LoadChats(taskID)
		if err != nil {
			return err
		}
		updated, err := change(chats)
		if errors.Is(err, ErrNoChange) {
			return nil
		}
		if err != nil {
			return err
		}
		return store.SaveChats(taskID, updated)
	})
}

// UpdateTask reads the task as it is now, lets change edit it, and saves it, under the task's
// lock, so a change never overwrites what another process saved meanwhile.
func (store *Store) UpdateTask(taskID string, change func(*Task) error) (*Task, error) {
	var updated *Task
	err := store.withTaskLock(taskID, func() error {
		task, err := store.Load(taskID)
		if err != nil {
			return err
		}
		if err := change(task); err != nil {
			return err
		}
		updated = task
		return store.Save(task)
	})
	return updated, err
}

// WriteFileAtomically writes data to a temporary file of its own next to path, then renames it
// over path, so two writers never share a temporary file.
func WriteFileAtomically(path string, data []byte) error {
	temporary, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	_, writeErr := temporary.Write(data)
	closeErr := temporary.Close()
	if writeErr != nil || closeErr != nil {
		_ = os.Remove(temporary.Name())
		if writeErr != nil {
			return writeErr
		}
		return closeErr
	}
	if err := os.Chmod(temporary.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(temporary.Name(), path)
}
