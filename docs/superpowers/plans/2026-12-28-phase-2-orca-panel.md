# Phase 2: taskdeck inside Orca — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Chats open where you are (terminal or Orca), and Orca becomes the main place to use taskdeck: a taskdeck panel in Orca's sidebar with the same list, card, keys and actions as the terminal home, chats that open (and move) into Orca terminals so Orca's phone app sees them, a "N need you" status bar item, and alerts shown through Orca.

**Architecture:** The Go engine stays the only brain. An Orca plugin (`orca-plugin/`, TypeScript, no build step) has a worker that runs `taskdeck rpc --surface orca` and relays between it and an HTML panel. The engine learns to open any chat in Orca when asked (including chats in folders Orca does not list, through the enclosing Orca workspace), to move a chat out of taskdeck's tmux window into Orca, and to push alerts to the face.

**Tech Stack:** Go 1.24 (existing engine); Orca plugin API 1 (manifest format 2, `trusted-worker`, `html` panel with a `.ts` entry); Node's `node:test` and Orca's `orca/testing` through `orca plugin test`; no npm dependencies.

**Spec:** `docs/superpowers/specs/2026-12-17-chats-engine-and-orca-panel-design.md` (6.7, 6.8, 6.10; phases in 6.11). Orca facts are from Orca's own docs at v1.4.324 (`docs/reference/plugin-*.md` in stablyai/orca), read 12/28/26.

