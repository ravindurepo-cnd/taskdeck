// Command taskdeck is a terminal home screen for one person's open tasks.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"taskdeck/internal/app"
	"taskdeck/internal/timeutil"
	"taskdeck/internal/tui"
)

const usage = `usage:
  taskdeck                       open the home screen
  taskdeck add "<title>" [kind]  add a task; kind is code, review, email or other (default)
        [--next "next action"] [--ticket "text or link" | --ticket -  (read stdin)]
        [--due "12/10/26 17:00"] [--priority 1-3]
  taskdeck list                  print the ranked list as plain text
  taskdeck park <id> [--wake "12/10/26 09:00"] [--note "text"]
  taskdeck resume <id>           open or select the task's tmux window
  taskdeck done <id>             mark done and move the folder to archive/
  taskdeck sync                  refresh status lines from linked sessions
  taskdeck doctor                check tmux, claude, git; report broken tasks
  taskdeck brief <id>            rewrite the task's brief.md now (park does this when due)

Task ids can be shortened to any unique prefix.
`

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(arguments []string) int {
	application, err := app.Open()
	if err != nil {
		return fail(err)
	}
	if len(arguments) == 0 {
		return runHomeScreen(application)
	}
	command, rest := arguments[0], arguments[1:]
	switch command {
	case "add":
		return runAdd(application, rest)
	case "list":
		return runList(application)
	case "park":
		return runPark(application, rest)
	case "resume":
		return runResume(application, rest)
	case "brief":
		return runBrief(application, rest)
	case "done":
		return runDone(application, rest)
	case "sync":
		return runSync(application)
	case "doctor":
		return runDoctor(application)
	case "help", "-h", "--help":
		fmt.Print(usage)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "taskdeck: unknown command %q\n\n%s", command, usage)
		return 2
	}
}

func fail(err error) int {
	fmt.Fprintln(os.Stderr, "taskdeck:", err)
	return 1
}

func failUsage(message string) int {
	fmt.Fprintf(os.Stderr, "taskdeck: %s\n\n%s", message, usage)
	return 2
}

func runHomeScreen(application *app.App) int {
	finalModel, err := tea.NewProgram(tui.New(application), tea.WithAltScreen()).Run()
	if err != nil {
		return fail(err)
	}
	if model, ok := finalModel.(tui.Model); ok && model.ExitMessage() != "" {
		fmt.Println(model.ExitMessage())
	}
	return 0
}

func runResume(application *app.App, arguments []string) int {
	id, code := singleTaskID(application, "resume", arguments)
	if code != 0 {
		return code
	}
	result, err := application.Resume(context.Background(), id)
	if err != nil {
		return fail(err)
	}
	fmt.Println(result.Message)
	return 0
}

func runDone(application *app.App, arguments []string) int {
	id, code := singleTaskID(application, "done", arguments)
	if code != 0 {
		return code
	}
	task, err := application.Done(id)
	if err != nil {
		return fail(err)
	}
	fmt.Println(app.DescribeDone(*task))
	return 0
}

func runSync(application *app.App) int {
	changed, err := application.Sync()
	if err != nil {
		return fail(err)
	}
	fmt.Printf("%d task(s) updated from their sessions\n", changed)
	return 0
}

func runDoctor(application *app.App) int {
	report := application.Doctor()
	fmt.Print(report.Format())
	if report.HasProblems() {
		return 1
	}
	return 0
}

func runBrief(application *app.App, arguments []string) int {
	id, code := singleTaskID(application, "brief", arguments)
	if code != 0 {
		return code
	}
	if err := application.WriteBrief(context.Background(), id); err != nil {
		return fail(err)
	}
	fmt.Println("brief rewritten:", application.Store.BriefPath(id))
	return 0
}

// singleTaskID resolves the one task id a command takes; a non-zero code means it failed.
func singleTaskID(application *app.App, command string, arguments []string) (string, int) {
	if len(arguments) != 1 || strings.HasPrefix(arguments[0], "--") {
		return "", failUsage(command + " needs exactly one task id")
	}
	id, err := application.Store.Resolve(arguments[0])
	if err != nil {
		return "", fail(err)
	}
	return id, 0
}

