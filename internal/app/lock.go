package app

import (
	"os"
	"path/filepath"
	"syscall"
)

// holdBackgroundWork reports whether this process does the background work (sync, readings,
// alerts, Orca write-back): the one holding an exclusive lock on background.lock in the taskdeck
// root. Any other process only reads and writes tasks, and takes over when the holder exits.
func (app *App) holdBackgroundWork() bool {
	app.backgroundLock.mutex.Lock()
	defer app.backgroundLock.mutex.Unlock()
	if app.backgroundLock.file != nil {
		return true
	}
	file, err := os.OpenFile(filepath.Join(app.Home, "background.lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return false
	}
	if syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		_ = file.Close()
		return false
	}
	app.backgroundLock.file = file
	return true
}

// ReleaseBackgroundWork lets another process take over the background work.
func (app *App) ReleaseBackgroundWork() {
	app.backgroundLock.mutex.Lock()
	defer app.backgroundLock.mutex.Unlock()
	if app.backgroundLock.file == nil {
		return
	}
	_ = syscall.Flock(int(app.backgroundLock.file.Fd()), syscall.LOCK_UN)
	_ = app.backgroundLock.file.Close()
	app.backgroundLock.file = nil
}