**Decisions beyond the spec (rulings, for the owner):**
1. **Chats open where you are** (the owner's call, 12/29/26). Every process knows where it runs (`App.Here`: `tmux` for the terminal home and commands, `orca` for `taskdeck rpc --surface orca`). With the setting `"surface": "here"` (the new default; the old `"auto"` reads as `"here"`), opening a chat opens it where you are; `"tmux"` or `"orca"` force one place. A chat whose agent still runs in the other place is never opened twice: taskdeck says where it runs and `m` moves it (stops it there, resumes it here, same conversation). A working chat is never moved. New chats started by an agent start where that agent runs.
2. The panel is an `html` panel, not a `components` panel: components panels cannot take custom keys (j/k, 1-9, letters), and the spec requires the terminal home's keys. Pure logic lives in separate modules tested with `node:test`.
3. A chat in a folder Orca does not list opens in a terminal of the deepest Orca workspace that contains the folder, started with `cd <folder>`.
4. Orca write-back (comment, unread dot, completed) only touches workspaces a chat owns (its folder is the workspace), never a shared enclosing one.
5. The worker starts the engine with `~/.local/bin`, `/opt/homebrew/bin` and `/usr/local/bin` in front of `PATH`, because Orca's worker environment is not a login shell.

## Global Constraints

- Orca floor `engines.orca: ">=1.4.291"` (`whenHidden: "keep"`), `pluginApi: 1`, `execution: "trusted-worker"`, `manifestVersion: 2`, no `publisher`.
- Capabilities exactly: `workspace:read`, `agent:read`, `settings:own`, `notifications:show`.
- No npm dependencies and no build step: plugin code is `.ts` with erasable syntax only (no enums, no parameter properties), imports name the `.ts` file (`./model.ts`), so `node --test` and Orca both run it.
- Full-word names everywhere (Go and TypeScript); comments only above declarations, never inside function bodies.
- User-visible text is short and plain (the owner does not read jargon); dates MM/DD/YY, numbers with commas, percentages to one decimal.
- Commit messages carry no Co-Authored-By or Claude-Session trailers.
- Go checks: `go test ./...` and `gofmt -l .` empty. Plugin checks: `orca plugin validate orca-plugin` and `orca plugin test orca-plugin`.

## Review Focus

1. The `taskdeck` program is missing or not where the setting says → the panel says "taskdeck was not found at <path>; set the taskdeck program in Orca's plugin settings", nothing hangs. (Task 4: `reports a missing taskdeck program`.)
2. The engine process exits or crashes → pending panel calls fail with a message instead of hanging, the panel shows "taskdeck stopped; starting it again…", and the worker restarts it. (Task 3: `rejects pending calls when the engine exits, then restarts it`.)
3. A chat whose agent runs in one place is opened from the other → never a second agent on the same session; taskdeck offers `m`. (Task 1: `TestTerminalNeverOpensAChatRunningInOrcaTwice`, `TestOrcaNeverOpensAChatRunningInTheTerminalTwice`.)
4. The panel is hidden and shown again (Orca closes the page) → it draws the last board at once and keeps the selected row. (Task 4: `answers the last board to a reopened panel`; Task 6: `restores the selected row after a reload`.)
5. A chat folder no Orca workspace contains → a clear message, and the chat still opens from the terminal home. (Task 2: `TestNoOrcaWorkspaceForTheFolderIsAClearError`.)

---

### Task 0: Branch and Orca version

- [ ] **Step 1:** Work on branch `phase-2-orca` in `~/Documents/taskdeck-phase-1`.
- [ ] **Step 2:** Run `/Applications/Orca.app/Contents/Resources/bin/orca --version`. Tasks 1-3, 5 and 6 do not need a new Orca. Tasks 4 and 7 need `1.4.291` or newer: when reaching Task 4 with an older Orca, stop and ask the owner to update it (Orca menu → Check for Updates); never update it yourself.
- [ ] **Step 3:** Once Orca is new enough, run `orca plugin --help` and `orca plugin open --help`, and note in the ledger how a development folder's plugin key is shown (`orca plugin list`), for Task 4's `taskdeck.open`.

### Task 1: Chats open where you are

**Files:**
- Modify: `internal/config/config.go` (`SurfaceHere = "here"`, the default; `"auto"` loads as `"here"`), `internal/app/app.go` (App gains `Here string`), `internal/app/surface.go`, `internal/app/chatflows.go`, `internal/app/code.go`, `internal/app/resume.go`, `internal/tui/model.go`, `internal/tui/view.go`, `README.md`
- Create: `internal/app/move.go`
- Test: `internal/app/here_test.go`, `internal/config/config_test.go`, `internal/tui/chats_test.go`

**Interfaces:**
- Produces:
  - `App.Here` (`store.SurfaceTmux` by default, `store.SurfaceOrca` in `taskdeck rpc --surface orca`).
  - `func (app *App) chosenSurface(ctx context.Context) Surface`: setting `tmux` → tmux; `orca` → Orca when reachable, else tmux; `here` → Orca when `app.Here` is orca and Orca is reachable, else tmux. It replaces `defaultSurface`. `surfaceProblem` also reports "Orca not reachable; using tmux" when `Here` is orca and Orca is down.
  - `func (app *App) MoveChatHere(ctx context.Context, taskID, chatID string) (ResumeResult, error)`: `chatID == ""` means the main chat. When the chat already runs where `chosenSurface` points, it opens it. Refuses `"<name>" is working; move it when it stops` when its state is working. Otherwise closes it where it runs (`Surface.Close`), then opens it on the chosen surface.
  - Messages (exact): `"<name>" is running in Orca; press m to move it here` and `"<name>" is running in taskdeck's terminal window; press m to move it here`.
- Rules: `OpenChat` opens on `chosenSurface`. When that differs from the chat's own surface (`surfaceFor(chat)`) and the chat is open there (`IsOpen`), it refuses with the message above; otherwise it opens on the chosen surface and saves `chat.Surface` as that surface. `NewChat` and a chat-created `Add` start where the caller chat runs (`surfaceFor(caller)`) when the setting is `here`, else on `chosenSurface`; a person's own `taskdeck add` and `s` use `chosenSurface`. Terminal home key `m` (chat row: that chat; task row: its main chat) calls `MoveChatHere`.

- [ ] **Step 1: Write the failing tests**

```go
func TestAutoLoadsAsHere(t *testing.T)                          // config: {"surface":"auto"} → Surface "here"; default is "here"
func TestTerminalOpensAnOrcaChatInTheTerminal(t *testing.T)     // Here tmux, Orca up, chat Surface orca, no Orca terminal for it → tmux new-window; chat saved Surface "tmux"
func TestTerminalNeverOpensAChatRunningInOrcaTwice(t *testing.T) // same, Orca lists its terminal → error `"main" is running in Orca; press m to move it here`; no new-window
func TestOrcaNeverOpensAChatRunningInTheTerminalTwice(t *testing.T) // Here orca, chat Surface tmux with a live claude window → error `... in taskdeck's terminal window; press m to move it here`
func TestSettingForcesOnePlace(t *testing.T)                    // Here orca, setting "tmux" → chosenSurface is tmux
func TestMoveStopsItThereAndResumesItHere(t *testing.T)         // Here tmux, chat in Orca with terminal term_1 (OrcaTerminal hint) → "orca terminal close --terminal term_1" before tmux new-window with "--resume <session>"
func TestMoveRefusesAWorkingChat(t *testing.T)                  // state working → `"main" is working; move it when it stops`; nothing closed
func TestAnAgentsNewChatStartsWhereTheAgentRuns(t *testing.T)   // caller chat Surface orca, Orca up, Here tmux → new chat Surface "orca"
```

TUI (`internal/tui/chats_test.go`): `TestMMovesTheChatHere` (key `3` then `m` on a chat row → `MoveChatHere` called for that chat: an Orca-surface chat ends with Surface "tmux") and the footer for a chat row lists `m move here`.

- [ ] **Step 2:** Run `go test ./internal/... -run 'AutoLoadsAsHere|TerminalOpens|TerminalNever|OrcaNever|SettingForces|MoveStops|MoveRefuses|AnAgentsNewChat|MMoves'`. Expected: FAIL (undefined `Here`, `MoveChatHere`, `SurfaceHere`).
- [ ] **Step 3:** Implement; README "where chats open" paragraph: `"surface": "here"` (default), `"tmux"`, `"orca"`, and `m`.
- [ ] **Step 4:** Run `go test ./...` and `gofmt -l .`. Expected: all ok, nothing listed.
- [ ] **Step 5:** Commit: "Open chats where you are, with a setting to force one place, and m to move a chat here".

### Task 2: Orca details for the panel: enclosing workspaces, rpc additions, alerts, Ask

**Files:**
- Modify: `internal/store/chats.go` (Chat gains `OrcaHome string \`json:"orca_home,omitempty"\``), `internal/orca/orca.go` (add `InFolder`), `internal/app/surface_orca.go`, `internal/app/writeback.go`, `internal/app/assistant.go`, `internal/rpc/rpc.go`, `internal/rpc/engine.go`, `internal/rpc/view.go`, `main.go`, `commands_chat.go`
- Test: `internal/app/orcapanel_test.go`, `internal/orca/orca_test.go`, `internal/rpc/rpc_test.go`, `main_test.go`

