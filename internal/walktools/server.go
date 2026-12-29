// Package walktools serves a walkthrough helper's pointing tools over MCP (JSON-RPC 2.0 lines on
// stdin and stdout): walk_show, walk_goto and walk_read, each answered by the walkthrough's
// Neovim.
package walktools

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"strings"

	"taskdeck/internal/runner"
)

// Call runs one tool with its arguments and returns the text to show the helper.
type Call func(ctx context.Context, tool string, arguments json.RawMessage) (string, error)

type request struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

// tools are the walkthrough's tools as tools/list describes them.
var tools = []map[string]any{
	{
		"name": "walk_show",
		"description": "Highlight lines the person should look at, with an optional short note. side is before or after " +
			"(the two sides of the diff) or file (any other file, by path; it opens in the walkthrough). The highlight " +
			"stays until you show something else or the person moves on.",
		"inputSchema": schema(map[string]any{
			"side":       map[string]any{"type": "string", "enum": []string{"before", "after", "file"}},
			"path":       map[string]any{"type": "string", "description": "Needed when side is file."},
			"start_line": map[string]any{"type": "integer"},
			"end_line":   map[string]any{"type": "integer", "description": "Defaults to start_line."},
			"note":       map[string]any{"type": "string", "description": "A few words shown beside the lines."},
		}, "side", "start_line"),
	},
	{
		"name": "walk_goto",
		"description": "Open a file at a line in the walkthrough, for example where a function is called from. The person " +
			"can go back to where they were.",
		"inputSchema": schema(map[string]any{
			"path": map[string]any{"type": "string"},
			"line": map[string]any{"type": "integer"},
		}, "path", "line"),
	},
	{
		"name": "walk_read",
		"description": "Read numbered lines as the walkthrough shows them: before or after side of the diff, or a file " +
			"by path. Use it before pointing at line numbers.",
		"inputSchema": schema(map[string]any{
			"side":       map[string]any{"type": "string", "enum": []string{"before", "after", "file"}},
			"path":       map[string]any{"type": "string"},
			"start_line": map[string]any{"type": "integer"},
			"end_line":   map[string]any{"type": "integer"},
		}, "side"),
	},
	{
		"name": "walk_git",
		"description": "Read the repository's history: git log, diff or show with the given arguments (for example " +
			"[\"-5\", \"--oneline\", \"--\", \"app/move.go\"]). Nothing that writes is allowed.",
		"inputSchema": schema(map[string]any{
			"command":   map[string]any{"type": "string", "enum": []string{"log", "diff", "show"}},
			"arguments": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		}, "command"),
	},
}

func schema(properties map[string]any, required ...string) map[string]any {
	return map[string]any{"type": "object", "properties": properties, "required": required}
}

// Serve answers MCP requests from input until it ends; call runs the tools.
func Serve(ctx context.Context, input io.Reader, output io.Writer, call Call) error {
	lines := bufio.NewScanner(input)
	lines.Buffer(make([]byte, 64*1024), 4*1024*1024)
	encoder := json.NewEncoder(output)
	for lines.Scan() {
		var incoming request
		if json.Unmarshal(lines.Bytes(), &incoming) != nil || len(incoming.ID) == 0 || string(incoming.ID) == "null" {
			continue
		}
		reply := map[string]any{"jsonrpc": "2.0", "id": incoming.ID}
		switch incoming.Method {
		case "initialize":
			var params struct {
				ProtocolVersion string `json:"protocolVersion"`
			}
			_ = json.Unmarshal(incoming.Params, &params)
			reply["result"] = map[string]any{"protocolVersion": params.ProtocolVersion,
				"capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]any{"name": "walk", "version": "1"}}
		case "ping":
			reply["result"] = map[string]any{}
		case "tools/list":
			reply["result"] = map[string]any{"tools": tools}
		case "tools/call":
			var params struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			_ = json.Unmarshal(incoming.Params, &params)
			text, err := call(ctx, params.Name, params.Arguments)
			if err != nil {
				text = err.Error()
			}
			reply["result"] = map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "isError": err != nil}
		default:
			reply["error"] = map[string]any{"code": -32601, "message": "method not found: " + incoming.Method}
		}
		if err := encoder.Encode(reply); err != nil {
			return err
		}
	}
	return lines.Err()
}

// neovimAnswer is what the plugin's tools.call returns.
type neovimAnswer struct {
	Text    string `json:"text"`
	IsError bool   `json:"isError"`
}

// toolError is a tool's own failure, reported to the helper as an error result.
type toolError string

func (err toolError) Error() string { return string(err) }

// NeovimCaller runs each tool in the Neovim listening on socket, through the walkthrough
// plugin's tools.call, passing the call as JSON in a Vim string literal.
func NeovimCaller(commands runner.Runner, socket string) Call {
	return func(ctx context.Context, tool string, arguments json.RawMessage) (string, error) {
		if len(arguments) == 0 {
			arguments = json.RawMessage("{}")
		}
		payload, err := json.Marshal(map[string]any{"tool": tool, "arguments": arguments})
		if err != nil {
			return "", err
		}
		expression := `luaeval('require("taskdeck-walk.tools").call(_A)', '` + strings.ReplaceAll(string(payload), "'", "''") + `')`
		output, err := commands.Run(ctx, runner.Command{Name: "nvim", Arguments: []string{"--server", socket, "--remote-expr", expression}})
		if err != nil {
			return "", err
		}
		var answer neovimAnswer
		if json.Unmarshal([]byte(strings.TrimSpace(output)), &answer) != nil {
			return strings.TrimSpace(output), nil
		}
		if answer.IsError {
			return "", toolError(answer.Text)
		}
		return answer.Text, nil
	}
}

// gitOutputLimit is the most of git's output given to the helper.
const gitOutputLimit = 100 * 1024

// gitCommands are the git commands walk_git runs.
var gitCommands = map[string]bool{"log": true, "diff": true, "show": true}

// gitWritingOptions are options of log, diff and show that write files or run other programs.
var gitWritingOptions = []string{"--output", "--ext-diff", "--textconv"}

// Tools sends walk_git to git and every other tool to neovim.
func Tools(git, neovim Call) Call {
	return func(ctx context.Context, tool string, arguments json.RawMessage) (string, error) {
		if tool == "walk_git" {
			return git(ctx, tool, arguments)
		}
		return neovim(ctx, tool, arguments)
	}
}

// GitCaller runs walk_git: git log, diff or show in folder, without a pager, external diff tools
// or text conversion, refusing options that write files.
func GitCaller(commands runner.Runner, folder string) Call {
	return func(ctx context.Context, _ string, arguments json.RawMessage) (string, error) {
		var request struct {
			Command   string   `json:"command"`
			Arguments []string `json:"arguments"`
		}
		if err := json.Unmarshal(arguments, &request); err != nil {
			return "", toolError("walk_git needs a command and a list of arguments")
		}
		if !gitCommands[request.Command] {
			return "", toolError("walk_git runs only log, diff and show")
		}
		for _, argument := range request.Arguments {
			for _, option := range gitWritingOptions {
				if strings.HasPrefix(argument, option) {
					return "", toolError("walk_git does not take " + option)
				}
			}
		}
		command := append([]string{"-C", folder, "--no-pager", "-c", "core.quotePath=false", request.Command,
			"--no-ext-diff", "--no-textconv"}, request.Arguments...)
		output, err := commands.Run(ctx, runner.Command{Name: "git", Arguments: command})
		if err != nil {
			return "", err
		}
		if len(output) > gitOutputLimit {
			output = output[:gitOutputLimit] + "\n(cut here: ask for less)"
		}
		return output, nil
	}
}
