// Command taskdeck is a terminal home screen for one person's open tasks.
package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"taskdeck/internal/app"
	"taskdeck/internal/store"
	"taskdeck/internal/timeutil"
	"taskdeck/internal/tui"
)

const usage = `usage:
  taskdeck                       open the workspace (home screen and task chats); no tmux
                                 knowledge needed, run it from any terminal
  taskdeck add "<title>" [kind]  add a task; kind is code, review, email or other (default)
        [--next "next action"] [--ticket "text or link" | --ticket -  (read stdin)]
        [--due "12/10/26 17:00"] [--priority 1-3]
  taskdeck list                  print the ranked list as plain text
  taskdeck park <id> [--wake "12/10/26 09:00"] [--note "text"]
  taskdeck resume <id>           open or select the task's tmux window
  taskdeck update [<id>] "what happened, in plain words"
        [--mine | --waiting] [--next "…"] [--check-back "thu 09:00"]
                                 without flags the words are read: whose move, what it
                                 waits on, when to check back
  taskdeck edit <id> [--title "…"] [--next "…"] [--due "12/10/26 17:00" | --due none]
        [--priority 1-3]
  taskdeck done <id>             mark done and move the folder to archive/
  taskdeck adopt <worktree> [--title "…"] [--kind code]
                                 bring an existing git worktree in as a parked task, with
                                 its Claude Code sessions linked and a brief written
  taskdeck adopt --scan <repo>   list the repo's worktrees that are not tasks yet, then pick
  taskdeck chat new --name "<name>" [--same-worktree] [--task <id>] --brief -|<file>
                                 start a sub-chat of the task (from inside a chat, the
                                 chat's task) in its own worktree, from a short brief
  taskdeck chat list|retire <chat>|restore <chat> [--task <id>]
  taskdeck task new --title "<title>" [--ticket KEY] [--repo <path>] [--base <branch>]
        --brief -|<file>         start a separate ticket as its own task and chat
  taskdeck handoff [--task <id>] [--brief -|<file>]
                                 replace this chat with a fresh one from a brief
  taskdeck skill install         teach agents the commands above
  taskdeck walk [--task <id>] [--chat <id>] [--mode last|ticket|commit|flow]
                                 walk through a chat's changes in Neovim, with a helper
  taskdeck walk --info --json    the ranges a walkthrough of this folder can show
  taskdeck home                  the home screen alone, in this terminal
  taskdeck orca setup            add the taskdeck folder to Orca's left bar (once)
  taskdeck rpc                   serve the board and actions as JSON lines on stdin/stdout
                                 (for the Orca plugin)
  taskdeck sync                  refresh every chat from Claude Code, Orca and transcripts
  taskdeck doctor                check tmux, claude, git; report broken tasks
  taskdeck brief <id>            rewrite the task's brief.md now (park does this when due)
  taskdeck summarize <id>        re-read the task's chat now: status, next action, whose move

Task ids can be shortened to any unique prefix.
`

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(arguments []string) int {
	if len(arguments) > 0 && arguments[0] == "walk-tools" {
		return runWalkTools(arguments[1:])
	}
	application, err := app.Open()
	if err != nil {
		return fail(err)
	}
	defer application.WaitForSnapshots()
	application.Here = hereFromEnvironment(os.Getenv)
	if len(arguments) == 0 {
		return runWorkspace(application)
	}
	command, rest := arguments[0], arguments[1:]
	switch command {
	case "home":
		return runHomeScreen(application)
	case "bar":
		application.Here = ""
		return runBar(application, rest)
	case "add":
		return runAdd(application, rest)
	case "list":
		return runList(application)
	case "park":
		return runPark(application, rest)
	case "resume":
		return runResume(application, rest)
	case "update":
		return runUpdate(application, rest)
	case "edit":
		return runEdit(application, rest)
	case "brief":
		return runBrief(application, rest)
	case "summarize":
		return runSummarize(application, rest)
	case "done":
		return runDone(application, rest)
	case "adopt":
		return runAdopt(application, rest)
	case "chat":
		return runChat(application, rest)
	case "task":
		return runTask(application, rest)
	case "handoff":
		return runHandoff(application, rest)
	case "skill":
		return runSkill(rest)
	case "rpc":
		return runRpc(application, rest)
	case "walk":
		return runWalk(application, rest)
	case "orca":
		return runOrca(application, rest)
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
	if os.Getenv(app.HereVariable) == store.SurfaceOrca {
		_ = application.MarkOrcaHomeRunning(os.Getpid(), os.Getenv("ORCA_PANE_KEY"))
	}
	finalModel, err := tea.NewProgram(tui.New(application), tea.WithAltScreen(), tea.WithMouseAllMotion()).Run()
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
	if result.AttachCommand != "" && isTerminal(os.Stdout) {
		return attachOrFail(application)
	}
	fmt.Println(result.Message)
	return 0
}

func runUpdate(application *app.App, arguments []string) int {
	line, err := parseCommandLine(arguments, []string{"next", "check-back"}, []string{"mine", "waiting"})
	if err != nil {
		return failUsage(err.Error())
	}
	idOrPrefix, words := updateTarget(line.positionals)
	if words == "" {
		return failUsage("update needs what happened (and a task id outside a chat)")
	}
	if line.switches["mine"] && line.switches["waiting"] {
		return failUsage("use --mine or --waiting, not both")
	}
	var id string
	if idOrPrefix == "" {
		caller, err := resolveCaller(application, "")
		if err != nil {
			return fail(err)
		}
		id = caller.Task.ID
	} else if id, err = application.Store.Resolve(idOrPrefix); err != nil {
		return fail(err)
	}
	_, hasNext := line.values["next"]
	if !line.switches["mine"] && !line.switches["waiting"] && !hasNext && line.values["check-back"] == "" {
		outcome, err := application.UpdateFromWords(context.Background(), id, words)
		if err != nil {
			return fail(err)
		}
		fmt.Println(app.DescribeUpdateOutcome(outcome, application.Now()))
		return 0
	}
	request := app.UpdateRequest{Text: words}
	if line.switches["mine"] {
		request.Turn = app.TurnMine
	}
	if line.switches["waiting"] {
		request.Turn = app.TurnOthers
	}
	if next, ok := line.values["next"]; ok {
		request.NextAction = &next
	}
	if checkBack := line.values["check-back"]; checkBack != "" {
		moment, err := app.ParseWakeTime(checkBack, application.Now())
		if err != nil {
			return fail(err)
		}
		request.CheckBack = &moment
	}
	task, err := application.LogUpdate(id, request)
	if err != nil {
		return fail(err)
	}
	fmt.Println(app.DescribeUpdate(*task, application.Now()))
	return 0
}

func runEdit(application *app.App, arguments []string) int {
	line, err := parseCommandLine(arguments, []string{"title", "next", "due", "priority"}, nil)
	if err != nil {
		return failUsage(err.Error())
	}
	if len(line.positionals) != 1 {
		return failUsage("edit needs exactly one task id")
	}
	id, err := application.Store.Resolve(line.positionals[0])
	if err != nil {
		return fail(err)
	}
	var request app.EditRequest
	if title, ok := line.values["title"]; ok {
		request.Title = &title
	}
	if next, ok := line.values["next"]; ok {
		request.NextAction = &next
	}
	if dueText, ok := line.values["due"]; ok {
		if dueText == "none" || dueText == "" {
			request.ClearDue = true
		} else {
			due, err := timeutil.ParseTime(dueText, application.Now())
			if err != nil {
				return fail(err)
			}
			request.Due = &due
		}
	}
	if priorityText := line.values["priority"]; priorityText != "" {
		priority, err := strconv.Atoi(priorityText)
		if err != nil || priority < 1 {
			return failUsage("--priority must be a whole number, 1 being the highest")
		}
		request.Priority = priority
	}
	task, err := application.EditTask(id, request)
	if err != nil {
		return fail(err)
	}
	fmt.Println("edited", task.Title)
	return 0
}

// runWorkspace starts or re-attaches the workspace; on success this process becomes the
// tmux client and does not return.
func runWorkspace(application *app.App) int {
	if err := application.Workspace.Open(context.Background()); err != nil {
		return fail(err)
	}
	return 0
}

func attachOrFail(application *app.App) int {
	if err := application.Workspace.Attach(); err != nil {
		return fail(err)
	}
	return 0
}

// runBar handles the status bar's Home, Park and Done (clicked or bound to keys) and reports
// back in the status line, since it runs from tmux with no terminal of its own.
func runBar(application *app.App, arguments []string) int {
	ctx := context.Background()
	report := func(message string) { _ = application.Tmux.DisplayMessage(ctx, message) }
	if len(arguments) == 0 {
		return failUsage("bar needs an action")
	}
	action, taskID, chatID := arguments[0], "", ""
	if len(arguments) > 1 {
		taskID = arguments[1]
	}
	if len(arguments) > 2 {
		chatID = arguments[2]
	}
	if action != "home" && action != "ask" && taskID == "" {
		report("Open a task first: " + action + " works on the task you are in")
		return 1
	}
	var message string
	var err error
	switch action {
	case "home":
		err = application.Workspace.GoHome(ctx)
	case "ask":
		if err = application.Workspace.GoHome(ctx); err == nil {
			_, err = application.ToggleAssistant(ctx)
		}
	case "park":
		message, err = parkFromBar(ctx, application, taskID)
	case "done":
		message, err = finishFromBar(ctx, application, taskID)
	case "walk":
		message, err = application.OpenWalk(ctx, taskID, chatID)
	default:
		return failUsage("unknown bar action " + action)
	}
	if err != nil {
		report("taskdeck: " + err.Error())
		return 1
	}
	if message != "" {
		report(message)
	}
	return 0
}

func parkFromBar(ctx context.Context, application *app.App, taskID string) (string, error) {
	task, err := application.Park(taskID, app.ParkRequest{})
	if err != nil {
		return "", err
	}
	return app.DescribePark(*task, application.Now()), application.Workspace.GoHome(ctx)
}

// finishFromBar archives the task, goes home, then closes the task's window (ending its
// agent; the transcript stays on disk).
func finishFromBar(ctx context.Context, application *app.App, taskID string) (string, error) {
	windowID, hasWindow, _ := application.Tmux.FindWindow(ctx, taskID)
	task, err := application.Done(taskID)
	if err != nil {
		return "", err
	}
	if err := application.Workspace.GoHome(ctx); err != nil {
		return "", err
	}
	if hasWindow {
		_ = application.Tmux.KillWindow(ctx, windowID)
	}
	return app.DescribeDone(*task), nil
}

func isTerminal(file *os.File) bool {
	info, err := file.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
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

func runAdopt(application *app.App, arguments []string) int {
	line, err := parseCommandLine(arguments, []string{"title", "kind", "scan"}, nil)
	if err != nil {
		return failUsage(err.Error())
	}
	if repo := line.values["scan"]; repo != "" {
		return runAdoptScan(application, repo)
	}
	if len(line.positionals) != 1 {
		return failUsage("adopt needs a worktree path, or --scan <repo>")
	}
	request := app.AdoptRequest{Path: line.positionals[0], Title: line.values["title"], Kind: line.values["kind"]}
	if err := adoptAndReport(application, request); err != nil {
		return fail(err)
	}
	return 0
}

func adoptAndReport(application *app.App, request app.AdoptRequest) error {
	result, err := application.Adopt(context.Background(), request)
	if err != nil {
		return err
	}
	if result.AlreadyAdopted {
		fmt.Printf("%s  already a task: %s\n", result.Task.ID, result.Task.Title)
		return nil
	}
	fmt.Printf("%s  adopted %s (%d session(s) linked)\n", result.Task.ID, result.Task.Title, result.SessionsLinked)
	fmt.Printf("    next action: %s\n", valueOr(result.Task.NextAction, "(none yet)"))
	if result.BriefError != nil {
		fmt.Printf("    brief: not written (%v); brief.md left empty\n", result.BriefError)
	}
	return nil
}

// runAdoptScan lists adoptable worktrees, asks which to adopt, and adopts them in order,
// stopping at the first failure.
func runAdoptScan(application *app.App, repo string) int {
	candidates, err := application.ScanAdoptable(context.Background(), repo)
	if err != nil {
		return fail(err)
	}
	candidates = app.SortedCandidates(candidates)
	if len(candidates) == 0 {
		fmt.Println("every worktree of", repo, "is already a task")
		return 0
	}
	for index, candidate := range candidates {
		when := "no commits"
		if !candidate.LastCommit.IsZero() {
			when = candidate.LastCommit.Local().Format("01/02/06 15:04")
		}
		detail := fmt.Sprintf("%s   %d session(s)", when, candidate.Sessions)
		if candidate.Missing {
			detail = "missing on disk; run git worktree prune"
		}
		fmt.Printf("%3d  %-40s  %s\n     %s\n", index+1, candidate.Worktree.BranchName(), detail,
			candidate.Worktree.Path)
	}
	fmt.Print("Adopt which? (e.g. 1,3-5 or all; enter for none): ")
	answer, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	selection, err := app.ParseSelection(answer, len(candidates))
	if err != nil {
		return fail(err)
	}
	var adopted []string
	for _, position := range selection {
		candidate := candidates[position-1]
		fmt.Printf("adopting %s…\n", candidate.Worktree.BranchName())
		if err := adoptAndReport(application, app.AdoptRequest{Path: candidate.Worktree.Path}); err != nil {
			fmt.Fprintf(os.Stderr, "taskdeck: stopped at %d (%s): %v\n", position, candidate.Worktree.BranchName(), err)
			if len(adopted) > 0 {
				fmt.Fprintln(os.Stderr, "adopted before that:", strings.Join(adopted, ", "))
			}
			return 1
		}
		adopted = append(adopted, candidate.Worktree.BranchName())
	}
	return 0
}

func valueOr(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

func runSync(application *app.App) int {
	result, err := application.Sync()
	if err != nil {
		return fail(err)
	}
	fmt.Printf("%d task(s) updated from their sessions\n", result.Changed)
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

func runSummarize(application *app.App, arguments []string) int {
	id, code := singleTaskID(application, "summarize", arguments)
	if code != 0 {
		return code
	}
	task, reading, err := application.Summarize(context.Background(), id)
	if err != nil {
		return fail(err)
	}
	fmt.Printf("status:     %s\nnext:       %s\nwhose move: %s\n", task.StatusLine,
		valueOr(task.NextAction, "-"), reading.WhoseMove)
	if task.WaitingOn != "" {
		fmt.Printf("waiting on: %s\n", task.WaitingOn)
	}
	if task.WakeAt != nil {
		fmt.Printf("check back: %s\n", task.WakeAt.Local().Format("01/02/06 15:04"))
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

// hereFromEnvironment says taskdeck runs in Orca: in a tab of Orca's (ORCA_PANE_KEY) or one
// taskdeck opened there (TASKDECK_HERE=orca), but never inside tmux, which copies Orca's
// variables into its windows.
func hereFromEnvironment(getenv func(string) string) string {
	inOrca := getenv(app.HereVariable) == store.SurfaceOrca || getenv("ORCA_PANE_KEY") != ""
	if inOrca && getenv("TMUX") == "" {
		return store.SurfaceOrca
	}
	return ""
}