**Interfaces:**
- Consumes: Task 1's `Here`, `chosenSurface`, `MoveChatHere`.
- Produces:
  - `func orca.InFolder(folder string, command []string) []string` returning `["sh", "-c", "cd \"$0\" && exec \"$@\"", folder, command...]`.
  - `func (app *App) orcaHomeFor(ctx context.Context, directory string) (string, bool)`: the Orca workspace whose path equals `directory`, else the deepest one containing it (`comparablePath`), listed with `app.Orca.Worktrees` bounded by `stateSourceTimeout`.
  - Orca surface rules: opening saves `chat.OrcaHome`; a chat with `OrcaHome != Directory` starts through `orca.InFolder(chat.Directory, command)` in the `OrcaHome` workspace; terminal lookup uses `OrcaHome` (else `Directory`); the agent-kind fallback applies only when `OrcaHome` is empty or equals `Directory`. No workspace contains the folder → error `Orca has no workspace for <dir>; add the folder to Orca, or open the chat from the terminal home`.
  - `orcaDirectories` (write-back) skips chats whose `OrcaHome` differs from `Directory`.
  - `func (app *App) OpenAssistantInOrca(ctx context.Context, fresh bool) error`: runs `app.assistantCommand(fresh)` in a new Orca terminal titled `✦ Ask` of the workspace containing `app.Home` (through `orca.InFolder`), focused. No such workspace → error "Add the folder ~/.taskdeck to Orca to use Ask here".
  - rpc: `type Server struct`, `func NewServer(engine Engine, output io.Writer) *Server`, `func (server *Server) Push(method string, params any)`, `func (server *Server) Serve(ctx context.Context, input io.Reader, refreshEvery time.Duration) error`; the package-level `Serve` stays as a wrapper.
  - Engine gains `OpenTask(ctx, taskID) (string, error)` (app.Resume), `MoveChat(ctx, taskID, chatID) (string, error)` (app.MoveChatHere), `ToggleTaskNeed(ctx, taskID) (string, error)` (app.ToggleNeedsMe; message "<title> needs you" or "<title> no longer needs you"). `Handoff` with an empty chat hands off the main chat. With `Here == orca`, `assistant.open` and `assistant.clear` call `OpenAssistantInOrca`.
  - rpc methods added: `task.open` {task}, `chat.move` {task, chat?}, `task.toggleNeed` {task}. Pushed `notify` {title, body}.
  - `ChatView` gains `Surface string \`json:"surface"\``.
  - CLI: `taskdeck rpc [--surface orca]` (`func parseRpc(arguments []string) (string, error)` in `commands_chat.go`). With `--surface orca`, main sets `application.Here = store.SurfaceOrca` and `application.Notify` to push `notify` with `title = Notification.Subtitle`, `body = Notification.Body`.

