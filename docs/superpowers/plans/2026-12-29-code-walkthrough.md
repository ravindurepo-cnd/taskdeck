# Code walkthrough in Neovim — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** From taskdeck (or `taskdeck walk` in any terminal), open LazyVim on a chat's folder with a walkthrough: diff or normal mode, section by section, a chat panel (side, float or hidden) with a read-only helper that explains in short sentences, points at lines and answers questions.

**Architecture:** taskdeck (Go) records a git snapshot after every agent turn, says what a folder's walkthrough ranges are (`taskdeck walk --info --json`), launches Neovim (`taskdeck walk`), and serves the helper's pointing tools over MCP (`taskdeck walk-tools`, which calls into Neovim with `nvim --server … --remote-expr`). A Lua plugin, embedded in the taskdeck binary and written to `~/.taskdeck/nvim/taskdeck-walk` on launch, draws the walkthrough and runs one streaming `claude -p` helper per walkthrough.

**Tech Stack:** Go 1.24 (taskdeck); Lua for Neovim 0.12 (no plugin dependencies); tests with `go test` and `nvim --clean -l` scripts; Claude Code 2.1.358 `-p` stream-json.

**Spec:** `docs/superpowers/specs/2026-12-29-code-walkthrough-in-neovim-design.md`

## Global Constraints

- Full-word names (Go and Lua); comments only above declarations, never inside function bodies.
- User-visible text short and plain; dates MM/DD/YY, numbers with commas, percentages to one decimal.
- The helper never changes files: allowed tools are exactly `Read`, `Grep`, `Glob`, `Bash(git log:*)`, `Bash(git diff:*)`, `Bash(git show:*)`, `mcp__walk__walk_show`, `mcp__walk__walk_goto`, `mcp__walk__walk_read`, with `--permission-mode dontAsk`.
- The owner's Neovim config and the claude-dap bridge are never changed; the walkthrough's Neovim loads `claude-dap` as a no-op (`package.preload`).
- No new Go dependencies; no Neovim plugin dependencies.
- Commit messages carry no Co-Authored-By or Claude-Session trailers.
- Checks: `go test ./...`, `gofmt -l .` empty, `nvim --clean -l nvim-plugin/test/run.lua` passes.

## Fixed choices (the spec left these to the builder)

- Keys in the walkthrough tab's code windows: `<Tab>` next section, `<S-Tab>` previous, `\l` line by line on/off, `\a` ask, `\b` back, `\m` diff or normal, `\f` side or float, `\h` hide or show the chat, `\q` close. In the chat input: `<CR>` sends, `<Esc>` returns to the code. All listed in the chat panel's footer; the panel's top bar has clickable `[⇄ Float]` (or `[⇄ Side]`), `[Diff│Normal]`, `[‹ Prev]`, `[Next ›]`, `[Hide]`.
- Hunks in the same file closer than 8 lines merge into one section; files whose path contains `_test.`, `.test.`, `/test/` or `/tests/` come after the others.
- Side panel width: 38% of the columns, at least 40; float: anchored top right, 38% wide, 70% tall.
- Layout and last mode are remembered in `stdpath("state")/taskdeck-walk.json`.
- Snapshots that equal the newest one are not recorded again.

## Review Focus

1. The helper process fails to start or dies (no `claude`, not logged in) → the chat panel says so in one line with the key to start it again; the walkthrough itself (sections, diff, keys) keeps working. (Task 5: `reports a helper that cannot start`.)
2. A folder with no changes in the chosen range → "No changes in this range" and the picker, never an empty diff tab. (Task 6: `an empty range goes back to the picker`.)
3. A path with spaces or quotes, or a note with quotes, in a helper tool call → the right lines are shown, nothing breaks. (Task 3: `TestWalkToolsQuoteEverything`; Task 5: `tools take paths with spaces and quotes`.)
4. The person edits the "after" file during a walkthrough → sections keep working; the helper reads current lines through `walk_read`. (Task 6: `editing the after file keeps the sections usable`.)
5. A big repository where `git add -A` takes seconds → snapshots never slow the home screen. (Task 1: `TestSnapshotsRunInTheBackground`.)

---

### Task 1: Turn snapshots and the task's base branch

**Files:** Create `internal/app/snapshots.go`, `internal/app/snapshots_test.go`. Modify `internal/store/chats.go` (Chat gains `Snapshots []Snapshot \`json:"snapshots,omitempty"\``; `type Snapshot struct { At time.Time \`json:"at"\`; Commit string \`json:"commit"\` }`), `internal/store/task.go` (Task gains `Base string \`json:"base,omitempty"\``), `internal/app/code.go` (record the base used at creation), `internal/app/chatsync.go` (after the lock, snapshot each finished turn in the background).

