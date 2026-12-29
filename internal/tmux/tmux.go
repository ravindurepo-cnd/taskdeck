// Package tmux drives taskdeck's private tmux server (tmux -L <socket>), so the user's own
// tmux sessions and config are never touched. Task windows are named after the task title
// and tagged with the @taskdeck_id window option, which is how they are found; the home
// window is tagged @taskdeck_home. Windows are addressed by their @id, because a task id
// contains a '.', which tmux would read as a pane separator.
package tmux

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"taskdeck/internal/runner"
)

// Window options taskdeck sets on its windows; the status bar reads them too.
const (
	TaskOption      = "@taskdeck_id"
	KindOption      = "@taskdeck_kind"
	HomeOption      = "@taskdeck_home"
	AssistantOption = "@taskdeck_assistant"
	ChatOption      = "@taskdeck_chat"
	WalkOption      = "@taskdeck_walk"
)

// windowNameLimit keeps long task titles from crowding the status bar.
const windowNameLimit = 40

// Client drives one tmux session on taskdeck's own server.
type Client struct {
	Runner  runner.Runner
	Socket  string
	Session string
	Inside  func() bool
}

// WindowSpec describes a task window to open.
type WindowSpec struct {
	TaskID  string
	ChatID  string
	Title   string
	Kind    string
	Dir     string
	Command []string
	// Walk names the walkthrough a window shows ("<task>/<chat>"), so it can be found again.
	Walk string
}

// IsInsideServer reports whether this process runs inside the tmux server named socket: the
// first field of $TMUX is the server's socket path.
func IsInsideServer(socket string) bool {
	socketPath, _, _ := strings.Cut(os.Getenv("TMUX"), ",")
	return socketPath != "" && filepath.Base(socketPath) == socket
}

func (client Client) arguments(arguments ...string) []string {
	if client.Socket == "" {
		return arguments
	}
	return append([]string{"-L", client.Socket}, arguments...)
}

func (client Client) run(ctx context.Context, arguments ...string) (string, error) {
	return client.Runner.Run(ctx, runner.Command{Name: "tmux", Arguments: client.arguments(arguments...)})
}

// AttachArguments is the tmux argument list that attaches to the session.
func (client Client) AttachArguments() []string {
	return client.arguments("attach-session", "-t", client.sessionTarget())
}

func (client Client) sessionTarget() string {
	return "=" + client.Session
}

// SessionExists reports whether the taskdeck session is running.
func (client Client) SessionExists(ctx context.Context) bool {
	_, err := client.run(ctx, "has-session", "-t", client.sessionTarget())
	return err == nil
}

// StartServer starts the server with configPath and creates the session, whose first
// window is home running homeCommand. environment is the server's environment, so
// variables taskdeck must not pass to agents can be left out of it.
func (client Client) StartServer(ctx context.Context, configPath, dir string, homeCommand, environment []string) (string, error) {
	arguments := append([]string{"-f", configPath}, client.arguments(
		"new-session", "-d", "-P", "-F", "#{window_id}", "-s", client.Session, "-n", "home", "-c", dir)...)
	output, err := client.Runner.Run(ctx, runner.Command{Name: "tmux",
		Arguments: append(arguments, homeCommand...), Env: environment})
	if err != nil {
		return "", err
	}
	windowID := strings.TrimSpace(output)
	return windowID, client.tagWindow(ctx, windowID, map[string]string{HomeOption: "1"})
}

// SourceConfig reloads the managed config into a running server.
func (client Client) SourceConfig(ctx context.Context, configPath string) error {
	_, err := client.run(ctx, "source-file", configPath)
	return err
}

// window is one row of list-windows.
type window struct {
	id     string
	name   string
	taskID string
	chatID string
	walk   string
	isHome bool
}

func (client Client) listWindows(ctx context.Context) ([]window, error) {
	if !client.SessionExists(ctx) {
		return nil, nil
	}
	output, err := client.run(ctx, "list-windows", "-t", client.sessionTarget(),
		"-F", "#{window_id}\t#{window_name}\t#{"+TaskOption+"}\t#{"+HomeOption+"}\t#{"+ChatOption+"}\t#{"+WalkOption+"}")
	if err != nil {
		return nil, err
	}
	var windows []window
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Split(strings.TrimRight(line, "\r"), "\t")
		if len(fields) < 2 || fields[0] == "" {
			continue
		}
		for len(fields) < 6 {
			fields = append(fields, "")
		}
		windows = append(windows, window{id: fields[0], name: fields[1], taskID: fields[2],
			isHome: fields[3] == "1", chatID: fields[4], walk: fields[5]})
	}
	return windows, nil
}

