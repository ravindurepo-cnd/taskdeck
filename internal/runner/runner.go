// Package runner runs external commands (git, tmux, claude) behind an interface that tests
// replace with a fake.
package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// Command is one external command; a nil Env inherits this process's environment.
type Command struct {
	Dir       string
	Stdin     string
	Name      string
	Arguments []string
	Env       []string
}

// String renders the command for error messages.
func (command Command) String() string {
	return strings.TrimSpace(command.Name + " " + strings.Join(command.Arguments, " "))
}

// Runner runs a command and returns its standard output.
type Runner interface {
	Run(ctx context.Context, command Command) (string, error)
}

// Exec runs commands for real.
type Exec struct{}

// waitAfterKill bounds how long Run waits for output once a timed-out command was killed.
const waitAfterKill = 3 * time.Second

// Run runs the command; a failure carries the command's standard error, which is where git,
// tmux and claude explain themselves. Each command gets its own process group, so a timeout
// kills it together with any helpers it started that still hold its output open.
func (Exec) Run(ctx context.Context, command Command) (string, error) {
	process := exec.CommandContext(ctx, command.Name, command.Arguments...)
	process.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	process.Cancel = func() error {
		return syscall.Kill(-process.Process.Pid, syscall.SIGKILL)
	}
	process.WaitDelay = waitAfterKill
	process.Dir = command.Dir
	if command.Env != nil {
		process.Env = command.Env
	}
	if command.Stdin != "" {
		process.Stdin = strings.NewReader(command.Stdin)
	}
	var standardOutput, standardError bytes.Buffer
	process.Stdout = &standardOutput
	process.Stderr = &standardError
	err := process.Run()
	if err == nil {
		return standardOutput.String(), nil
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return standardOutput.String(), fmt.Errorf("%s %s: timed out", command.Name,
			firstArgument(command))
	}
	detail := strings.TrimSpace(standardError.String())
	if detail == "" {
		detail = err.Error()
	}
	return standardOutput.String(), fmt.Errorf("%s %s: %s", command.Name, firstArgument(command),
		detail)
}

func firstArgument(command Command) string {
	if len(command.Arguments) == 0 {
		return ""
	}
	return command.Arguments[0]
}
