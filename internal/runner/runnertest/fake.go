// Package runnertest is a fake runner for tests: it records every command and answers with
// a function the test supplies.
package runnertest

import (
	"context"
	"strings"
	"sync"

	"taskdeck/internal/runner"
)

// Fake records commands and answers them with Respond (empty output when Respond is nil), or with
// RespondContext when set, which can wait on the command's context like a slow program.
type Fake struct {
	Respond        func(command runner.Command) (string, error)
	RespondContext func(ctx context.Context, command runner.Command) (string, error)
	mutex          sync.Mutex
	commands       []runner.Command
}

// Run records the command and returns RespondContext's or Respond's answer.
func (fake *Fake) Run(ctx context.Context, command runner.Command) (string, error) {
	fake.mutex.Lock()
	fake.commands = append(fake.commands, command)
	fake.mutex.Unlock()
	if fake.RespondContext != nil {
		return fake.RespondContext(ctx, command)
	}
	if fake.Respond == nil {
		return "", nil
	}
	return fake.Respond(command)
}

// Commands returns what has been run so far.
func (fake *Fake) Commands() []runner.Command {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	return append([]runner.Command(nil), fake.commands...)
}

// CommandLines renders each command as "name arg arg…" for compact assertions.
func (fake *Fake) CommandLines() []string {
	var lines []string
	for _, command := range fake.Commands() {
		lines = append(lines, command.String())
	}
	return lines
}

// Find returns the first command whose rendered line starts with prefix.
func (fake *Fake) Find(prefix string) (runner.Command, bool) {
	for _, command := range fake.Commands() {
		if strings.HasPrefix(command.String(), prefix) {
			return command, true
		}
	}
	return runner.Command{}, false
}

// TmuxVerb returns a tmux command's verb and its own arguments, skipping the global
// -L <socket> and -f <config> options in front of it.
func TmuxVerb(command runner.Command) (string, []string) {
	arguments := command.Arguments
	for len(arguments) >= 2 && (arguments[0] == "-L" || arguments[0] == "-f") {
		arguments = arguments[2:]
	}
	if len(arguments) == 0 {
		return "", nil
	}
	return arguments[0], arguments[1:]
}