// FindWindow returns the id (@N) of the task's window when it exists. Windows from before
// tagging are matched by their name, which was the task id.
func (client Client) FindWindow(ctx context.Context, taskID string) (string, bool, error) {
	windows, err := client.listWindows(ctx)
	if err != nil {
		return "", false, err
	}
	for _, candidate := range windows {
		if candidate.taskID == taskID || candidate.name == taskID {
			return candidate.id, true, nil
		}
	}
	return "", false, nil
}

// FindWalkWindow returns the id of the window showing the walkthrough named walk, when one is
// open.
func (client Client) FindWalkWindow(ctx context.Context, walk string) (string, bool, error) {
	windows, err := client.listWindows(ctx)
	if err != nil {
		return "", false, err
	}
	for _, candidate := range windows {
		if walk != "" && candidate.walk == walk {
			return candidate.id, true, nil
		}
	}
	return "", false, nil
}

// FindChatWindow returns the id of a chat's window when it exists. A task window from before
// windows were tagged with their chat counts as the main chat's.
func (client Client) FindChatWindow(ctx context.Context, taskID, chatID string, isMain bool) (string, bool, error) {
	windows, err := client.listWindows(ctx)
	if err != nil {
		return "", false, err
	}
	for _, candidate := range windows {
		if candidate.taskID == taskID && candidate.chatID == chatID {
			return candidate.id, true, nil
		}
	}
	for _, candidate := range windows {
		if isMain && candidate.chatID == "" && (candidate.taskID == taskID || candidate.name == taskID) {
			return candidate.id, true, nil
		}
	}
	return "", false, nil
}

// FindHome returns the id of the home window when it exists.
func (client Client) FindHome(ctx context.Context) (string, bool, error) {
	windows, err := client.listWindows(ctx)
	if err != nil {
		return "", false, err
	}
	for _, candidate := range windows {
		if candidate.isHome {
			return candidate.id, true, nil
		}
	}
	return "", false, nil
}

// OpenHome creates the home window in front of every other window.
func (client Client) OpenHome(ctx context.Context, dir string, homeCommand []string) (string, error) {
	output, err := client.run(ctx, append([]string{"new-window", "-b", "-d", "-P", "-F", "#{window_id}",
		"-t", client.sessionTarget() + ":^", "-n", "home", "-c", dir}, homeCommand...)...)
	if err != nil {
		return "", err
	}
	windowID := strings.TrimSpace(output)
	return windowID, client.tagWindow(ctx, windowID, map[string]string{HomeOption: "1"})
}

// OpenWindow creates the task's window running spec.Command (the default shell when it is
// empty), creating the session first when needed, and returns the window's id. The window
// is created in the background; Select shows it.
func (client Client) OpenWindow(ctx context.Context, spec WindowSpec) (string, error) {
	name := windowName(spec)
	var arguments []string
	if client.SessionExists(ctx) {
		arguments = []string{"new-window", "-d", "-P", "-F", "#{window_id}",
			"-t", client.sessionTarget() + ":", "-n", name, "-c", spec.Dir}
	} else {
		arguments = []string{"new-session", "-d", "-P", "-F", "#{window_id}",
			"-s", client.Session, "-n", name, "-c", spec.Dir}
	}
	output, err := client.run(ctx, append(arguments, spec.Command...)...)
	if err != nil {
		return "", err
	}
	windowID := strings.TrimSpace(output)
	options := map[string]string{TaskOption: spec.TaskID, KindOption: spec.Kind}
	if spec.ChatID != "" {
		options[ChatOption] = spec.ChatID
	}
	if spec.Walk != "" {
		options[WalkOption] = spec.Walk
	}
	return windowID, client.tagWindow(ctx, windowID, options)
}

func windowName(spec WindowSpec) string {
	name := strings.Join(strings.Fields(spec.Title), " ")
	if name == "" {
		return spec.TaskID
	}
	if runes := []rune(name); len(runes) > windowNameLimit {
		name = string(runes[:windowNameLimit-1]) + "…"
	}
	return name
}

