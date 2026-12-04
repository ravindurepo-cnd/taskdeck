// Command taskdeck is a terminal home screen for one person's open tasks.
package main

import (
	"fmt"
	"os"

	tea "github.com/charmbracelet/bubbletea"

	"taskdeck/internal/app"
	"taskdeck/internal/tui"
)

const usage = `usage:
  taskdeck                       open the home screen
  taskdeck list                  print the ranked list as plain text
`

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(arguments []string) int {
	application, err := app.Open()
	if err != nil {
		fmt.Fprintln(os.Stderr, "taskdeck:", err)
		return 1
	}
	if len(arguments) == 0 {
		return runHomeScreen(application)
	}
	switch arguments[0] {
	case "list":
		return runList(application)
	case "help", "-h", "--help":
		fmt.Print(usage)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "taskdeck: unknown command %q\n\n%s", arguments[0], usage)
		return 2
	}
}

func runHomeScreen(application *app.App) int {
	if _, err := tea.NewProgram(tui.New(application), tea.WithAltScreen()).Run(); err != nil {
		fmt.Fprintln(os.Stderr, "taskdeck:", err)
		return 1
	}
	return 0
}

func runList(application *app.App) int {
	board, err := application.LoadBoard()
	if err != nil {
		fmt.Fprintln(os.Stderr, "taskdeck:", err)
		return 1
	}
	fmt.Print(tui.FormatPlainList(board))
	return 0
}