- [ ] **Step 1: Write the failing tests**

```go
func TestInFolderStartsTheCommandInTheFolder(t *testing.T)   // orca: InFolder("/w/a b", {"claude","--resume","s1"}) == {"sh","-c",`cd "$0" && exec "$@"`,"/w/a b","claude","--resume","s1"}
func TestChatInAFolderOrcaDoesNotListOpensInTheEnclosingWorkspace(t *testing.T) // Directory /repo/.claude/worktrees/a; workspaces /repo, /repo-other → --worktree path:/repo, command starts `sh -c 'cd "$0" && exec "$@"' /repo/.claude/worktrees/a`; OrcaHome "/repo"
func TestNoOrcaWorkspaceForTheFolderIsAClearError(t *testing.T)
func TestWriteBackSkipsSharedWorkspaces(t *testing.T)        // OrcaHome "/repo", Directory "/repo/.claude/worktrees/a" → no "orca worktree set" for /repo
func TestServerPushesNotify(t *testing.T)                    // {"method":"notify","params":{"title":"Track 860: your move","body":"Release the hold"}}
func TestNewMethodsReachTheEngine(t *testing.T)              // task.open, chat.move, task.toggleNeed reach the fake engine with the ids
func TestCardChatsSayWhereTheyRun(t *testing.T)              // ChatView.Surface "orca" / "tmux"
func TestParseRpcSurface(t *testing.T)                       // {"--surface","orca"} → "orca"; {"--surface","x"} → error "--surface takes orca"
func TestHandoffWithoutAChatHandsOffTheMain(t *testing.T)    // rpc engine: c1 retired, "main (2)" started
func TestAskOpensInOrcaFromThePanel(t *testing.T)            // ~/.taskdeck inside an Orca workspace → terminal create --title "✦ Ask" running the assistant in that folder
func TestAskWithoutAnOrcaWorkspaceSaysWhatToAdd(t *testing.T)
```

- [ ] **Step 2:** Run them. Expected: FAIL (undefined names).
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run `go test ./...` and `gofmt -l .`. Expected: all ok.
- [ ] **Step 5:** Commit: "Open chats in Orca through the enclosing workspace, add task open, chat move and task needs over rpc, push alerts, and open Ask in Orca".

### Task 3: Plugin manifest, protocol types and the engine client

**Files:**
- Create: `orca-plugin/orca-plugin.json`, `orca-plugin/src/protocol.ts`, `orca-plugin/src/rpcclient.ts`, `orca-plugin/src/rpcclient.test.ts`, `orca-plugin/test/fake-taskdeck.mjs`

**Interfaces:**
- Manifest (exact):