func (client Client) tagWindow(ctx context.Context, windowID string, options map[string]string) error {
	if !strings.HasPrefix(windowID, "@") {
		return errors.New("tmux did not report the new window's id")
	}
	for _, name := range []string{TaskOption, KindOption, HomeOption, ChatOption, WalkOption} {
		value, ok := options[name]
		if !ok {
			continue
		}
		if _, err := client.run(ctx, "set-option", "-w", "-t", windowID, name, value); err != nil {
			return err
		}
	}
	return nil
}

// Select makes the window current in the taskdeck session and, when this process runs
// inside the taskdeck server, switches its client there too. The switch is best effort: the
// window is already current, and a client-less run (a script) has nothing to switch.
func (client Client) Select(ctx context.Context, windowID string) error {
	if _, err := client.run(ctx, "select-window", "-t", windowID); err != nil {
		return err
	}
	if client.Inside() {
		_, _ = client.run(ctx, "switch-client", "-t", client.sessionTarget())
	}
	return nil
}

// FindAssistantPane returns the id (%N) of the assistant pane in the home window, if open.
func (client Client) FindAssistantPane(ctx context.Context, homeWindowID string) (string, bool, error) {
	output, err := client.run(ctx, "list-panes", "-t", homeWindowID, "-F", "#{pane_id}\t#{"+AssistantOption+"}")
	if err != nil {
		return "", false, err
	}
	for _, line := range strings.Split(output, "\n") {
		paneID, tag, _ := strings.Cut(strings.TrimSpace(line), "\t")
		if tag == "1" {
			return paneID, true, nil
		}
	}
	return "", false, nil
}

// OpenAssistantPane splits the home window and runs command in a new pane on the right,
// which takes the keyboard.
func (client Client) OpenAssistantPane(ctx context.Context, homeWindowID, dir string, command []string) (string, error) {
	output, err := client.run(ctx, append([]string{"split-window", "-h", "-l", "45%", "-P", "-F", "#{pane_id}",
		"-t", homeWindowID, "-c", dir}, command...)...)
	if err != nil {
		return "", err
	}
	paneID := strings.TrimSpace(output)
	if !strings.HasPrefix(paneID, "%") {
		return "", errors.New("tmux did not report the new pane's id")
	}
	_, err = client.run(ctx, "set-option", "-p", "-t", paneID, AssistantOption, "1")
	return paneID, err
}

// KillPane closes a pane and whatever runs in it.
func (client Client) KillPane(ctx context.Context, paneID string) error {
	_, err := client.run(ctx, "kill-pane", "-t", paneID)
	return err
}

// RespawnPane replaces what runs in a pane with command, in dir.
func (client Client) RespawnPane(ctx context.Context, paneID, dir string, command []string) error {
	_, err := client.run(ctx, append([]string{"respawn-pane", "-k", "-t", paneID, "-c", dir}, command...)...)
	return err
}

// RespawnWindow replaces what runs in a window (a shell left behind by an ended chat) with
// command, in dir.
func (client Client) RespawnWindow(ctx context.Context, windowID, dir string, command []string) error {
	_, err := client.run(ctx, append([]string{"respawn-pane", "-k", "-t", windowID, "-c", dir}, command...)...)
	return err
}

// PanePID is the process id of the program a window's pane started with.
func (client Client) PanePID(ctx context.Context, windowID string) (int, error) {
	output, err := client.run(ctx, "display-message", "-p", "-t", windowID, "#{pane_pid}")
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(output))
}

// KillWindow closes a window and whatever runs in it.
func (client Client) KillWindow(ctx context.Context, windowID string) error {
	_, err := client.run(ctx, "kill-window", "-t", windowID)
	return err
}

// SetGlobalOption sets a user option (such as the status bar's need-you count).
func (client Client) SetGlobalOption(ctx context.Context, name, value string) error {
	_, err := client.run(ctx, "set-option", "-g", name, value)
	return err
}

// DisplayMessage shows a short message in the status line of attached clients.
func (client Client) DisplayMessage(ctx context.Context, message string) error {
	_, err := client.run(ctx, "display-message", "-d", "4000", strings.ReplaceAll(message, "#", "##"))
	return err
}

// DetachClients detaches everyone attached to the session; agents keep running.
func (client Client) DetachClients(ctx context.Context) error {
	_, err := client.run(ctx, "detach-client", "-s", client.sessionTarget())
	return err
}

// AttachCommand is what to run from a plain terminal to see the session.
func (client Client) AttachCommand() string {
	return "tmux " + strings.Join(client.AttachArguments(), " ")
}
