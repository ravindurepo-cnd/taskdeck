package store

import (
	"sync"
	"testing"
	"time"
)

func TestUpdateChatsSerializesWriters(t *testing.T) {
	root := t.TempDir()
	first, second := New(root), New(root)
	task := createdTask(t, first)
	var group sync.WaitGroup
	for _, writer := range []*Store{first, second} {
		group.Add(1)
		go func(writer *Store) {
			defer group.Done()
			for range 20 {
				if err := writer.UpdateChats(task.ID, func(chats []Chat) ([]Chat, error) {
					return append(chats, Chat{ID: NextChatID(chats)}), nil
				}); err != nil {
					t.Error(err)
				}
			}
		}(writer)
	}
	group.Wait()
	chats, err := first.LoadChats(task.ID)
	seen := map[string]bool{}
	for _, chat := range chats {
		seen[chat.ID] = true
	}
	if err != nil || len(chats) != 40 || len(seen) != 40 {
		t.Errorf("chats = %d, distinct ids = %d, err = %v", len(chats), len(seen), err)
	}
}

func TestUpdateTaskReloadsBeforeChanging(t *testing.T) {
	taskStore := New(t.TempDir())
	task := createdTask(t, taskStore)
	stale := *task
	task.StatusLine = "newer words"
	_ = taskStore.Save(task)
	updated, err := taskStore.UpdateTask(stale.ID, func(current *Task) error {
		current.Parked = true
		return nil
	})
	if err != nil || !updated.Parked || updated.StatusLine != "newer words" {
		t.Errorf("updated = %+v, err = %v", updated, err)
	}
}

func TestMigrateMarksSeenTurnsAsRead(t *testing.T) {
	taskStore := New(t.TempDir())
	task := taskWithLinks(t, taskStore, Task{Title: "Seen"}, "s1")
	main, _ := MainChat(migratedChats(t, taskStore, task.ID))
	if !main.ReadingBasedOn.Equal(task.LastTouched) || !main.LastActivity.Equal(task.LastTouched) {
		t.Errorf("main = %+v, task touched %v", main, task.LastTouched)
	}
}

func TestMigrateMovesTheNeedToTheChat(t *testing.T) {
	taskStore := New(t.TempDir())
	wake := now.Add(time.Hour)
	task := taskWithLinks(t, taskStore, Task{Title: "Needs", NeedsMe: true, WakeAt: &wake}, "s1")
	main, _ := MainChat(migratedChats(t, taskStore, task.ID))
	reloaded, _ := taskStore.Load(task.ID)
	if !main.NeedsMe || main.CheckBackAt == nil || reloaded.NeedsMe || reloaded.WakeAt != nil {
		t.Errorf("main = %+v, task = %+v", main, reloaded)
	}
}

func TestMigratePicksTheChatYouWereUsing(t *testing.T) {
	taskStore := New(t.TempDir())
	task := taskWithLinks(t, taskStore, Task{Title: "Used"}, "s1", "s2", "s3")
	lastWritten := func(link SessionLink) time.Time {
		if link.SessionID == "s1" {
			return now.Add(time.Hour)
		}
		return link.Created
	}
	if _, err := taskStore.MigrateToChatsWith(task.ID, lastWritten); err != nil {
		t.Fatal(err)
	}
	chats, _ := taskStore.LoadChats(task.ID)
	if main, _ := MainChat(chats); main.SessionID != "s1" {
		t.Errorf("main = %+v", main)
	}
}