```json
{
  "$schema": "https://raw.githubusercontent.com/stablyai/orca/main/docs/schemas/plugins/orca-plugin.v2.schema.json",
  "manifestVersion": 2,
  "execution": "trusted-worker",
  "id": "taskdeck",
  "name": "taskdeck",
  "version": "0.1.0",
  "description": "Your tasks and their agent chats, ranked by what needs you.",
  "engines": { "orca": ">=1.4.291" },
  "pluginApi": 1,
  "main": "src/worker.ts",
  "contributes": {
    "panels": [{ "id": "home", "title": "taskdeck", "icon": "layers", "entry": "src/panel.ts", "ui": "html", "whenHidden": "keep" }],
    "commands": [{ "id": "taskdeck.open", "title": "taskdeck: Show home" }],
    "statusBarItems": [{ "id": "needs-you", "text": "taskdeck", "icon": "bell", "tooltip": "Open taskdeck", "command": "taskdeck.open" }],
    "events": [{ "on": "agent.status.changed" }, { "on": "workspace.changed" }, { "on": "workspace.created" }, { "on": "workspace.removed" }],
    "settings": [{ "key": "taskdeckPath", "title": "taskdeck program", "type": "string", "default": "~/.local/bin/taskdeck" }]
  },
  "capabilities": [{ "kind": "workspace:read" }, { "kind": "agent:read" }, { "kind": "settings:own" }, { "kind": "notifications:show" }]
}
```

- `protocol.ts`: `BoardView`, `SectionView`, `RowView`, `CardView`, `ChatView` mirroring `internal/rpc/view.go` field for field (camelCase JSON names), `EngineStatus = { state: 'starting' | 'running' | 'restarting' | 'failed'; message: string }`, and the `declare module 'orca'` augmentation: requests `'taskdeck.call': { input: { method: string; params?: Record<string, unknown> }; output: unknown }`, `'taskdeck.status': { input: {}; output: { status: EngineStatus; board: BoardView | null } }`; panel events `'board.changed': BoardView`, `'engine.status': EngineStatus`.
- `rpcclient.ts`:

```ts
export interface RpcClientOptions { command: string; args: string[]; environment: Record<string, string>; restartDelaysMilliseconds?: number[] }
export class RpcClient {
  constructor(options: RpcClientOptions)
  start(): void
  call(method: string, params?: Record<string, unknown>, timeoutMilliseconds?: number): Promise<unknown> // default 30,000
  onNotification(handler: (method: string, params: unknown) => void): () => void
  onStatus(handler: (status: EngineStatus) => void): () => void
  stop(): Promise<void>
}
```

  Restart delays default `[1000, 2000, 4000, 8000, 16000, 30000]` (the last repeats); a run that lasts 60 s resets them. A missing program (spawn `ENOENT`) is `failed` with "taskdeck was not found at <command>; set the taskdeck program in Orca's plugin settings" and is not restarted.
- `fake-taskdeck.mjs`: a Node script speaking the engine's JSON lines: `board.get` → a fixed two-section board, `echo` → its params, `crash` → exits 3; pushes `board.changed` once at start; appends every method name to the file named by `FAKE_TASKDECK_LOG` when set.

- [ ] **Step 1: Write the failing tests** (`rpcclient.test.ts`, `node:test` + `node:assert/strict`):
  - `answers a call by its id` (two concurrent `echo` calls resolve to their own params)
  - `passes pushed notifications to the handler` (the start-up `board.changed`)
  - `rejects a call the engine refuses with the engine's message`
  - `rejects pending calls when the engine exits, then restarts it` (call `crash`; a pending `echo` rejects with "taskdeck stopped"; status goes `restarting` then `running` with delays `[10]`)
  - `reports a missing program and does not restart it`
- [ ] **Step 2:** Run `node --test orca-plugin/src/rpcclient.test.ts`. Expected: FAIL (module not found).
- [ ] **Step 3:** Implement with `node:child_process` `spawn` and line splitting on `\n`; stderr lines go to the status message when the process exits non-zero.
- [ ] **Step 4:** Run `node --test orca-plugin/src/rpcclient.test.ts` and `orca plugin validate orca-plugin`. Expected: pass; validate may only warn that `src/worker.ts` and `src/panel.ts` do not exist yet. Create empty placeholders if validate refuses missing files.
- [ ] **Step 5:** Commit: "Add the Orca plugin manifest and the client that runs taskdeck rpc".

