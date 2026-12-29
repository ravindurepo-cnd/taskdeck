package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"taskdeck/internal/config"
	"taskdeck/internal/orca"
	"taskdeck/internal/runner/runnertest"
	"taskdeck/internal/store"
	"taskdeck/internal/tmux"
)

var testNow = time.Date(2026, 12, 5, 0, 29, 0, 0, time.FixedZone("IST", 5*3600+1800))

// newTestApp builds an App over temporary folders with a fixed clock.
func newTestApp(t *testing.T) *App {
	t.Helper()
	home := t.TempDir()
	if err := config.Init(home); err != nil {
		t.Fatal(err)
	}
	fake := &runnertest.Fake{}
	application := &App{
		Home:               home,
		Config:             config.Defaults(),
		Store:              store.New(home),
		ClaudeProjectsRoot: t.TempDir(),
		Runner:             fake,
		Tmux: tmux.Client{Runner: fake, Socket: "taskdeck", Session: "taskdeck",
			Inside: func() bool { return false }},
		Orca:             orca.Client{Runner: fake, Path: "orca"},
		PrepareWorkspace: func(context.Context) error { return nil },
		LookPath:         func(file string) (string, error) { return "/usr/local/bin/" + file, nil },
		SpawnBrief:       func(string) error { return nil },
		Now:              func() time.Time { return testNow },
	}
	t.Cleanup(application.WaitForSnapshots)
	return application
}

// fakeRunnerOf returns the fake behind newTestApp's runner.
func fakeRunnerOf(application *App) *runnertest.Fake {
	return application.Runner.(*runnertest.Fake)
}

func createTask(t *testing.T, application *App, task store.Task) *store.Task {
	t.Helper()
	if task.Kind == "" {
		task.Kind = store.KindOther
	}
	if err := application.Store.Create(&task, testNow.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	return &task
}

func loadTask(t *testing.T, application *App, id string) *store.Task {
	t.Helper()
	task, err := application.Store.Load(id)
	if err != nil {
		t.Fatal(err)
	}
	return task
}

func eventNames(t *testing.T, application *App, id string) string {
	t.Helper()
	events, err := application.Store.Events(id)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, event := range events {
		names = append(names, event.Name)
	}
	return strings.Join(names, ",")
}
