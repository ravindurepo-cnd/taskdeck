package walktools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"taskdeck/internal/runner"
	"taskdeck/internal/runner/runnertest"
)

// exchange sends lines to Serve and returns the replies by id.
func exchange(t *testing.T, call Call, lines ...string) map[string]map[string]any {
	t.Helper()
	var output bytes.Buffer
	if err := Serve(context.Background(), strings.NewReader(strings.Join(lines, "\n")+"\n"), &output, call); err != nil {
		t.Fatal(err)
	}
	replies := map[string]map[string]any{}
	for _, line := range strings.Split(strings.TrimSpace(output.String()), "\n") {
		var reply map[string]any
		if err := json.Unmarshal([]byte(line), &reply); err != nil {
			t.Fatalf("reply %q: %v", line, err)
		}
		replies[string(mustJSON(reply["id"]))] = reply
	}
	return replies
}

func mustJSON(value any) []byte {
	data, _ := json.Marshal(value)
	return data
}

func TestWalkToolsHandshake(t *testing.T) {
	replies := exchange(t, nil,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"claude-code"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	initialized := replies["1"]["result"].(map[string]any)
	if initialized["protocolVersion"] != "2025-06-18" || initialized["capabilities"].(map[string]any)["tools"] == nil {
		t.Errorf("initialize = %+v", initialized)
	}
	var names []string
	for _, tool := range replies["2"]["result"].(map[string]any)["tools"].([]any) {
		names = append(names, tool.(map[string]any)["name"].(string))
	}
	if strings.Join(names, " ") != "walk_show walk_goto walk_read walk_git" {
		t.Errorf("tools = %v", names)
	}
	if len(replies) != 2 {
		t.Errorf("a notification was answered: %v", replies)
	}
}

func TestWalkToolsCallReachesNeovim(t *testing.T) {
	fake := &runnertest.Fake{Respond: func(runner.Command) (string, error) {
		return `{"text":"Showing lines 22-40.","isError":false}`, nil
	}}
	replies := exchange(t, NeovimCaller(fake, "/s"),
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"walk_show","arguments":{"side":"after","start_line":22,"end_line":40}}}`)
	result := replies["7"]["result"].(map[string]any)
	if text := result["content"].([]any)[0].(map[string]any)["text"]; text != "Showing lines 22-40." || result["isError"] != false {
		t.Errorf("result = %+v", result)
	}
	command := fake.Commands()[0]
	if command.Name != "nvim" || command.Arguments[0] != "--server" || command.Arguments[1] != "/s" || command.Arguments[2] != "--remote-expr" ||
		!strings.Contains(command.Arguments[3], `require("taskdeck-walk.tools").call(_A)`) {
		t.Errorf("command = %+v", command)
	}
}

func TestWalkToolsQuoteEverything(t *testing.T) {
	fake := &runnertest.Fake{Respond: func(runner.Command) (string, error) { return `{"text":"ok"}`, nil }}
	exchange(t, NeovimCaller(fake, "/s"),
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"walk_show","arguments":{"side":"file","path":"/w/it's a \"file\".go","start_line":3,"note":"don't \\ panic"}}}`)
	expression := fake.Commands()[0].Arguments[3]
	start := strings.Index(expression, ", '") + 3
	literal := strings.ReplaceAll(expression[start:len(expression)-2], "''", "'")
	var payload struct {
		Tool      string         `json:"tool"`
		Arguments map[string]any `json:"arguments"`
	}
	if err := json.Unmarshal([]byte(literal), &payload); err != nil {
		t.Fatalf("literal %q: %v", literal, err)
	}
	if payload.Tool != "walk_show" || payload.Arguments["path"] != `/w/it's a "file".go` || payload.Arguments["note"] != `don't \ panic` {
		t.Errorf("payload = %+v", payload)
	}
}

func TestWalkToolsErrorsAreToolErrors(t *testing.T) {
	fake := &runnertest.Fake{Respond: func(runner.Command) (string, error) { return "", errors.New("no walkthrough is open") }}
	replies := exchange(t, NeovimCaller(fake, "/s"),
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"walk_goto","arguments":{"path":"/x","line":1}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"nope"}`)
	result := replies["3"]["result"].(map[string]any)
	if result["isError"] != true || !strings.Contains(result["content"].([]any)[0].(map[string]any)["text"].(string), "no walkthrough is open") {
		t.Errorf("result = %+v", result)
	}
	if replies["4"]["error"].(map[string]any)["code"] != float64(-32601) {
		t.Errorf("unknown method = %+v", replies["4"])
	}
}

func TestWalkGitRefusesWritingOptions(t *testing.T) {
	fake := &runnertest.Fake{}
	call := Tools(GitCaller(fake, "/repo"), nil)
	for _, arguments := range []string{
		`{"command":"diff","arguments":["--output=src/main.go","HEAD~1"]}`,
		`{"command":"log","arguments":["--ext-diff"]}`,
		`{"command":"push","arguments":[]}`,
	} {
		if _, err := call(context.Background(), "walk_git", json.RawMessage(arguments)); err == nil {
			t.Errorf("%s ran", arguments)
		}
	}
	if len(fake.Commands()) != 0 {
		t.Errorf("git ran: %v", fake.CommandLines())
	}
}

func TestWalkGitRunsReadOnlyGit(t *testing.T) {
	fake := &runnertest.Fake{Respond: func(runner.Command) (string, error) { return "abc123 Track 860\n", nil }}
	neovimCalls := 0
	call := Tools(GitCaller(fake, "/repo"), func(context.Context, string, json.RawMessage) (string, error) {
		neovimCalls++
		return "shown", nil
	})
	text, err := call(context.Background(), "walk_git", json.RawMessage(`{"command":"log","arguments":["-5","--oneline"]}`))
	if err != nil || text != "abc123 Track 860\n" {
		t.Errorf("text = %q, err = %v", text, err)
	}
	if line := fake.CommandLines()[0]; line != "git -C /repo --no-pager -c core.quotePath=false log --no-ext-diff --no-textconv -5 --oneline" {
		t.Errorf("command = %q", line)
	}
	if shown, _ := call(context.Background(), "walk_show", json.RawMessage(`{}`)); shown != "shown" || neovimCalls != 1 {
		t.Errorf("walk_show did not reach Neovim")
	}
}