func runList(application *app.App) int {
	board, err := application.LoadBoard()
	if err != nil {
		return fail(err)
	}
	fmt.Print(tui.FormatPlainList(board))
	return 0
}

func runAdd(application *app.App, arguments []string) int {
	line, err := parseCommandLine(arguments,
		[]string{"next", "ticket", "due", "priority", "repo"}, []string{"wait"})
	if err != nil {
		return failUsage(err.Error())
	}
	if len(line.positionals) < 1 || len(line.positionals) > 2 {
		return failUsage("add needs a title and optionally a kind")
	}
	request := app.AddRequest{
		Title:              line.positionals[0],
		NextAction:         line.values["next"],
		Ticket:             line.values["ticket"],
		Repo:               line.values["repo"],
		StartInvestigation: !line.switches["wait"],
	}
	if len(line.positionals) == 2 {
		request.Kind = line.positionals[1]
	}
	if request.Ticket == "-" {
		stdin, err := io.ReadAll(os.Stdin)
		if err != nil {
			return fail(err)
		}
		request.Ticket = string(stdin)
	}
	if dueText := line.values["due"]; dueText != "" {
		due, err := timeutil.ParseTime(dueText, application.Now())
		if err != nil {
			return fail(err)
		}
		request.Due = &due
	}
	if priorityText := line.values["priority"]; priorityText != "" {
		priority, err := strconv.Atoi(priorityText)
		if err != nil || priority < 1 {
			return failUsage("--priority must be a whole number, 1 being the highest")
		}
		request.Priority = priority
	}
	result, err := application.Add(context.Background(), request)
	if result.Task != nil {
		fmt.Printf("%s  %s\n", result.Task.ID, result.Message)
	}
	if err != nil {
		return fail(err)
	}
	return 0
}

func runPark(application *app.App, arguments []string) int {
	line, err := parseCommandLine(arguments, []string{"wake", "note"}, nil)
	if err != nil {
		return failUsage(err.Error())
	}
	if len(line.positionals) != 1 {
		return failUsage("park needs exactly one task id")
	}
	id, err := application.Store.Resolve(line.positionals[0])
	if err != nil {
		return fail(err)
	}
	request := app.ParkRequest{Note: line.values["note"]}
	if wakeText := line.values["wake"]; wakeText != "" {
		wakeAt, err := app.ParseWakeTime(wakeText, application.Now())
		if err != nil {
			return fail(err)
		}
		request.WakeAt = &wakeAt
	}
	task, err := application.Park(id, request)
	if err != nil {
		return fail(err)
	}
	fmt.Println(app.DescribePark(*task, application.Now()))
	return 0
}

// commandLine is a subcommand's arguments split into positionals, --name value flags and
// --name switches; flags may come before or after positionals.
type commandLine struct {
	positionals []string
	values      map[string]string
	switches    map[string]bool
}

func parseCommandLine(arguments, valueFlags, switchFlags []string) (commandLine, error) {
	line := commandLine{values: map[string]string{}, switches: map[string]bool{}}
	isValueFlag := toSet(valueFlags)
	isSwitchFlag := toSet(switchFlags)
	for index := 0; index < len(arguments); index++ {
		argument := arguments[index]
		if !strings.HasPrefix(argument, "--") || argument == "--" {
			line.positionals = append(line.positionals, argument)
			continue
		}
		name, inlineValue, hasInlineValue := strings.Cut(strings.TrimPrefix(argument, "--"), "=")
		switch {
		case isSwitchFlag[name] && !hasInlineValue:
			line.switches[name] = true
		case isValueFlag[name] && hasInlineValue:
			line.values[name] = inlineValue
		case isValueFlag[name] && index+1 < len(arguments):
			index++
			line.values[name] = arguments[index]
		case isValueFlag[name]:
			return line, fmt.Errorf("--%s needs a value", name)
		default:
			return line, fmt.Errorf("unknown flag --%s", name)
		}
	}
	return line, nil
}

func toSet(names []string) map[string]bool {
	set := map[string]bool{}
	for _, name := range names {
		set[name] = true
	}
	return set
}
