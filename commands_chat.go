package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"taskdeck/internal/app"
	"taskdeck/internal/rpc"
	"taskdeck/internal/store"
)

// chatNewArguments is what `taskdeck chat new` was given.
type chatNewArguments struct {
	Name         string
	Agent        string
	TaskID       string
	Brief        string
	SameWorktree bool
}

// readBrief reads a brief from stdin when value is "-", else from the file value names.
func readBrief(value string, stdin io.Reader) (string, error) {
	var data []byte
	var err error
	if value == "-" {
		data, err = io.ReadAll(stdin)
	} else {
		data, err = os.ReadFile(value)
	}
	if err != nil {
		return "", fmt.Errorf("reading the brief: %w", err)
	}
	return strings.TrimSpace(string(data)), nil
}

func parseChatNew(arguments []string, stdin io.Reader) (chatNewArguments, error) {
	line, err := parseCommandLine(arguments, []string{"name", "agent", "task", "brief"}, []string{"same-worktree"})
	if err != nil {
		return chatNewArguments{}, err
	}
	parsed := chatNewArguments{Name: strings.TrimSpace(line.values["name"]), Agent: line.values["agent"],
		TaskID: line.values["task"], SameWorktree: line.switches["same-worktree"]}
	if parsed.Name == "" {
		return parsed, errors.New("chat new needs --name")
	}
	if value, ok := line.values["brief"]; ok {
		if parsed.Brief, err = readBrief(value, stdin); err != nil {
			return parsed, err
		}
	}
	return parsed, nil
}

func parseTaskNew(arguments []string, stdin io.Reader) (app.AddRequest, error) {
	line, err := parseCommandLine(arguments, []string{"title", "ticket", "kind", "repo", "base", "brief"}, nil)
	if err != nil {
		return app.AddRequest{}, err
	}
	request := app.AddRequest{Title: strings.TrimSpace(line.values["title"]), Kind: valueOr(line.values["kind"], store.KindCode),
		TicketKey: strings.TrimSpace(line.values["ticket"]), Repo: line.values["repo"], Base: line.values["base"]}
	if request.Title == "" {
		return request, errors.New("task new needs --title")
	}
	if value, ok := line.values["brief"]; ok {
		if request.Brief, err = readBrief(value, stdin); err != nil {
			return request, err
		}
	}
	return request, nil
}

func parseHandoff(arguments []string, stdin io.Reader) (string, string, error) {
	line, err := parseCommandLine(arguments, []string{"task", "brief"}, nil)
	if err != nil {
		return "", "", err
	}
	brief := ""
	if value, ok := line.values["brief"]; ok {
		if brief, err = readBrief(value, stdin); err != nil {
			return "", "", err
		}
	}
	return line.values["task"], brief, nil
}

// updateTarget splits update's positionals: "<id> <words>", or just "<words>" from inside a chat.
func updateTarget(positionals []string) (string, string) {
	if len(positionals) == 1 {
		return "", positionals[0]
	}
	if len(positionals) == 2 {
		return positionals[0], positionals[1]
	}
	return "", ""
}

// resolveCaller finds the chat a command runs for and prints the guess when it had to make one.
func resolveCaller(application *app.App, explicitTaskID string) (app.Caller, error) {
	directory, err := os.Getwd()
	if err != nil {
		return app.Caller{}, err
	}
	caller, err := application.ResolveCaller(os.Getenv(app.ChatEnvironmentVariable), directory, explicitTaskID)
	if err == nil && caller.Assumed != "" {
		fmt.Println(caller.Assumed)
	}
	return caller, err
}

