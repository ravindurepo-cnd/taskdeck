package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"taskdeck/internal/app"
)

// runOrca handles taskdeck orca setup (adds the taskdeck folder to Orca's left bar) and taskdeck
// orca home (prints the home tab's terminal handle, opening the tab when needed).
func runOrca(application *app.App, arguments []string) int {
	if len(arguments) == 0 {
		return failUsage("orca needs setup or home")
	}
	ctx := context.Background()
	switch arguments[0] {
	case "setup":
		if err := application.OrcaSetup(ctx); err != nil {
			return fail(err)
		}
		fmt.Println("taskdeck is in Orca's left bar; press ⌘⇧H in Orca for the home")
		return 0
	case "home":
		handle, err := application.OrcaHome(ctx)
		if err != nil {
			return fail(err)
		}
		return printJSON(map[string]string{"terminal": handle})
	}
	return failUsage("orca needs setup or home")
}

func printJSON(value any) int {
	if err := json.NewEncoder(os.Stdout).Encode(value); err != nil {
		return fail(err)
	}
	return 0
}
