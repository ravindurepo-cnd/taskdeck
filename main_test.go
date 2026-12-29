package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"taskdeck/internal/app"
	"testing"
)

func TestParseCommandLine(t *testing.T) {
	line, err := parseCommandLine(
		[]string{"Fix retries", "--next", "read logs", "code", "--due=tomorrow", "--wait"},
		[]string{"next", "due"}, []string{"wait"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(line.positionals, "|") != "Fix retries|code" || line.values["next"] != "read logs" ||
		line.values["due"] != "tomorrow" || !line.switches["wait"] {
		t.Errorf("line = %+v", line)
	}
	if _, err := parseCommandLine([]string{"--bogus"}, nil, nil); err == nil {
		t.Error("unknown flag accepted")
	}
	if _, err := parseCommandLine([]string{"--next"}, []string{"next"}, nil); err == nil {
		t.Error("flag without value accepted")
	}
}

func TestParseChatNewReadsTheBriefFromStdin(t *testing.T) {
	parsed, err := parseChatNew([]string{"--name", "api fix", "--brief", "-"}, strings.NewReader("Goal: x\n"))
	if err != nil || parsed.Name != "api fix" || parsed.Brief != "Goal: x" || parsed.SameWorktree {
		t.Errorf("parsed = %+v, err = %v", parsed, err)
	}
	same, _ := parseChatNew([]string{"--name", "r", "--same-worktree", "--brief", "-"}, strings.NewReader("b"))
	if !same.SameWorktree {
		t.Errorf("--same-worktree not read: %+v", same)
	}
}

func TestParseChatNewReadsTheBriefFromAFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "brief.md")
	_ = os.WriteFile(path, []byte("Goal: from a file\n"), 0o644)
	parsed, err := parseChatNew([]string{"--name", "x", "--brief", path}, strings.NewReader(""))
	if err != nil || parsed.Brief != "Goal: from a file" {
		t.Errorf("parsed = %+v, err = %v", parsed, err)
	}
}

func TestParseChatNewNeedsAName(t *testing.T) {
	if _, err := parseChatNew([]string{"--brief", "-"}, strings.NewReader("b")); err == nil || !strings.Contains(err.Error(), "--name") {
		t.Errorf("err = %v", err)
	}
}

func TestParseTaskNewPassesBase(t *testing.T) {
	request, err := parseTaskNew([]string{"--title", "Backfill", "--ticket", "PSUP-3200", "--base", "main", "--brief", "-"},
		strings.NewReader("Goal: backfill"))
	if err != nil || request.Base != "main" || request.Kind != "code" || request.TicketKey != "PSUP-3200" ||
		request.Brief != "Goal: backfill" || request.Title != "Backfill" {
		t.Errorf("request = %+v, err = %v", request, err)
	}
}

func TestParseHandoffBriefIsOptional(t *testing.T) {
	taskID, brief, err := parseHandoff([]string{"--task", "2026"}, strings.NewReader("ignored"))
	if err != nil || taskID != "2026" || brief != "" {
		t.Errorf("taskID = %q, brief = %q, err = %v", taskID, brief, err)
	}
}

func TestParseUpdateWithOnlyWordsHasNoID(t *testing.T) {
	id, text := updateTarget([]string{"shipped it"})
	if id != "" || text != "shipped it" {
		t.Errorf("id = %q, text = %q", id, text)
	}
	id, text = updateTarget([]string{"2026", "shipped it"})
	if id != "2026" || text != "shipped it" {
		t.Errorf("id = %q, text = %q", id, text)
	}
}

func TestParseRpcSurface(t *testing.T) {
	if surface, err := parseRpc([]string{"--surface", "orca"}); err != nil || surface != "orca" {
		t.Errorf("surface = %q, err = %v", surface, err)
	}
	if surface, err := parseRpc(nil); err != nil || surface != "" {
		t.Errorf("surface = %q, err = %v", surface, err)
	}
	if _, err := parseRpc([]string{"--surface", "x"}); err == nil || err.Error() != "--surface takes orca" {
		t.Errorf("err = %v", err)
	}
}

func TestParseWalkModes(t *testing.T) {
	parsed, err := parseWalk([]string{"--mode", "ticket", "--task", "2026"})
	if err != nil || parsed.Mode != "ticket" || parsed.TaskID != "2026" || parsed.Info {
		t.Errorf("parsed = %+v, err = %v", parsed, err)
	}
	if info, err := parseWalk([]string{"--info", "--json"}); err != nil || !info.Info {
		t.Errorf("info = %+v, err = %v", info, err)
	}
	if _, err := parseWalk([]string{"--mode", "x"}); err == nil || err.Error() != "--mode takes last, ticket, commit or flow" {
		t.Errorf("err = %v", err)
	}
}

func TestWalkInfoPrintsOnlyJSON(t *testing.T) {
	var output strings.Builder
	if err := writeWalkInfo(&output, app.WalkInfo{TaskID: "t1", Folder: "/w"}); err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(output.String()), &decoded); err != nil || decoded["taskId"] != "t1" {
		t.Errorf("output %q: %v", output.String(), err)
	}
}