func runChat(application *app.App, arguments []string) int {
	if len(arguments) == 0 {
		return failUsage("chat needs new, list, retire or restore")
	}
	subcommand, rest := arguments[0], arguments[1:]
	switch subcommand {
	case "new":
		parsed, err := parseChatNew(rest, os.Stdin)
		if err != nil {
			return failUsage(err.Error())
		}
		caller, err := resolveCaller(application, parsed.TaskID)
		if err != nil {
			return fail(err)
		}
		_, message, err := application.NewChat(context.Background(), app.NewChatRequest{Caller: caller, Name: parsed.Name,
			SameWorktree: parsed.SameWorktree, Agent: parsed.Agent, Brief: parsed.Brief})
		if err != nil {
			return fail(err)
		}
		fmt.Println(message)
		return 0
	case "list":
		return runChatList(application, rest)
	case "retire", "restore":
		line, err := parseCommandLine(rest, []string{"task"}, nil)
		if err != nil || len(line.positionals) != 1 {
			return failUsage("chat " + subcommand + " needs a chat id, such as c2")
		}
		caller, err := resolveCaller(application, line.values["task"])
		if err != nil {
			return fail(err)
		}
		if subcommand == "retire" {
			err = application.RetireChat(context.Background(), caller.Task.ID, line.positionals[0], false)
		} else {
			err = application.RestoreChat(caller.Task.ID, line.positionals[0])
		}
		if err != nil {
			return fail(err)
		}
		fmt.Printf("%sd chat %s of %s\n", subcommand, line.positionals[0], caller.Task.Title)
		return 0
	}
	return failUsage("unknown chat command " + subcommand)
}

func runChatList(application *app.App, arguments []string) int {
	line, err := parseCommandLine(arguments, []string{"task"}, nil)
	if err != nil {
		return failUsage(err.Error())
	}
	caller, err := resolveCaller(application, line.values["task"])
	if err != nil {
		return fail(err)
	}
	chats, err := application.Store.LoadChats(caller.Task.ID)
	if err != nil {
		return fail(err)
	}
	for _, chat := range chats {
		role := ""
		switch {
		case chat.Retired:
			role = " (retired)"
		case chat.Main:
			role = " (main)"
		}
		fmt.Printf("%-4s %-24s %-8s %s%s\n", chat.ID, chat.Name, valueOr(chat.State, "-"), chat.Directory, role)
	}
	return 0
}

func runTask(application *app.App, arguments []string) int {
	if len(arguments) == 0 || arguments[0] != "new" {
		return failUsage("task needs new")
	}
	request, err := parseTaskNew(arguments[1:], os.Stdin)
	if err != nil {
		return failUsage(err.Error())
	}
	if caller, callerErr := resolveCaller(application, ""); callerErr == nil {
		request.Caller = &caller
	}
	result, err := application.Add(context.Background(), request)
	if err != nil {
		return fail(err)
	}
	fmt.Println(result.Message)
	return 0
}

func runHandoff(application *app.App, arguments []string) int {
	taskID, brief, err := parseHandoff(arguments, os.Stdin)
	if err != nil {
		return failUsage(err.Error())
	}
	caller, err := resolveCaller(application, taskID)
	if err != nil {
		return fail(err)
	}
	_, message, err := application.Handoff(context.Background(), app.HandoffRequest{Caller: caller, Brief: brief})
	if err != nil {
		return fail(err)
	}
	fmt.Println(message)
	return 0
}

func runSkill(arguments []string) int {
	if len(arguments) != 1 || arguments[0] != "install" {
		return failUsage("skill needs install")
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		return fail(err)
	}
	paths, err := app.InstallSkill(userHome)
	for _, path := range paths {
		fmt.Println("wrote", path)
	}
	if err != nil {
		return fail(err)
	}
	return 0
}

// parseRpc reads `taskdeck rpc [--surface orca]`: the place the face runs, or "".
func parseRpc(arguments []string) (string, error) {
	line, err := parseCommandLine(arguments, []string{"surface"}, nil)
	if err != nil {
		return "", err
	}
	surface := line.values["surface"]
	if surface != "" && surface != store.SurfaceOrca {
		return "", errors.New("--surface takes orca")
	}
	return surface, nil
}

// runRpc serves a face; from Orca (--surface orca) chats open in Orca and alerts are pushed to
// the face, which shows them through Orca.
func runRpc(application *app.App, arguments []string) int {
	surface, err := parseRpc(arguments)
	if err != nil {
		return failUsage(err.Error())
	}
	server := rpc.NewServer(rpc.NewEngine(application), os.Stdout)
	if surface == store.SurfaceOrca {
		application.Here = store.SurfaceOrca
		application.Notify = func(_ context.Context, notification app.Notification) error {
			server.Push("notify", map[string]string{"title": notification.Subtitle, "body": notification.Body})
			return nil
		}
	}
	if err := server.Serve(context.Background(), os.Stdin, 5*time.Second); err != nil {
		return fail(err)
	}
	return 0
}