### Task 4: The worker

**Files:**
- Create: `orca-plugin/src/worker.ts`, `orca-plugin/src/worker.test.ts`

**Interfaces:**
- Consumes: `RpcClient`, `protocol.ts`. Needs Orca 1.4.291 or newer (Task 0).
- Produces: default export `activate(orca: OrcaWorkerApi)`, export `deactivate()`, and pure helpers `expandHome(path: string, home: string): string` and `engineEnvironment(base: Record<string, string | undefined>, home: string): Record<string, string>` (PATH = `<home>/.local/bin:/opt/homebrew/bin:/usr/local/bin:` + base PATH, no duplicate entries).
- Behaviour: start `RpcClient` with `[expandHome(setting taskdeckPath), "rpc", "--surface", "orca"]`; `orca.panels.handle('taskdeck.call')` forwards to the engine when `method` is one of `board.get task.get task.open chat.open chat.new chat.retire chat.restore chat.toggleNeed chat.move task.new task.update task.park task.done task.edit task.toggleNeed handoff assistant.open assistant.clear hint.refresh`, else throws `invalid_params`; `orca.panels.handle('taskdeck.status')` answers the last status and board; on `board.changed` post it to panels and `statusBar.update({ id: 'needs-you', text, tone })` with text `"N need you"` (N formatted with commas) and tone `warning` when N > 0, else text `taskdeck` and tone `neutral`; on `notify` call `notifications.show({ title, body })` when `orca.host.has('notifications.show')`; on any of the four events call `hint.refresh` at most once per 500 ms; status changes are posted as `engine.status`; command `taskdeck.open` runs `<ORCA_CLI_COMMAND or orca> plugin open <key> --panel home` with the key noted in Task 0.

