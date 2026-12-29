package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"

	"taskdeck/internal/app"
	"taskdeck/internal/runner"
	"taskdeck/internal/walktools"
)

// walkArguments is what `taskdeck walk` was given.
type walkArguments struct {
	TaskID string
	ChatID string
	Mode   string
	Info   bool
	// Orca runs the walkthrough in an Orca tab that closes itself when Neovim quits.
	Orca bool
}

func parseWalk(arguments []string) (walkArguments, error) {
	line, err := parseCommandLine(arguments, []string{"task", "chat", "mode"}, []string{"info", "json", "orca"})
	if err != nil {
		return walkArguments{}, err
	}
	parsed := walkArguments{TaskID: line.values["task"], ChatID: line.values["chat"], Mode: line.values["mode"],
		Info: line.switches["info"], Orca: line.switches["orca"]}
	switch parsed.Mode {
	case "", "last", "ticket", "commit", "flow":
	default:
		return parsed, errors.New("--mode takes last, ticket, commit or flow")
	}
	return parsed, nil
}

// walkCaller is the chat a walkthrough is for: the one named, else the one in this folder (or
// the folder's repository when no task knows it). It prints nothing, so --info stays JSON.
func walkCaller(application *app.App, parsed walkArguments) (app.Caller, error) {
	if parsed.TaskID != "" {
		taskID, err := application.Store.Resolve(parsed.TaskID)
		if err != nil {
			return app.Caller{}, err
		}
		return application.CallerFor(taskID, parsed.ChatID)
	}
	directory, err := os.Getwd()
	if err != nil {
		return app.Caller{}, err
	}
	return application.WalkCallerFor(directory)
}

// writeWalkInfo prints a folder's walkthrough ranges as JSON, for the Neovim plugin.
func writeWalkInfo(output io.Writer, info app.WalkInfo) error {
	encoder := json.NewEncoder(output)
	encoder.SetIndent("", "  ")
	return encoder.Encode(info)
}

func runWalk(application *app.App, arguments []string) int {
	parsed, err := parseWalk(arguments)
	if err != nil {
		return failUsage(err.Error())
	}
	caller, err := walkCaller(application, parsed)
	if err != nil {
		return fail(err)
	}
	if parsed.Info {
		info, err := application.WalkInfo(context.Background(), caller)
		if err != nil {
			return fail(err)
		}
		if err := writeWalkInfo(os.Stdout, info); err != nil {
			return fail(err)
		}
		return 0
	}
	pluginDirectory, err := app.InstallWalkPlugin(walkPluginFiles, application.Home)
	if err != nil {
		return fail(err)
	}
	launch, err := application.WalkCommand(caller, parsed.Mode, pluginDirectory)
	if err != nil {
		return fail(err)
	}
	neovim, err := exec.LookPath(launch.Command[0])
	if err != nil {
		return fail(errors.New("Neovim (nvim) is not installed; install it to walk through changes"))
	}
	if err := os.Chdir(launch.Directory); err != nil {
		return fail(err)
	}
	if parsed.Orca {
		return walkInOrcaTab(application, caller, neovim, launch)
	}
	err = syscall.Exec(neovim, launch.Command, append(os.Environ(), launch.Environment...))
	return fail(fmt.Errorf("could not start Neovim: %w", err))
}

// walkInOrcaTab runs Neovim in this Orca tab and, when it quits, returns to the chat's tab and
// closes this one, so no empty terminal is left behind.
func walkInOrcaTab(application *app.App, caller app.Caller, neovim string, launch app.WalkLaunch) int {
	process := exec.Command(neovim, launch.Command[1:]...)
	process.Env = append(os.Environ(), launch.Environment...)
	process.Stdin, process.Stdout, process.Stderr = os.Stdin, os.Stdout, os.Stderr
	runErr := process.Run()
	if err := application.FinishWalkInOrca(context.Background(), caller.Task.ID, caller.Chat.ID, os.Getenv("ORCA_PANE_KEY")); err != nil {
		return fail(err)
	}
	if runErr != nil {
		return fail(fmt.Errorf("Neovim stopped: %w", runErr))
	}
	return 0
}

// runWalkTools serves a walkthrough helper's tools: pointing, for the Neovim at --socket, and
// reading git history in --folder.
func runWalkTools(arguments []string) int {
	line, err := parseCommandLine(arguments, []string{"socket", "folder"}, nil)
	if err != nil || line.values["socket"] == "" || line.values["folder"] == "" {
		return failUsage("walk-tools needs --socket <path> --folder <path>")
	}
	tools := walktools.Tools(walktools.GitCaller(runner.Exec{}, line.values["folder"]),
		walktools.NeovimCaller(runner.Exec{}, line.values["socket"]))
	if err := walktools.Serve(context.Background(), os.Stdin, os.Stdout, tools); err != nil {
		return fail(err)
	}
	return 0
}
