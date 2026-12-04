// Package tmux opens and selects task windows in taskdeck's tmux session. Windows are named
// after the task id and also tagged with the @taskdeck_id window option, so a window renamed
// by hand is still found. Windows are addressed by their @id, because a task id contains a
// '.', which tmux would read as a pane separator.
package tmux

import (
	"context"
	"errors"
	"os"
	"strings"

	"taskdeck/internal/runner"
)

const taskOption = "@taskdeck_id"

// Client drives tmux for one taskdeck session.
type Client struct {
	Runner  runner.Runner
	Session string
	Inside  func() bool
}

// IsInsideTmux reports whether taskdeck itself runs inside tmux.
func IsInsideTmux() bool {
	return os.Getenv("TMUX") != ""
}

func (client Client) run(ctx context.Context, arguments ...string) (string, error) {
	return client.Runner.Run(ctx, runner.Command{Name: "tmux", Arguments: arguments})
}

func (client Client) sessionTarget() string {
	return "=" + client.Session
}

func (client Client) sessionExists(ctx context.Context) bool {
	_, err := client.run(ctx, "has-session", "-t", client.sessionTarget())
	return err == nil
}

// FindWindow returns the id (@N) of the task's window when the session and window exist.
func (client Client) FindWindow(ctx context.Context, taskID string) (string, bool, error) {
	if !client.sessionExists(ctx) {
		return "", false, nil
	}
	output, err := client.run(ctx, "list-windows", "-t", client.sessionTarget(),
		"-F", "#{window_id}\t#{window_name}\t#{"+taskOption+"}")
	if err != nil {
		return "", false, err
	}
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Split(strings.TrimRight(line, "\r"), "\t")
		if len(fields) < 2 {
			continue
		}
		isTagged := len(fields) > 2 && fields[2] == taskID
		if isTagged || fields[1] == taskID {
			return fields[0], true, nil
		}
	}
	return "", false, nil
}

// OpenWindow creates the task's window in dir running command (the default shell when
// command is empty), creating the taskdeck session first when needed, and returns the
// window's id. The window is created in the background; Select shows it.
func (client Client) OpenWindow(ctx context.Context, taskID, dir string, command []string) (string, error) {
	var arguments []string
	if client.sessionExists(ctx) {
		arguments = []string{"new-window", "-d", "-P", "-F", "#{window_id}",
			"-t", client.sessionTarget() + ":", "-n", taskID, "-c", dir}
	} else {
		arguments = []string{"new-session", "-d", "-P", "-F", "#{window_id}",
			"-s", client.Session, "-n", taskID, "-c", dir}
	}
	output, err := client.run(ctx, append(arguments, command...)...)
	if err != nil {
		return "", err
	}
	windowID := strings.TrimSpace(output)
	if !strings.HasPrefix(windowID, "@") {
		return "", errors.New("tmux did not report the new window's id")
	}
	if _, err := client.run(ctx, "set-option", "-w", "-t", windowID, taskOption, taskID); err != nil {
		return "", err
	}
	return windowID, nil
}

// Select makes the window current in the taskdeck session and, when taskdeck runs inside
// tmux, switches this client to that session. The switch is best effort: the window is
// already current, and a client-less run (a script inside tmux) has nothing to switch.
func (client Client) Select(ctx context.Context, windowID string) error {
	if _, err := client.run(ctx, "select-window", "-t", windowID); err != nil {
		return err
	}
	if client.Inside() {
		_, _ = client.run(ctx, "switch-client", "-t", client.sessionTarget())
	}
	return nil
}

// AttachCommand is what to run from outside tmux to see the session.
func (client Client) AttachCommand() string {
	return "tmux attach -t " + client.Session
}