**Interfaces — produces:**
- `func (app *App) recordSnapshot(ctx context.Context, taskID string, chat store.Chat) error`: in `chat.Directory`, with a temporary index (`GIT_INDEX_FILE`), runs `git read-tree HEAD`, `git add -A`, `git write-tree`, `git commit-tree <tree> -p HEAD -m "taskdeck snapshot"`; skips when the tree equals the newest snapshot's tree; `git update-ref refs/taskdeck/snapshots/<task>/<chat>/<unix nanoseconds> <commit>`; appends {At, Commit} to the chat (changeChat) and keeps the newest 20, deleting older refs (`git update-ref -d`).
- `func (app *App) snapshotInBackground(turns []ChatTurn)` and `func (app *App) WaitForSnapshots()`.

- [ ] **Step 1: Failing tests** (real git in `t.TempDir()` repos, fake runner passes `git` through to the real one): `TestSnapshotRecordsTheFolderWithoutTouchingIt` (an untracked file and an edit are in the snapshot's tree; `git status --porcelain` and the real index are unchanged), `TestSnapshotSkipsAnUnchangedFolder`, `TestSnapshotsKeepTheNewestTwenty` (21 snapshots → 20 refs and 20 records), `TestSnapshotsRunInTheBackground` (a sync with a finished turn returns before a slow `git add` finishes; `WaitForSnapshots` then sees the record), `TestNewTaskRecordsItsBase` (`Add` with `Base: "main"` → task.Base "main").
- [ ] **Step 2:** `go test ./internal/app/ -run 'Snapshot|RecordsItsBase'` → FAIL (undefined).
- [ ] **Step 3:** Implement. Git calls go through `app.Runner` (a `git` helper that sets `GIT_INDEX_FILE` via `runner.Command.Env`; add `Env []string` to `runner.Command` if missing).
- [ ] **Step 4:** `go test ./...` → ok. **Step 5:** Commit "Save a snapshot of a chat's folder each time its agent finishes a turn".

### Task 2: `taskdeck walk --info` and `taskdeck walk`

**Files:** Create `internal/app/walk.go`, `internal/app/walk_test.go`, `internal/app/walkplugin.go` (embed), `commands_walk.go`, `commands_walk_test.go`. Modify `main.go` (verbs `walk`, `walk-tools`; usage).

**Interfaces — produces:**
- `type WalkInfo struct { TaskID, ChatID, Title, Folder, Head, TicketFrom, LastTurnFrom, CommitFrom string; TurnSnapshots int }` (JSON camelCase). `func (app *App) WalkInfo(ctx context.Context, caller Caller) (WalkInfo, error)`: `TicketFrom` = `git merge-base HEAD <base>` (task.Base, else `resolveBase`); `LastTurnFrom` = the second-newest snapshot's commit, "" with fewer than two; `CommitFrom` = `HEAD`.
- `func (app *App) WalkCommand(caller Caller, mode string) (directory string, command []string, err error)`: `nvim --cmd "set rtp^=<plugin dir>" --cmd "lua package.preload['claude-dap'] = function() return { setup = function() end } end" -c "TaskdeckWalk <mode>"` (mode "" → no mode), run in the chat's folder, with environment `TASKDECK_WALK_TASK`, `TASKDECK_WALK_CHAT`, `TASKDECK_WALK_TASKDECK` (this binary, `os.Executable`), `TASKDECK_WALK_CLAUDE` (`app.claudePath()`).
- `func InstallWalkPlugin(taskdeckHome string) (string, error)`: writes the embedded `nvim-plugin/` files to `<home>/nvim/taskdeck-walk/` (only files that differ) and returns that folder.
- CLI: `taskdeck walk [--task <id>] [--chat <id>] [--mode last|ticket|commit|flow] [--info --json]`: `--info --json` prints `WalkInfo`; otherwise installs the plugin and replaces itself with Neovim (`syscall.Exec`) in the chat's folder. Modes outside the four → usage error "--mode takes last, ticket, commit or flow".

- [ ] **Step 1: Failing tests:** `TestWalkInfoNamesTheThreeRanges` (real git repo: base branch `main`, two snapshots → TicketFrom = merge-base, LastTurnFrom = older snapshot, CommitFrom = HEAD), `TestWalkInfoWithOneSnapshotHasNoLastTurn`, `TestWalkCommandKeepsTheDebugBridgeOut` (command contains the `package.preload['claude-dap']` `--cmd` and `TaskdeckWalk ticket`), `TestInstallWalkPluginWritesTheFiles`, `TestParseWalkModes` (main package).
- [ ] **Step 2–4:** RED, implement, `go test ./...` ok. **Step 5:** Commit "Add taskdeck walk: the ranges for a folder, and Neovim opened on them".

### Task 3: `taskdeck walk-tools` — the helper's pointing tools (MCP over stdio)

**Files:** Create `internal/walktools/server.go`, `internal/walktools/server_test.go`. Modify `main.go` (`walk-tools --socket <path>`).

**Interfaces — produces:** `func Serve(ctx context.Context, input io.Reader, output io.Writer, call func(ctx context.Context, tool string, arguments json.RawMessage) (string, error)) error` — JSON-RPC 2.0 lines: `initialize` (echo the client's `protocolVersion`, `capabilities: {tools: {}}`, `serverInfo {name: "walk"}`), `notifications/initialized` (no reply), `tools/list` (the three tools with JSON schemas: `walk_show {side: before|after|file, path?, start_line, end_line?, note?}`, `walk_goto {path, line}`, `walk_read {side, path?, start_line?, end_line?}`), `tools/call` → `{content: [{type: "text", text}], isError}`; unknown methods → error −32601. `func NeovimCaller(runner runner.Runner, socket string) func(...)` runs `nvim --server <socket> --remote-expr "luaeval('require(\"taskdeck-walk.tools\").call(_A)', '<json>')"` with the JSON as a Vim string literal (single quotes doubled).

- [ ] **Step 1: Failing tests:** `TestWalkToolsHandshake` (initialize then tools/list → three tools), `TestWalkToolsCallReachesNeovim` (fake runner sees `nvim --server /s --remote-expr …walk_show…` and the reply text is Neovim's answer), `TestWalkToolsQuoteEverything` (a path `it's a "file".go` and a note with quotes arrive intact: decode the `_A` literal back and compare), `TestWalkToolsErrorsAreToolErrors` (nvim fails → `isError: true` with the message).
- [ ] **Step 2–4:** RED, implement, `go test ./...` ok. **Step 5:** Commit "Add taskdeck walk-tools: the helper's pointing tools over MCP".

### Task 4: Plugin core (pure Lua): sections, tours, stream events

**Files:** Create `nvim-plugin/lua/taskdeck-walk/sections.lua`, `tour.lua`, `stream.lua`, `nvim-plugin/test/run.lua` (a tiny runner: loads every `test/*_spec.lua`, each returns `{ ["name"] = function() ... end }`, uses `assert`; prints pass/fail counts; exits 1 on failure), `test/sections_spec.lua`, `test/tour_spec.lua`, `test/stream_spec.lua`.

**Interfaces — produces:**
- `sections.from_diff(diff_text: string, merge_distance: integer) -> Section[]` with `Section = { path, old_start, old_count, new_start, new_count, kind = "change"|"added"|"deleted" }`, test files last.
- `tour.validate(stops: table, file_exists: fun(path): boolean, line_count: fun(path): integer) -> Stop[]` (drops bad stops, caps at 12).
- `stream.new(handlers) -> { feed(chunk: string) }`: splits lines, decodes JSON, calls `handlers.text(delta)` for `stream_event`/`content_block_delta`/`text_delta`, `handlers.tool(name, input)` for `assistant` messages' `tool_use`, `handlers.done(result_event)` for `result`, `handlers.session(id)` for `system/init`; ignores everything else and undecodable lines.

- [ ] **Step 1: Failing specs:** `merges nearby hunks`, `keeps far hunks apart`, `puts test files last`, `added and deleted files are one section each`, `tour drops missing files and lines out of range`, `tour keeps at most 12 stops`, `stream passes text deltas in order`, `stream reports tool uses`, `stream reports the end of a turn`, `stream survives split lines and junk`.
- [ ] **Step 2:** `nvim --clean -l nvim-plugin/test/run.lua` → FAIL. **Step 3–4:** implement; pass. **Step 5:** Commit "Add the walkthrough's sections, tours and Claude stream reading".

### Task 5: The helper adapter and the tools' Neovim side

**Files:** Create `nvim-plugin/lua/taskdeck-walk/helper.lua`, `nvim-plugin/lua/taskdeck-walk/tools.lua`, `nvim-plugin/lua/taskdeck-walk/instructions.lua` (the appended system prompt), `nvim-plugin/test/fake-claude.sh` (answers each stream-json user line with two text deltas and a `result`; with `FAKE_CLAUDE_FAIL=1` exits at once with an error on stderr), `test/helper_spec.lua`, `test/tools_spec.lua`.

**Interfaces — produces:**
- `helper.start({ claude, taskdeck, folder, socket, session_id, resume }, handlers) -> Helper` with `send(text)`, `stop()`, `alive()`. Starts `claude -p --input-format stream-json --output-format stream-json --verbose --include-partial-messages (--session-id <id> | --resume <id>) --strict-mcp-config --mcp-config <json naming {walk: {command: taskdeck, args: ["walk-tools", "--socket", socket]}}> --allowedTools <the constraint list> --permission-mode dontAsk --append-system-prompt <instructions> --add-dir <folder>` with `cwd` = `stdpath("state")/taskdeck-walk/<session_id>` (created); `handlers.failed(message)` when it cannot start or exits with an error (message: "The helper stopped: <last stderr line>. Press \a to start it again.").
- `tools.call(json_string) -> json_string` for `walk_show`, `walk_goto`, `walk_read`, acting on the walkthrough in `require("taskdeck-walk.state")` (Task 6): `before`/`after` map to the diff buffers; `file` opens `path` in the walkthrough tab's main code window (pushing the place onto the back stack); highlights use extmarks in namespace `taskdeck_walk` with the note as virtual text; `walk_read` returns numbered lines.
- `instructions.text`: the spec 6.4 instructions, naming the three tools.

- [ ] **Step 1: Failing specs:** `the helper streams the fake answer`, `reports a helper that cannot start` (missing program and `FAKE_CLAUDE_FAIL=1`), `the command allows only reading tools` (inspect the built argument list), `tools highlight the after side`, `tools highlight the before side`, `tools take paths with spaces and quotes`, `walk_read returns numbered lines`.
- [ ] **Step 2–4:** RED, implement, pass. **Step 5:** Commit "Add the walkthrough helper and the Neovim side of its tools".

### Task 6: The walkthrough UI

**Files:** Create `nvim-plugin/plugin/taskdeck-walk.lua` (`:TaskdeckWalk [mode]`), `nvim-plugin/lua/taskdeck-walk/init.lua` (open, picker, navigation, mode switch), `state.lua`, `layout.lua` (side/float/hide, winbar buttons, footer, input), `diff.lua`, `test/ui_spec.lua` (headless: a real git repo in a temp folder, the fake helper).

**Interfaces — consumes:** Tasks 4–5; `taskdeck walk --info --json` (path from `TASKDECK_WALK_TASKDECK`, task/chat from the `TASKDECK_WALK_*` variables, else the current folder).

- [ ] **Step 1: Failing specs:** `opens the picker and a range` (tab with before, after and chat windows; footer lists the keys), `next and previous move between sections and ask the helper`, `line by line moves one changed line`, `an empty range goes back to the picker`, `the chat starts beside the code and never covers it` (no window overlaps the code windows), `float and side keep the conversation`, `hide and show keep the conversation`, `diff or normal keeps the place`, `back returns after a jump`, `editing the after file keeps the sections usable`, `the last layout is remembered`, `closing stops the helper and leaves the files alone`.
- [ ] **Step 2–4:** RED, implement, pass. **Step 5:** Commit "Add the walkthrough view: diff and normal modes, the chat panel and its keys".

### Task 7: Open it from taskdeck, check it live, document it

**Files:** Modify `internal/tui/model.go`, `internal/tui/view.go` (key `w` on a code task or chat row; button "⌕ Walk through"), `internal/rpc/rpc.go`, `internal/rpc/engine.go` (`walk.open {task, chat?}`), `internal/app/walk.go` (`OpenWalk(ctx, taskID, chatID)`: a tmux window when `Here` is tmux, an Orca terminal (through `orcaHomeFor` and `orca.InFolder`) when Orca, running `taskdeck walk --task <id> --chat <id>`), `orca-plugin/src/keys.ts`, `orca-plugin/src/view.ts` (key `w`, button), `internal/app/maintenance.go` (doctor: Neovim missing → "note  install Neovim to use walkthroughs"), `README.md`.

- [ ] **Step 1: Failing tests:** `TestWOpensAWalkthroughWindow` (tui: key `w` → tmux new-window running `taskdeck walk --task <id> --chat <id>`), `TestOpenWalkInOrca` (app: Here orca → `orca terminal create` with that command), rpc `TestWalkOpenReachesTheEngine`, plugin `w opens a walkthrough` (keys.test.ts), `TestDoctorAsksForNeovim`.
- [ ] **Step 2–4:** RED, implement, `go test ./...`, `orca plugin test orca-plugin`, `nvim --clean -l nvim-plugin/test/run.lua` all pass.
- [ ] **Step 5: Live check:** in a scratch git repo with two commits and an edit, run `taskdeck walk --mode commit` inside a tmux session created for the check; with `tmux send-keys` press `<Tab>` and ask one question (model: the owner's default); read the screen with `tmux capture-pane`: the diff shows, the helper answers in short sentences, a highlight appears. Kill the check's tmux session and remove the scratch repo.
- [ ] **Step 6:** README "Walk through the changes"; install the new taskdeck to `~/.local/bin` and restart only the home window. Commit "Open walkthroughs from taskdeck and the Orca panel, and document them".