- [ ] **Step 1: Write the failing tests** (`worker.test.ts`, `orca/testing` `mountWorker` with `mockHost({ settings: { taskdeckPath: <fake-taskdeck.mjs wrapper> } })`):
  - `gives the engine a full PATH` (`engineEnvironment({ PATH: '/usr/bin' }, '/Users/me').PATH === '/Users/me/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin'`)
  - `relays a panel call to the engine` (`request('taskdeck.call', { method: 'board.get' })` returns the fake board)
  - `refuses a method the engine does not offer` (`'rm -rf'` → code `invalid_params`)
  - `posts a changed board and updates the status bar` (posts include `board.changed`; `statusBar.update` called with `text: '2 need you'`, `tone: 'warning'`)
  - `asks for a refresh when an agent's status changes` (emit two `agent.status.changed` within 500 ms → the fake's log has one `hint.refresh`)
  - `shows the engine's alerts through Orca` (fake pushes `notify` → one `notifications.show` call with that title and body)
  - `answers the last board to a reopened panel` (`taskdeck.status` → `{ status.state: 'running', board }`)
  - `reports a missing taskdeck program` (setting points at a missing file → `taskdeck.status` state `failed`, message as in Task 3)
  - `refusals` is empty in every test.
- [ ] **Step 2:** Run `orca plugin test orca-plugin`. Expected: worker tests FAIL (no `src/worker.ts` default export).
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run `orca plugin test orca-plugin` and `orca plugin validate orca-plugin`. Expected: pass.
- [ ] **Step 5:** Commit: "Add the Orca worker: runs taskdeck, relays the panel, updates the status bar, shows alerts".

### Task 5: Panel logic: rows, selection, keys and dialogs

**Files:**
- Create: `orca-plugin/src/model.ts`, `orca-plugin/src/keys.ts`, `orca-plugin/src/dialogs.ts` and a `.test.ts` beside each.

**Interfaces:**
- `model.ts`: `rowsOf(board: BoardView, filter: string): RowView[]` (sections flattened in order; a filter keeps rows whose title or hint contains it, case-insensitive, plus the task row of any kept chat row); `rowKey(row: RowView): string` (`taskId` or `taskId/chatId`); `keepSelection(previousKey: string, rows: RowView[]): string` (same key, else its task's key, else the first row, else `''`); `moveSelection(key: string, rows: RowView[], step: 1 | -1): string` (wraps); `selectByNumber(rows: RowView[], number: number): string | null` (the row whose `number` matches).
- `keys.ts`: `type Action = { kind: 'move'; step: 1 | -1 } | { kind: 'number'; number: number } | { kind: 'call'; method: string; params: Record<string, unknown> } | { kind: 'dialog'; dialog: DialogKind } | { kind: 'filter' } | { kind: 'toggleRetired' } | { kind: 'none' }` and `actionForKey(key: string, row: RowView | undefined): Action`:

| Key | Chat row | Task row |
|---|---|---|
| `j` `ArrowDown` / `k` `ArrowUp` | move 1 / -1 | same |
| `1`-`9` | number | same |
| `Enter` | call `chat.open` {task, chat} | code: call `task.open` {task}; other kinds: dialog `update` |
| `m` | call `chat.move` {task, chat} | call `chat.move` {task} |
| `n` | call `chat.toggleNeed` {task, chat} | call `task.toggleNeed` {task} |
| `x` | dialog `retire` | none |
| `h` | dialog `handoff` (that chat) | dialog `handoff` (main chat) |
| `u` `e` `p` `d` `s` `a` | dialog `update` `edit` `park` `done` `newChat` `newTask` | same |
| `c` | call `assistant.open` | same |
| `r` | call `hint.refresh` | same |
| `/` | filter | same |
| `v` | toggleRetired | same |

- `dialogs.ts`: `type DialogKind = 'update' | 'edit' | 'park' | 'done' | 'newChat' | 'newTask' | 'handoff' | 'retire'`; `fieldsOf(kind: DialogKind): Field[]` (`Field = { key: string; label: string; kind: 'text' | 'multiline' | 'choice'; options?: { value: string; label: string }[]; placeholder?: string }`); `requestFor(kind: DialogKind, values: Record<string, string>, row: RowView): { method: string; params: Record<string, unknown> } | { error: string }`. Methods: update → `task.update` {task, words} (quick choices fill `words` with "it's my move", "check back in 15 minutes", "check back in 1 hour", "check back tomorrow"); edit → `task.edit` {task, title?, next?, due?, priority?}; park → `task.park` {task, note}; done → `task.done` {task}; newChat → `chat.new` {task, name, sameWorktree, brief}; newTask → `task.new` {title, ticket, repo, base, kind ('code' by default), brief}; handoff → `handoff` {task, chat, brief}; retire → `chat.retire` {task, chat}. Errors (exact): "Say what happened, or pick one", "Give the task a title", "Give the new chat a name", "Write a short brief: goal, what's done, the next action".

- [ ] **Step 1: Write the failing tests** (`node:test`):
  - `rowsOf keeps the engine's numbers and order`; `a filter keeps a chat row's task row`
  - `selection stays on the same row after a refresh`; `selection falls back to the task when its chat row goes`; `moving wraps at both ends`; `a number past the visible rows selects nothing`
  - one test per row of the key table, plus `x does nothing on a task row`
  - `update needs words or a quick choice`; `a quick choice becomes words`; `new chat needs a name and a brief`; `new task defaults to code`; `handoff from a task row hands off the main chat` (params have no `chat`)
- [ ] **Step 2:** Run `node --test orca-plugin/src/model.test.ts orca-plugin/src/keys.test.ts orca-plugin/src/dialogs.test.ts`. Expected: FAIL (modules missing).
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run the same command. Expected: pass.
- [ ] **Step 5:** Commit: "Add the panel's rows, selection, keys and dialogs".

### Task 6: Panel view and wiring

**Files:**
- Create: `orca-plugin/src/view.ts`, `orca-plugin/src/view.test.ts`, `orca-plugin/src/styles.ts`, `orca-plugin/src/panel.ts`

**Interfaces:**
- `view.ts`: `escapeHtml(text: string): string`; `renderHome(state: PanelState): string` where `PanelState = { board: BoardView | null; status: EngineStatus; selectedKey: string; filter: string; filtering: boolean; showRetired: boolean; card: CardView | null; dialog: { kind: DialogKind; values: Record<string, string>; error: string } | null; message: { text: string; isError: boolean } | null }`. Layout top to bottom: header (counts "N need you · N in progress · N parked"), engine banner when `status.state` is not `running`, the list (section headings "NEEDS YOU NOW · 3"; rows `data-key`, number, kind tag, title, hint, reason; chat rows indented with `└`), the card of the selected row's task (title, why, status, next, chats with "in Orca" or "in terminal", retired ones only with `showRetired`, plus "+ N retired · v to show"), buttons `data-action` for each key's action, a dialog overlay when `dialog` is set, the footer (message, else the keys for the selected row's kind).
- `styles.ts`: `panelStyles: string` using only `--orca-*` variables and `--orca-font-sans` / `--orca-font-mono`.
- `panel.ts` (entry): builds the page; on load asks `taskdeck.status`, then `board.get`; listens to `board.changed` and `engine.status`; asks `task.get` when the selected task changes (at most every 150 ms); handles `keydown` with `actionForKey` (ignored while a text field has focus, except Escape and Enter in dialogs); click selects, a second click or double click opens; saves `selectedKey` and `showRetired` in `localStorage` and restores them on load; messages clear after 4 s.

- [ ] **Step 1: Write the failing tests** (`view.test.ts`, `node:test`, string checks):
  - `shows chat rows under their task with the engine's numbers`
  - `the card says where each chat runs` ("in Orca", "in terminal")
  - `retired chats appear only when shown` ("+ 1 retired · v to show")
  - `shows the engine problem` (status failed → its message in the banner)
  - `escapes text` (title `<b>x</b>` appears as `&lt;b&gt;x&lt;/b&gt;`)
  - `restores the selected row after a reload` (a pure `initialState(storage: { getItem(key: string): string | null })` export in `view.ts` reads `selectedKey`)
- [ ] **Step 2:** Run `node --test orca-plugin/src/view.test.ts`. Expected: FAIL.
- [ ] **Step 3:** Implement `view.ts`, `styles.ts`, then `panel.ts`.
- [ ] **Step 4:** Run `orca plugin test orca-plugin` and `orca plugin validate orca-plugin`. Expected: pass.
- [ ] **Step 5:** Commit: "Add the taskdeck panel: list, card, keys, dialogs, in Orca's colours".

### Task 7: Load it in Orca, check it live, document it

**Files:**
- Modify: `README.md` (section "taskdeck inside Orca"), `internal/app/maintenance.go` (doctor), `internal/orca/orca.go` (`Version`)
- Test: `internal/app/maintenance_test.go`

- [ ] **Step 1: Write the failing test** `TestDoctorAsksForANewerOrcaForThePanel`: `orca --version` answers `1.4.237` → `DoctorReport.Format()` contains "Update Orca to 1.4.291 or newer to use the taskdeck panel". With `1.4.324` nothing is said.
- [ ] **Step 2:** Run it. Expected: FAIL. Implement `func (client Client) Version(ctx context.Context) (string, error)` and the doctor line. Run `go test ./...`. Expected: ok.
- [ ] **Step 3:** Load the plugin: `orca plugin dev load orca-plugin`. Expected: `approval_required` with a fingerprint. Ask the owner to approve it in Orca (Settings → Plugins → review and enable), or, with their OK, rerun with `--approve <fingerprint>`.
- [ ] **Step 4:** Live check, each with the output read: `orca plugin shot <key>` shows the list with the owner's tasks; `orca plugin shot <key> --status-bar` shows "N need you"; `orca plugin logs <key>` has no errors; pressing Enter on a chat whose agent is not running opens it in an Orca terminal (`orca terminal list` shows it). Do not move or open any chat the owner has running without asking.
- [ ] **Step 5:** README: how to load the panel, the keys, `m`, what shows on the phone, and that the terminal home still works. Commit: "Document taskdeck inside Orca and have doctor ask for a new enough Orca".
