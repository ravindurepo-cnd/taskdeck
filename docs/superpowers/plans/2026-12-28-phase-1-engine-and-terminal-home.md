# Phase 1: chats engine and terminal home — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A taskdeck task holds a main chat and sub-chats; agents create chats, tasks and handoffs through `taskdeck` commands; chat state comes from Orca and Claude Code; chats run on an Orca or tmux surface; the terminal home shows chat rows; `taskdeck rpc` serves the same data to the coming Orca panel.

**Architecture:** The store gains a per-task `chats.json` and ranks tasks from their chats. The app layer replaces "one current session per task" with per-chat sync, readings, opening and creation, behind two small interfaces: `Agent` (how to start and resume one agent kind; Claude only) and `Surface` (where a chat runs: Orca via the `orca` CLI, or today's tmux workspace). One process at a time does background work (sync, readings, alerts, Orca write-back), chosen by a lock file. `taskdeck rpc` speaks JSON lines for faces.

**Tech Stack:** Go 1.24, module `taskdeck`, bubbletea v1.3.11, lipgloss, bubblezone v1.0.0; the `orca` CLI (Orca 1.4.237 installed); Claude Code 2.1.349 (`claude agents --json`).

**Spec:** `docs/superpowers/specs/2026-12-17-chats-engine-and-orca-panel-design.md` (sections 6.1–6.7, 6.9–6.11 phase 1; 6.8 is phase 2 and out of scope here).

## Global Constraints

- No new Go dependencies.
- Doc comments go above declarations only; never comments inside function bodies. Names are full words, no abbreviations (`directory`, not `dir`, for new names; existing names stay).
- Dates shown to the person use `01/02/06` (MM/DD/YY); times `15:04`.
- Commit messages: a plain subject and body, with no `Co-Authored-By` or `Claude-Session` trailers.
- Every TUI frame fits the terminal: `internal/tui/height_test.go` must keep passing.
- taskdeck never writes an agent's state anywhere; it only reads it (spec 6.4).
- taskdeck never deletes a worktree.
- Opening a chat always resumes it; `resume_max_messages` and `resume_max_age` stop having any effect (spec 6.2).
- Orca display names are written once, at creation, and never overwritten (spec 6.4).
- Phase 1 uses only `orca` CLI commands that exist in the installed Orca 1.4.237: `status`, `repo list|show`, `worktree ps|create|set`, `terminal create|list|switch|close`.
- `TASKDECK_CHAT` is `<taskID>/<chatID>`.
- Chat states are exactly: `working`, `blocked`, `done`, `idle`, `exited`.

## Review Focus

1. **Orca not installed, not running, or failing** — the home still loads, chats open on tmux, and one problem line says "Orca not reachable; using tmux". Test in Task 9.
2. **A task's chats.json is unreadable** — the task still shows (with a ⚠ note), its chats are treated as none, nothing crashes and the file is not overwritten. Test in Task 1 and Task 3.
3. **An agent runs `taskdeck chat new` from a folder no chat uses** — a clear error that says to pass `--task <id>`, and nothing is created. Test in Task 4.
4. **Two live chats share the caller's folder** — the most recently active one is used and the command prints which. Test in Task 4.
5. **The agent hands itself off** — the new chat is saved and started and the old chat retired before anything else happens, and no command closes the caller's own terminal. Test in Task 10.

---

### Task 1: Chats in the store

**Files:**
- Create: `internal/store/chats.go`
- Modify: `internal/store/task.go:38-58` (Task fields)
- Test: `internal/store/chats_test.go`

**Interfaces:**
- Produces:
  - `type Chat struct` with JSON fields: `ID id`, `Name name`, `Main main`, `Agent agent`, `SessionID session_id`, `PreviousSessions previous_sessions,omitempty`, `Directory directory`, `Branch branch,omitempty`, `ParentChat parent_chat,omitempty`, `Created created`, `Retired retired,omitempty`, `RetiredAt retired_at,omitempty`, `Surface surface`, `OrcaWorkspace orca_workspace,omitempty`, `BriefPath brief_path,omitempty`, `State state,omitempty`, `WaitingFor waiting_for,omitempty`, `LastActivity last_activity`, `StatusLine status_line,omitempty`, `NextAction next_action,omitempty`, `WhoseMove whose_move,omitempty`, `WaitingOn waiting_on,omitempty`, `CheckBackAt check_back_at,omitempty` (`*time.Time`), `NeedsMe needs_me,omitempty`, `ReadingBasedOn reading_based_on,omitempty` (`time.Time`).
  - Constants `ChatWorking = "working"`, `ChatBlocked = "blocked"`, `ChatDone = "done"`, `ChatIdle = "idle"`, `ChatExited = "exited"`; `SurfaceOrca = "orca"`, `SurfaceTmux = "tmux"`; `AgentClaude = "claude"`.
  - `func (store *Store) LoadChats(taskID string) ([]Chat, error)` — missing file → `nil, nil`; unreadable → error mentioning `chats.json`.
  - `func (store *Store) SaveChats(taskID string, chats []Chat) error` — atomic (tmp + rename), like `Save`.
  - `func (store *Store) ChatsExist(taskID string) bool` — chats.json present.
  - `func (store *Store) BriefsDir(taskID string) string` — `tasks/<id>/briefs`.
  - `func NextChatID(chats []Chat) string` — `"c1"`, `"c2"`, … one past the highest number used.
  - `func LiveChats(chats []Chat) []Chat` — not retired, original order.
  - `func MainChat(chats []Chat) (Chat, bool)` — the live chat with `Main`.
  - Task gains `Ticket string json:"ticket,omitempty"`, `SplitFrom string json:"split_from,omitempty"`, `StatusAt time.Time json:"status_at,omitempty"`.

- [ ] **Step 1: Write the failing tests**

```go
func TestSaveAndLoadChatsRoundTrip(t *testing.T)            // SaveChats two chats, LoadChats returns them equal (reflect.DeepEqual after time round-trip in UTC)
func TestLoadChatsMissingFileIsEmpty(t *testing.T)          // chats, err := LoadChats(id); chats == nil && err == nil
func TestLoadChatsUnreadableFileIsAnError(t *testing.T)     // write "{" to chats.json; err != nil && strings.Contains(err.Error(), "chats.json")
func TestNextChatIDFollowsTheHighest(t *testing.T)          // NextChatID(nil)=="c1"; NextChatID([{ID:"c1"},{ID:"c4"}])=="c5"
func TestLiveAndMainChatSkipRetired(t *testing.T)           // [{c1 Main Retired},{c2}] -> LiveChats len 1; MainChat ok==false
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `cd ~/Documents/taskdeck && go test ./internal/store/ -run 'Chats|NextChatID|LiveAndMain' -v`
Expected: FAIL (undefined: Chat, LoadChats, …)

- [ ] **Step 3: Implement the types and functions above in `internal/store/chats.go`; add the three Task fields**

- [ ] **Step 4: Run the store tests**

Run: `go test ./internal/store/ -v`
Expected: PASS (all, old and new)

- [ ] **Step 5: Commit**

```bash
git add internal/store/chats.go internal/store/chats_test.go internal/store/task.go
git commit -m "Store a task's chats in chats.json"
```

---

### Task 2: Move session links to chats

**Files:**
- Create: `internal/store/migrate.go`
- Modify: `internal/app/app.go:46-100` (call migration in `Open`)
- Test: `internal/store/migrate_test.go`

**Interfaces:**
- Consumes: Task 1 (`Chat`, `SaveChats`, `ChatsExist`), existing `Store.Sessions`, `SessionLink`.
- Produces: `func (store *Store) MigrateToChats(taskID string) (bool, error)` — returns true when it wrote chats.json; does nothing when chats.json exists or the task has no session links. `func (store *Store) MigrateAll() []error`.

Rules (spec 6.2 "Migration"): main = the link whose `SessionID == task.ChatSession`, else the newest link by `Created`; main is live with `Name "main"`, copies the task's `StatusLine`, `NextAction`, `WaitingOn`, `NeedsMe`, the task's `WakeAt` into `CheckBackAt` only when the task is not parked, and `AgentState` (`working`→`ChatWorking`, else `ChatIdle`); every other link becomes a retired chat (`RetiredAt` = migration time is not known, so use `link.Created`) named `"chat " + first 8 of session id`. Each chat: `Agent "claude"`, `Surface "tmux"`, `Directory = link.Worktree` or `task.WorkDir()`, `Created = link.Created`. The `sessions/` folder is left untouched.

- [ ] **Step 1: Write the failing tests**

```go
func TestMigrateMakesThePickedSessionMain(t *testing.T)   // 3 links, task.ChatSession = second; chats: second is Main & live, others Retired
func TestMigrateFallsBackToTheNewestLink(t *testing.T)    // no ChatSession; newest Created link is Main
func TestMigrateCopiesTheTaskReadingToMain(t *testing.T)  // task StatusLine/NextAction/NeedsMe land on main; WakeAt copied to CheckBackAt only when !Parked
func TestMigrateRunsOnce(t *testing.T)                    // second call returns false and leaves chats.json byte-identical
func TestMigrateSkipsTasksWithoutLinks(t *testing.T)      // returns false, ChatsExist false
```

- [ ] **Step 2: Run to verify failure** — `go test ./internal/store/ -run Migrate -v` → FAIL (undefined: MigrateToChats)

- [ ] **Step 3: Implement `MigrateToChats` and `MigrateAll` in `internal/store/migrate.go`; in `app.Open`, call `application.Store.MigrateAll()` after the store is created and log each error to stderr**

- [ ] **Step 4: Run** — `go test ./internal/store/ ./internal/app/ -v` → PASS

- [ ] **Step 5: Commit** — `git commit -m "Turn each task's linked sessions into chats, once"`

---

### Task 3: Rank tasks from their chats

**Files:**
- Modify: `internal/store/rank.go`
- Test: `internal/store/rank_chats_test.go`

**Interfaces:**
- Consumes: Task 1.
- Produces:
  - `type RankedChat struct { Chat Chat; Reason string }`
  - `RankedTask` gains `Chats []Chat` (live chats) and `ChatRows []RankedChat`.
  - `func RankWithChats(tasks []Task, chats map[string][]Chat, now time.Time, defaultStaleAfter time.Duration) []Section`; `Rank` becomes `RankWithChats(tasks, nil, …)`.
  - `func ClassifyWithChats(task Task, chats []Chat, now time.Time, defaultStaleAfter time.Duration) (Group, string, []RankedChat)`; `Classify` calls it with nil chats and drops the third value.
  - `func ChatNeedsPerson(chat Chat, now time.Time) bool` — live and (`State == ChatBlocked` or `NeedsMe` or `CheckBackAt` passed).
  - `func ShownStatus(task Task, chats []Chat, now time.Time) (status, next string)`.

Rules (spec 6.5, plus one plan decision marked ★):
- Parked task: today's rules exactly (a chat's need does not move it; unparking happens when the need is written, Task 7). Reason gets `" · N chats need you"` appended when N > 0.
- Not parked: if any live chat needs the person → `GroupNeedsYou`. Reason: with ≥ 2 live chats `"N of M chats need you"`; with 1 live chat the chat's own reason.
- ★ Chat rows only when the task has ≥ 2 live chats; a single-chat task looks exactly as today.
- Chat row reason: blocked with `WaitingFor` containing `"permission"` → `"needs permission"`; blocked otherwise → `"asks you"`; `NeedsMe` → `"your move"`; check-back passed → `"time to check back"`. Rows sorted blocked first, then `NeedsMe`, then check-back, then newest `LastActivity`.
- Then today's task rules (`NeedsMe`, wake passed, stale) with age measured from the latest of `task.LastTouched` and every live chat's `LastActivity`.
- In-progress reason: ≥ 2 live chats → `"M chats · K working"` when K > 0; else 1 chat with `State == ChatWorking` → `"agent working"`; else today's reasons (`task.AgentState` is no longer read when chats exist).
- `ranksBefore` treats a task as needs-me when `task.NeedsMe` or any live chat needs the person.
- `ShownStatus`: the chat that most needs the person (row order above) → its `StatusLine`/`NextAction`; else the task's own fields if `task.StatusAt` is after every live chat's `ReadingBasedOn`; else the main chat's; else the task's.
- Missing map entry (chats.json unreadable) behaves as no chats.

- [ ] **Step 1: Write the failing tests**

```go
func TestSingleChatTaskLooksAsToday(t *testing.T)             // 1 live chat NeedsMe -> GroupNeedsYou, reason "your move", ChatRows empty
func TestTwoChatsNeedingYouGetRows(t *testing.T)              // 4 live chats, 2 need you -> reason "2 of 4 chats need you", ChatRows len 2, blocked first
func TestPermissionBlockReadsNeedsPermission(t *testing.T)    // State blocked, WaitingFor "permission prompt" -> row reason "needs permission"
func TestParkedTaskStaysParkedWithANeedingChat(t *testing.T)  // Parked, chat NeedsMe -> GroupParked, reason "parked · 1 chats need you"
func TestChatActivityKeepsTaskFresh(t *testing.T)             // task.LastTouched 3 days ago, chat.LastActivity 1h ago -> not "untouched"
func TestInProgressCountsWorkingChats(t *testing.T)           // 3 live chats, 1 working -> "3 chats · 1 working"
func TestShownStatusPrefersTheNeedingChat(t *testing.T)       // main idle "A", sub NeedsMe "B" -> status "B"
func TestShownStatusPrefersANewerTaskUpdate(t *testing.T)     // no needs; task.StatusAt after chats' ReadingBasedOn -> task's StatusLine
func TestRankWithoutChatsIsUnchanged(t *testing.T)            // RankWithChats(tasks, nil, …) equals Rank(tasks, …) for the existing fixtures
```

- [ ] **Step 2: Run** — `go test ./internal/store/ -run 'Chat|Shown|Parked|Single|InProgress|RankWithout' -v` → FAIL

- [ ] **Step 3: Implement the functions and rules above in `internal/store/rank.go`**

- [ ] **Step 4: Run** — `go test ./internal/store/ -v` → PASS (old rank tests unchanged)

- [ ] **Step 5: Commit** — `git commit -m "Rank a task by its chats, with a row for each chat that needs you"`

---

### Task 4: Agent adapter and finding the caller

**Files:**
- Create: `internal/app/agent.go`, `internal/app/caller.go`
- Test: `internal/app/agent_test.go`, `internal/app/caller_test.go`

**Interfaces:**
- Consumes: Task 1.
- Produces:
  - `type Agent interface { Kind() string; StartCommand(sessionID, firstPrompt string) []string; ResumeCommand(sessionID string) []string }`
  - `type ClaudeAgent struct { Path string }` — `StartCommand` → `[Path, "--session-id", id, "--", prompt]`, or `[Path, "--session-id", id]` when the prompt is empty; `ResumeCommand` → `[Path, "--resume", id]`.
  - `func (app *App) agentFor(kind string) (Agent, error)` — `"claude"` (and `""`) → `ClaudeAgent{Path: app.claudePath()}`; anything else → error `no adapter for agent "<kind>"`.
  - `func WithChatEnvironment(taskID, chatID string, command []string) []string` — `["env", "TASKDECK_CHAT=<task>/<chat>", command...]`.
  - `type Caller struct { Task store.Task; Chat store.Chat; Assumed string }` — `Assumed` is the sentence printed when the chat was guessed.
  - `func (app *App) ResolveCaller(environment string, directory string, explicitTaskID string) (Caller, error)`; `environment` is the `TASKDECK_CHAT` value.

Order (spec 6.6): `TASKDECK_CHAT` → that chat; else `explicitTaskID` → its main chat (or no chat for non-code); else live chats whose `Directory` equals `directory` (cleaned, symlinks resolved): one → it; several → the newest `LastActivity`, with `Assumed = "Using chat \"<name>\" of \"<task title>\" (the most recently active in this folder)."`; none → error `no taskdeck chat runs in <directory>; pass --task <id>`.

- [ ] **Step 1: Write the failing tests**

```go
func TestClaudeStartAndResumeCommands(t *testing.T)   // StartCommand("u1","hi") == ["/x/claude","--session-id","u1","--","hi"]; StartCommand("u1","") == ["/x/claude","--session-id","u1"]; ResumeCommand == [...,"--resume","u1"]
func TestUnknownAgentKindIsRefused(t *testing.T)      // agentFor("codex") error contains `no adapter for agent "codex"`
func TestCallerFromEnvironment(t *testing.T)          // TASKDECK_CHAT "<id>/c2" -> Chat.ID "c2", Assumed ""
func TestCallerFromFolder(t *testing.T)               // one chat with Directory == dir -> that chat
func TestCallerPicksTheMostRecentInASharedFolder(t *testing.T) // two chats same dir -> newer one, Assumed mentions its name   (Review Focus 4)
func TestCallerOutsideAnyChatIsAClearError(t *testing.T)       // dir "/tmp/elsewhere" -> error contains "pass --task <id>"     (Review Focus 3)
```

- [ ] **Step 2: Run** — `go test ./internal/app/ -run 'Claude|Unknown|Caller' -v` → FAIL

- [ ] **Step 3: Implement in `agent.go` and `caller.go`**

- [ ] **Step 4: Run** — `go test ./internal/app/ -run 'Claude|Unknown|Caller' -v` → PASS

- [ ] **Step 5: Commit** — `git commit -m "Add an agent adapter for Claude and find which chat is calling"`

---

### Task 5: Orca CLI client

**Files:**
- Create: `internal/orca/orca.go`, `internal/orca/testdata/worktree-ps.json`, `internal/orca/testdata/terminal-list.json`, `internal/orca/testdata/repo-list.json`
- Test: `internal/orca/orca_test.go`

**Interfaces:**
- Consumes: `runner.Runner`.
- Produces (all `--json`; JSON responses are `{"ok":…, "result": …}`):
  - `type Client struct { Runner runner.Runner; Path string }`
  - `func (client Client) Reachable(ctx context.Context) bool` — `status --json`, `result.runtime.reachable`.
  - `type Agent struct { AgentType, State, PaneKey string; UpdatedAt time.Time }`; `type Worktree struct { ID, RepoID, Path, Branch, DisplayName, Comment, WorkspaceStatus string; Unread bool; ParentWorktreeID string; Agents []Agent }`
  - `func (client Client) Worktrees(ctx) ([]Worktree, error)` — `worktree ps --json`.
  - `type Repo struct { ID, Path, BaseRef string }`; `func (client Client) Repos(ctx) ([]Repo, error)` — `repo list --json`.
  - `type CreateWorktreeRequest struct { RepoID, Name, BaseBranch, ParentPath string; NoParent bool; DisplayName, Comment string }`; `func (client Client) CreateWorktree(ctx, request) (Worktree, error)` — `worktree create --repo id:<RepoID> --name … --base-branch … (--parent-worktree path:<ParentPath> | --no-parent) --setup inherit --comment … --json`.
  - `type WorktreeUpdate struct { DisplayName, Comment, WorkspaceStatus *string; Unread *bool }`; `func (client Client) SetWorktree(ctx, path string, update WorktreeUpdate) error` — `worktree set --worktree path:<path>` plus only the non-nil flags (`--unread` / `--read`).
  - `type Terminal struct { Handle, Title string; Raw json.RawMessage }`; `func (client Client) Terminals(ctx, worktreePath string) ([]Terminal, error)`; `func (client Client) CreateTerminal(ctx, worktreePath, title string, command []string) (Terminal, error)` — `terminal create --worktree path:… --title … --command <shell-quoted command> --json`; `func (client Client) SwitchTo(ctx, handle string) error`; `func (client Client) CloseTerminal(ctx, handle string) error`.
  - `func ShellCommand(command []string) string` — single-quote each word, join with spaces.

- [ ] **Step 0: Record real output (read-only) and settle field names**

Run each and look at the JSON: `orca status --json`, `orca worktree ps --json`, `orca repo list --json`, `orca terminal list --worktree path:<one of your Orca worktrees> --json`, and the `--help` of `worktree create`, `worktree set`, `terminal create`, `terminal switch`, `terminal close`. Save trimmed copies to `internal/orca/testdata/` with paths replaced by `/work/repo` and `/work/repo-feature`, ids by `repo-1`, and no previews. Note in the `Terminal` doc comment which field carries the title and whether any field carries a session id or the command. If `repo list` has no base ref field, `Repo.BaseRef` stays empty (Task 11 then skips that source). If a flag above does not exist in 1.4.237, change the call to the documented equivalent and say so in the commit message.

- [ ] **Step 1: Write the failing tests** (the fake runner answers from the fixtures)

```go
func TestWorktreesParsesAgentsAndParent(t *testing.T)   // fixture -> 2 worktrees; first has Agents[0].State "done"; Path "/work/repo-feature"
func TestReposReadsIDAndPath(t *testing.T)
func TestCreateWorktreeUsesRepoIDAndParent(t *testing.T) // command args contain "--repo","id:repo-1","--parent-worktree","path:/work/repo","--base-branch","feature","--json"
func TestCreateWorktreeWithoutParent(t *testing.T)       // NoParent -> "--no-parent", no "--parent-worktree"
func TestSetWorktreeSendsOnlyGivenFields(t *testing.T)   // Comment only -> exactly ["worktree","set","--worktree","path:/work/x","--comment","c","--json"]
func TestCreateTerminalQuotesTheCommand(t *testing.T)    // command ["env","TASKDECK_CHAT=1/c1","claude","--","it's"] -> --command "'env' 'TASKDECK_CHAT=1/c1' 'claude' '--' 'it'\''s'"
func TestUnreachableOrcaIsFalse(t *testing.T)            // runner error -> Reachable false
```

- [ ] **Step 2: Run** — `go test ./internal/orca/ -v` → FAIL

- [ ] **Step 3: Implement `internal/orca/orca.go`** — every call goes through `Runner.Run` with `Name: client.Path`; a response with `"ok": false` becomes an error carrying its message.

- [ ] **Step 4: Run** — `go test ./internal/orca/ -v` → PASS

- [ ] **Step 5: Commit** — `git commit -m "Add a small client for the orca command"`

---

### Task 6: Where chat state comes from

**Files:**
- Create: `internal/app/chatstate.go`
- Modify: `internal/app/app.go` (App gains `Orca orca.Client`; `Open` sets it with `Path` from config, Task 9), `internal/app/app_test.go` (`newTestApp` sets `Orca: orca.Client{Runner: fake, Path: "orca"}`)
- Test: `internal/app/chatstate_test.go`

**Interfaces:**
- Consumes: Task 1, Task 5, `claude.Summary`.
- Produces:
  - `type ChatState struct { State, WaitingFor string; Source string }`
  - `type stateSnapshot struct { bySession map[string]ChatState; byDirectory map[string][]orca.Agent }`
  - `func (app *App) takeStateSnapshot(ctx context.Context) stateSnapshot` — runs `claude agents --json --all` (through `app.Runner`, `Name: app.claudePath()`) and, when Orca is reachable, `app.Orca.Worktrees`; any failure leaves that half empty.
  - `func (snapshot stateSnapshot) stateOf(chat store.Chat, liveChatsInDirectory int, summary claude.Summary, hasTranscript bool, now time.Time) ChatState`

Mapping (spec 6.4):
- `claude agents` entry for `chat.SessionID`: `state` `working`→working, `blocked`→blocked (`WaitingFor` from `waitingFor`), `done`→done, `failed`/`stopped`→exited; no `state` (interactive): `status` `busy`→working, `waiting`→blocked, `idle`→idle.
- else Orca: only when `chat.Surface == "orca"`, `liveChatsInDirectory == 1` and the worktree at `chat.Directory` has exactly one agent of type `chat.Agent`: `working`→working, `blocked`/`waiting`→blocked, `done`→done.
- else the transcript: `summary.WaitingOnUser` → done; activity within 10 minutes (today's `agentWorkingWindow`) → working; otherwise idle; no transcript → idle.
- `Source` is `"claude"`, `"orca"` or `"transcript"`.

- [ ] **Step 1: Write the failing tests**

```go
func TestClaudeAgentsStateWins(t *testing.T)              // agents json blocked + waitingFor "permission prompt" -> {blocked, "permission prompt", "claude"}
func TestInteractiveStatusMaps(t *testing.T)              // status busy -> working; waiting -> blocked; idle -> idle
func TestOrcaStateWhenItIsUnambiguous(t *testing.T)       // one orca agent "waiting" in chat dir, 1 live chat -> blocked, Source "orca"
func TestOrcaIgnoredWhenTwoChatsShareTheFolder(t *testing.T) // liveChatsInDirectory 2 -> falls to transcript
func TestTranscriptFallback(t *testing.T)                 // WaitingOnUser -> done; recent mid-turn -> working; 30 min quiet -> idle
func TestBrokenSourcesFallBack(t *testing.T)              // runner errors for both -> transcript state, no panic
```

- [ ] **Step 2: Run** — `go test ./internal/app/ -run 'State|Orca|Transcript|Interactive' -v` → FAIL

- [ ] **Step 3: Implement `chatstate.go`**

- [ ] **Step 4: Run** — same command → PASS

- [ ] **Step 5: Commit** — `git commit -m "Read chat state from Claude Code and Orca, with the transcript as a fallback"`

---

### Task 7: Sync each chat

**Files:**
- Create: `internal/app/chats.go` (chat lookups and saving), `internal/app/chatsync.go`
- Modify: `internal/app/maintenance.go:42-123` (`SyncResult`, `Sync`, remove `syncTask`, `agentStateOf`), `internal/app/sessions.go` (replace `LinkNewSessions`, `currentSession` with chat versions), `internal/app/linkchat.go` (use chats), `internal/app/app.go:114-136` (`LoadBoard` loads every task's chats and calls `store.RankWithChats`; a task whose chats.json cannot be read gets the note `"chats.json unreadable: <reason>"` and is ranked with no chats)
- Test: `internal/app/chatsync_test.go`; update `internal/app/sessions_test.go`, `maintenance_test.go`, `linkchat_test.go` to the chat model

**Interfaces:**
- Consumes: Tasks 1, 3, 6.
- Produces:
  - `func (app *App) loadChats(taskID string) ([]store.Chat, error)`; `func (app *App) saveChat(taskID string, chat store.Chat) error` (replace by ID, add when new); `func (app *App) chatByID(taskID, chatID string) (store.Task, store.Chat, error)`.
  - `type ChatTurn struct { Task store.Task; Chat store.Chat }`
  - `SyncResult` becomes `{ Changed int; NowWaiting []ChatTurn; FinishedTurns []ChatTurn }`.
  - `func (app *App) discoverChats(task store.Task, chats []store.Chat) []store.Chat` — today's automatic linking, per directory.
  - `func (app *App) syncChat(task *store.Task, chat *store.Chat, snapshot stateSnapshot, liveInDirectory int) chatSyncOutcome`
  - `func (app *App) setChatNeed(task *store.Task, chat *store.Chat, needs bool)` — the only place `chat.NeedsMe` turns on; turning it on also sets `task.Parked = false` (spec 6.5 "Parking keeps today's rule") and logs `chat_needs_you`.

Rules (spec 6.2 "What a chat is across sessions", 6.5):
- Discovery looks at every distinct `Directory` of the task's live chats plus `task.Worktree` with `ChatIndex.ChatsRecording`. An unknown session: if a live chat in that directory has a session that is not running (`isSessionRunning` false and transcript not written in the last 3 minutes) and the new session's first activity is after that chat's `LastActivity` → continuation (append old id to `PreviousSessions`, take the new `SessionID`, log `chat_continued`); else a new sub-chat named from `ChatInfo.Title` (else `"chat " + first 8 of id`), `ParentChat` = main's ID, `Surface` = main's, log `chat_found`.
- State: `chat.State`/`WaitingFor` from `stateOf`; `LastActivity` from the transcript when newer.
- A chat moving to `working` clears `NeedsMe` (the person typed); moving to `blocked` calls `setChatNeed(true)` and sets `StatusLine` from the transcript's last agent text.
- A finished turn: transcript `LastActivity` after `chat.ReadingBasedOn` and `summary.WaitingOnUser` → `FinishedTurns`; `StatusLine` takes the last agent text as a first status (as today).
- When `AutoSummary` is off, a finished turn calls `setChatNeed(true)` directly (today's behaviour) and is in `NowWaiting`.
- Saves go to chats.json only; `task.json` is saved only when `Parked` changed.

- [ ] **Step 1: Write the failing tests**

```go
func TestClearContinuesTheSameChat(t *testing.T)          // chat c1 session s1 ended; transcript s2 in same dir, later -> c1.SessionID "s2", PreviousSessions ["s1"]
func TestASecondAgentBecomesASubChat(t *testing.T)        // s1 still running (fake ps lists it) + new s2 -> new chat c2, ParentChat "c1", Name from AI title
func TestBlockedChatNeedsYouAndUnparks(t *testing.T)      // parked task, claude agents says blocked -> chat NeedsMe, task.Parked false
func TestTypingClearsTheNeed(t *testing.T)                // chat NeedsMe, state now working -> NeedsMe false
func TestFinishedTurnIsReported(t *testing.T)             // end_turn after ReadingBasedOn -> one FinishedTurns entry with that chat
func TestSyncLeavesTaskJSONAloneWhenNothingParked(t *testing.T) // task.json mtime unchanged after a sync that only changed chat state
func TestUnreadableChatsFileKeepsTheTaskAndTheFile(t *testing.T) // chats.json = "{": LoadBoard lists the task, Notes[id] starts "chats.json unreadable"; after Sync the file is still "{"   (Review Focus 2)
```

- [ ] **Step 2: Run** — `go test ./internal/app/ -run 'Clear|SubChat|Blocked|Typing|Finished|LeavesTask' -v` → FAIL

- [ ] **Step 3: Implement; port the old session/sync/linkchat tests to chats (same behaviours, chat assertions)**

- [ ] **Step 4: Run** — `go test ./internal/app/ -v` → PASS

- [ ] **Step 5: Commit** — `git commit -m "Sync every chat of a task: state, new sessions and finished turns"`

---

### Task 8: Readings and alerts per chat

**Files:**
- Modify: `internal/app/summary.go` (readings per chat), `internal/app/notify.go` (keys and agent alerts), `internal/app/update.go` (`StatusAt`)
- Test: `internal/app/summary_test.go`, `internal/app/notify_test.go` (port to chats, add the cases below)

**Interfaces:**
- Consumes: Task 7.
- Produces:
  - `func (app *App) ReadFinishedTurn(ctx context.Context, task store.Task, chat store.Chat) (Reading, error)` — input adds a line `Chat: <name>` after the task line.
  - `func (app *App) applyChatReading(taskID, chatID string, reading Reading, basedOn time.Time, event string) (store.Task, store.Chat, error)` — refuses when the chat's `ReadingBasedOn` is after `basedOn`; writes `StatusLine`, `NextAction`, `WhoseMove`, `WaitingOn`, `CheckBackAt` (from `CheckBackMinutes`), and `setChatNeed(true)` for `me`, `NeedsMe=false` for `others`/`agent`; sets `ReadingBasedOn = basedOn`.
  - `Summarize(ctx, id)` reads the task's main chat.
  - `LogUpdate` and `EditTask` (when `NextAction` changes) set `task.StatusAt = app.Now()`.
  - `func waitingNotification(turn ChatTurn) Notification` — `Key: taskID + ":" + chatID + ":waiting:" + chat.LastActivity RFC3339Nano`; `Subtitle: task title + ": your move"` (+ `" (" + chat name + ")"` when the task has ≥ 2 live chats).
  - Woken alerts now also cover chats: a chat whose `CheckBackAt` passed → key `taskID:chatID:woke:<time>`, subtitle `"<task> (<chat>): time to check back"`.
  - A chat with `Surface == "orca"` gets no "your move" desktop alert (Orca already alerts on desktop and phone; spec 6.10); check-back alerts still go out.

- [ ] **Step 1: Write the failing tests**

```go
func TestReadingLandsOnTheChat(t *testing.T)             // finished turn on c2; reading "me" -> c2 NeedsMe, NextAction set; task.json NextAction unchanged
func TestReadingCheckBackIsPerChat(t *testing.T)         // reading others + 15 min on c2 -> c2.CheckBackAt == testNow+15m; task.WakeAt nil
func TestStaleChatReadingIsRefused(t *testing.T)         // c2.ReadingBasedOn after basedOn -> error, chat unchanged
func TestAlertNamesTheChatWhenThereAreSeveral(t *testing.T) // 2 live chats -> Subtitle "Track 860: your move (api fix)"
func TestOrcaChatsGetNoYourMoveAlert(t *testing.T)       // Surface orca, reading me -> no notification sent
func TestChatCheckBackAlertsOnce(t *testing.T)           // two refreshes after CheckBackAt -> exactly one notification
func TestPlainWordUpdateStampsStatusAt(t *testing.T)     // LogUpdate -> task.StatusAt == testNow
```

- [ ] **Step 2: Run** — `go test ./internal/app/ -run 'Reading|Alert|Orca|CheckBack|StatusAt' -v` → FAIL

- [ ] **Step 3: Implement**

- [ ] **Step 4: Run** — `go test ./internal/app/ -v` → PASS

- [ ] **Step 5: Commit** — `git commit -m "Read and alert per chat, and leave agent alerts to Orca for chats in Orca"`

---

### Task 9: Surfaces and opening a chat

**Files:**
- Create: `internal/app/surface.go`, `internal/app/surface_tmux.go`, `internal/app/surface_orca.go`
- Modify: `internal/app/resume.go` (Resume opens the main chat; remove `planWindow`'s fresh-start branch, `isResumable`, `freshChatPlan` use on open), `internal/app/linkchat.go` (`OpenChat` → `OpenPickedChat`), `internal/tmux/tmux.go` (`WindowSpec.ChatID`, `ChatOption = "@taskdeck_chat"`, `FindChatWindow`), `internal/config/config.go` (`Surface string json:"surface"`, `OrcaBin string json:"orca_bin"` default `/Applications/Orca.app/Contents/Resources/bin/orca`), `internal/app/app.go`
- Test: `internal/app/surface_test.go`; update `resume_test.go`, `linkchat_test.go`, `internal/tmux/tmux_test.go`

**Interfaces:**
- Consumes: Tasks 4, 5, 7.
- Produces:
  - `type Surface interface { Name() string; Open(ctx context.Context, task store.Task, chat store.Chat, startCommand []string, focus bool) (string, error); Close(ctx context.Context, task store.Task, chat store.Chat) error; IsOpen(ctx context.Context, task store.Task, chat store.Chat) bool }` — `Open` focuses the chat's existing terminal or runs `startCommand` in a new one; returns a one-line description.
  - `func (app *App) surfaceFor(ctx context.Context, chat store.Chat) Surface` — `chat.Surface` when available; an Orca chat with Orca unreachable → tmux.
  - `func (app *App) defaultSurface(ctx context.Context) Surface` — config `surface`: `"orca"`, `"tmux"`, or `""`/`"auto"` → Orca when `app.Orca.Reachable` (cached 30 seconds), else tmux.
  - `func (app *App) OpenChat(ctx context.Context, taskID, chatID string, focus bool) (ResumeResult, error)` — refuses with today's "open outside this workspace" error when `isSessionRunning` and the surface does not have it open; otherwise `Open` with `WithChatEnvironment(task, chat, agent.ResumeCommand(sessionID))`; unparks; clears a passed task wake time; logs `open_chat`.
  - `func (app *App) startChat(ctx context.Context, task store.Task, chat store.Chat, firstPrompt string, focus bool) error` — saves the chat (with a new session id when it has none), then `surfaceFor(chat).Open` with `WithChatEnvironment(task.ID, chat.ID, agent.StartCommand(chat.SessionID, firstPrompt))`; logs `chat_started`. Used by Tasks 10 and 11.
  - `Resume(ctx, id)` → `OpenChat(ctx, id, main.ID, true)` for code tasks with a main chat; a code task with no chat gets a main chat `c1` named `"main"` in `task.WorkDir()` on the default surface, started with an empty prompt; non-code tasks unchanged.
  - `OpenPickedChat(ctx, taskID, sessionID)` — a session already a chat of the task → open it; else add it as a new sub-chat, then open.
  - tmux surface: one window per chat, tagged `@taskdeck_id` and `@taskdeck_chat`; an old window with no chat tag counts as the main chat's.
  - Orca surface: `IsOpen` = a terminal in `chat.Directory` whose title is `chat.Name + " · taskdeck"` (or the field Task 5 Step 0 found); `Open` → `SwitchTo` it, else `CreateTerminal(chat.Directory, chat.Name+" · taskdeck", command)` then `SwitchTo` when `focus`; `Close` → `CloseTerminal`.
  - Board gets a problem line `"Orca not reachable; using tmux"` when config `surface` is `"orca"` and Orca is unreachable.

- [ ] **Step 1: Write the failing tests**

```go
func TestOpenMainChatResumesInTmux(t *testing.T)            // tmux surface: the new-window command runs "env TASKDECK_CHAT=<id>/c1 … --resume s1"; window tagged @taskdeck_chat c1
func TestResumeWithoutAChatStartsMain(t *testing.T)         // code task, no chats -> chats.json gets c1 "main", command has "--session-id"
func TestOpenSubChatGetsItsOwnWindow(t *testing.T)          // c1 window exists; opening c2 creates a second window tagged c2
func TestOpenOrcaChatCreatesTerminalAndSwitches(t *testing.T) // fake orca: no terminal -> "terminal create --worktree path:<dir> --title 'api fix · taskdeck'" then "terminal switch"
func TestOpenOrcaChatFocusesExistingTerminal(t *testing.T)  // terminal list has the title -> only "terminal switch"
func TestOrcaUnreachableFallsBackToTmux(t *testing.T)       // orca status fails -> tmux new-window; board problem "Orca not reachable; using tmux" when config surface "orca"   (Review Focus 1)
func TestOpeningAnOldLongChatStillResumes(t *testing.T)     // 500 messages, 10 days old -> --resume, never --session-id
func TestOpenRefusesAChatRunningElsewhere(t *testing.T)     // ps lists the session, surface has no terminal -> error mentions "open outside this workspace"
```

- [ ] **Step 2: Run** — `go test ./internal/app/ ./internal/tmux/ -run 'Open|Orca|Surface' -v` → FAIL

- [ ] **Step 3: Implement; port resume and linkchat tests**

- [ ] **Step 4: Run** — `go test ./... ` → PASS

- [ ] **Step 5: Commit** — `git commit -m "Open each chat on its surface, Orca or tmux, and always resume"`

---

### Task 10: New chat, handoff, retire, restore

**Files:**
- Create: `internal/app/chatflows.go`, `internal/app/firstprompt.go`
- Test: `internal/app/chatflows_test.go`

**Interfaces:**
- Consumes: Tasks 4, 5, 7, 9.
- Produces:
  - `type NewChatRequest struct { Caller Caller; Name string; SameWorktree bool; Agent string; Brief string; Focus bool }`
  - `func (app *App) NewChat(ctx context.Context, request NewChatRequest) (store.Chat, string, error)` — returns the chat and a one-line message.
  - `type HandoffRequest struct { Caller Caller; Brief string; FromAgent bool }`
  - `func (app *App) Handoff(ctx context.Context, request HandoffRequest) (store.Chat, string, error)`
  - `func (app *App) RetireChat(ctx context.Context, taskID, chatID string, closeTerminal bool) error`; `func (app *App) RestoreChat(taskID, chatID string) error`; `func (app *App) ToggleChatNeed(taskID, chatID string) (store.Chat, error)`
  - Uses Task 9's `startChat` to start every new chat.
  - `func FirstPrompt(task store.Task, chat store.Chat, briefPath string, glossaryPaths []string) string`
  - `func GlossaryPaths(directory string) []string` — existing absolute paths among `GLOSSARY-MAP.md`, `GLOSSARY.md`, `docs/adr` under `directory`, in that order.
  - `func (app *App) writeChatBrief(ctx context.Context, task store.Task, chat store.Chat) (string, error)` — today's brief prompt fed from this chat's transcript.

`FirstPrompt` text (exact):

```
You are working on taskdeck task "<task title>"<" (ticket <KEY>)" when Ticket is set> as the chat "<chat name>".
Start by reading the brief: <brief path>
Shared language: <path>, <path>          ← this line only when glossaryPaths is not empty
Then reply with your plan in two lines and wait for my go-ahead.
```

Rules (spec 6.6):
- `NewChat`: name required; `SameWorktree` → `Directory = caller.Chat.Directory`, same branch; otherwise branch from the caller's branch (`git -C <dir> rev-parse --abbrev-ref HEAD` when `Branch` is empty): Orca surface → `app.Orca.CreateWorktree` with the repo id matched from `Repos` by the repo root of the caller's directory, `ParentPath` = the task's main chat's `Directory` (spec 6.4: a child of the task's main workspace, even when a sub-chat asks), `BaseBranch = caller branch`, `Name = Slug(chat name)`, `DisplayName = chat name`; tmux → `git -C <repoRoot> worktree add <repoRoot>-<Slug(task title)>-<Slug(name)> -b <Slug(task title)>-<Slug(name)> <caller branch>`. Brief saved to `BriefsDir/<chatID>.md`; `ParentChat = caller chat`; `Surface` = caller chat's surface when available, else default; then `startChat` with `WithChatEnvironment` and `agent.StartCommand(NewSessionID(), FirstPrompt(…))`; log `chat_new`.
- An empty brief is refused: `write a short brief for the new chat (goal, done, next action, open questions, key files)`.
- `Handoff`: brief from the request, or `writeChatBrief` when empty; the new chat goes in the caller's directory with name `caller name + " (2)"` (then `(3)` …), `Main = caller.Main`; it is saved and started first; then the caller is retired (`Main = false`); the caller's terminal is closed only when `!FromAgent`. Message when `FromAgent`: `Handed off to "<new name>". This chat is retired; close it when you're done reading.`
- `RetireChat` never touches the worktree; refuses to retire the only live chat of a code task: `a code task needs one live chat; hand off instead`.
- `RestoreChat` clears `Retired`/`RetiredAt`; it does not make it main.
- `ToggleChatNeed` flips through `setChatNeed`.

- [ ] **Step 1: Write the failing tests**

```go
func TestNewChatInItsOwnWorktreeOnTmux(t *testing.T)       // git worktree add <root>-<task>-api-fix -b <task>-api-fix feature; chat Directory that path, ParentChat "c1"
func TestNewChatInOrcaIsAChildWorkspace(t *testing.T)      // caller is sub-chat c2 -> orca worktree create … --parent-worktree path:<main chat dir> --base-branch <c2 branch> --name api-fix
func TestNewChatSameWorktree(t *testing.T)                 // no git/orca worktree command; Directory == caller's
func TestNewChatNeedsABrief(t *testing.T)                  // Brief "  " -> error contains "write a short brief"
func TestFirstPromptPointsAtBriefAndGlossary(t *testing.T) // temp dir with GLOSSARY.md + docs/adr -> line "Shared language: <dir>/GLOSSARY.md, <dir>/docs/adr"
func TestFirstPromptWithoutGlossaryHasNoSharedLanguageLine(t *testing.T)
func TestHandoffFromTheAgentNeverClosesItsTerminal(t *testing.T) // FromAgent -> new chat saved+started, caller Retired, no "kill-window"/"terminal close" command run   (Review Focus 5)
func TestHandoffFromThePersonClosesTheOldTerminal(t *testing.T)  // FromAgent false -> close command issued after the start command
func TestHandoffKeepsMain(t *testing.T)                    // caller Main -> new chat Main, caller not
func TestCannotRetireTheLastLiveChat(t *testing.T)
func TestRetireLeavesTheWorktree(t *testing.T)             // no "worktree remove"/"worktree rm" command
```

- [ ] **Step 2: Run** — `go test ./internal/app/ -run 'NewChat|FirstPrompt|Handoff|Retire' -v` → FAIL

- [ ] **Step 3: Implement `chatflows.go` and `firstprompt.go`**

- [ ] **Step 4: Run** — `go test ./internal/app/ -v` → PASS

- [ ] **Step 5: Commit** — `git commit -m "Split work into new chats, hand off, retire and restore chats"`

---

### Task 11: A new task from a chat

**Files:**
- Modify: `internal/app/add.go` (`AddRequest` gains `Base`, `Brief`, `SplitFrom`, `Caller *Caller`), `internal/app/code.go` (`addCodeTask` creates the main chat through surfaces), `internal/config/config.go` (`BaseBranches map[string]string json:"base_branches,omitempty"`)
- Create: `internal/app/base.go`
- Test: `internal/app/base_test.go`, `internal/app/add_test.go`, `internal/app/code_test.go`

**Interfaces:**
- Consumes: Tasks 5, 9, 10.
- Produces:
  - `func (app *App) resolveBase(ctx context.Context, repoRoot, requested string) (base string, source string, err error)` — order (spec 6.6): `requested`; Orca repo `BaseRef` (repo matched by path); `config.BaseBranches[repoRoot]`; `git -C <repoRoot> symbolic-ref --short refs/remotes/origin/HEAD` with `origin/` stripped; error `no base branch for <repo>; pass --base`.
  - Code tasks: worktree as today but `git worktree add <path> -b <branch> <base>` (tmux) or `Orca.CreateWorktree` with `NoParent` (Orca); main chat `c1` named `"main"`; started with the brief when given (`FirstPrompt`), else today's investigation prompt or no prompt.
  - From a chat: repo defaults to the caller chat's repo root; `SplitFrom = caller task ID`; the message names the base and where it came from: `"added <title> on <branch> from <base> (<source>)"`.

- [ ] **Step 1: Write the failing tests**

```go
func TestBaseFlagWins(t *testing.T)                     // requested "main" -> ("main","--base")
func TestBaseFromOrcaThenConfigThenRemote(t *testing.T) // three subtests, each source alone -> its value and source name
func TestNoBaseIsAnError(t *testing.T)                  // all empty -> error contains "pass --base"
func TestTaskFromAChatRecordsWhereItCameFrom(t *testing.T) // Caller set -> new task SplitFrom == caller task id, Repo == caller repo root
func TestCodeTaskStartsItsMainChat(t *testing.T)        // chats.json has c1 "main" Main, session id in the start command
```

- [ ] **Step 2: Run** — `go test ./internal/app/ -run 'Base|TaskFrom|CodeTaskStarts' -v` → FAIL

- [ ] **Step 3: Implement**

- [ ] **Step 4: Run** — `go test ./internal/app/ -v` → PASS

- [ ] **Step 5: Commit** — `git commit -m "Create tasks from a chat on the repo's base branch"`

---

### Task 12: Orca write-back and one background worker

**Files:**
- Create: `internal/app/writeback.go`, `internal/app/lock.go`
- Modify: `internal/app/notify.go` (`RefreshHome`), `internal/app/maintenance.go` (`Done` sets Orca status), `internal/store/task.go` (`OrcaWritten` field)
- Test: `internal/app/writeback_test.go`, `internal/app/lock_test.go`

**Interfaces:**
- Consumes: Tasks 3, 5, 8.
- Produces:
  - Task gains `OrcaWritten map[string]OrcaFields json:"orca_written,omitempty"` keyed by worktree path; `type OrcaFields struct { Comment string json:"comment"; UnreadFor string json:"unread_for,omitempty" }` (in `store`).
  - `func (app *App) writeBackToOrca(ctx context.Context, task *store.Task, chats []store.Chat)` — for each distinct `Directory` of live chats with `Surface == "orca"`: comment = `ShownStatus` status, plus `" · next: " + next` when next is set; written only when different from `OrcaWritten[path].Comment`; unread set (`--unread`) when a chat in that directory newly needs the person, keyed by `chatID + "@" + LastActivity` in `UnreadFor`, never re-set for the same key; never calls `--read`.
  - `Done` → `SetWorktree(path, WorkspaceStatus "completed")` for each Orca chat directory of the task.
  - `func (app *App) holdBackgroundWork() bool` — `syscall.Flock(LOCK_EX|LOCK_NB)` on `<home>/background.lock`, file kept open in `App.backgroundLock`; true while held.
  - `func (app *App) ReleaseBackgroundWork()`
  - `RefreshHome`: when `holdBackgroundWork()` is false it only loads the board (no sync, readings, alerts, write-back, tmux option); when true, as today plus `writeBackToOrca` for each task with Orca chats.

- [ ] **Step 1: Write the failing tests**

```go
func TestCommentWrittenOnlyWhenItChanges(t *testing.T)   // two refreshes, same status -> one "worktree set … --comment" command
func TestUnreadSetOncePerNeed(t *testing.T)              // chat needs you -> one "--unread"; next refresh none; new need (new LastActivity) -> one more
func TestNeverMarksRead(t *testing.T)                    // no "--read" in any command
func TestDoneMarksOrcaWorkspaceCompleted(t *testing.T)   // "--workspace-status completed"
func TestOnlyOneProcessDoesBackgroundWork(t *testing.T)  // app A holds; app B (same home) holdBackgroundWork false; A.Release -> B true
func TestRefreshWithoutTheLockSkipsSync(t *testing.T)    // B refresh: no "claude agents" command, board still loads
```

- [ ] **Step 2: Run** — `go test ./internal/app/ -run 'Comment|Unread|Read|Completed|BackgroundWork|WithoutTheLock' -v` → FAIL

- [ ] **Step 3: Implement**

- [ ] **Step 4: Run** — `go test ./internal/app/ -v` → PASS

- [ ] **Step 5: Commit** — `git commit -m "Write task status into Orca, and let one process do background work"`

---

### Task 13: CLI verbs and the agent skill

**Files:**
- Modify: `main.go` (usage text and dispatch)
- Create: `internal/app/skill.go`, `internal/app/skill/SKILL.md` (embedded with `//go:embed`)
- Test: `main_test.go`, `internal/app/skill_test.go`

**Interfaces:**
- Consumes: Tasks 4, 10, 11.
- Produces verbs (spec 6.6), each resolving the caller with `ResolveCaller(os.Getenv("TASKDECK_CHAT"), cwd, --task)` and printing `Caller.Assumed` first when set:
  - `taskdeck chat new --name <name> [--same-worktree] [--agent claude] [--task <id>] --brief -|<file>`
  - `taskdeck chat retire <chat> [--task <id>]`, `taskdeck chat restore <chat> [--task <id>]`, `taskdeck chat list [--task <id>]` (one line per chat: id, name, state, main/retired, directory)
  - `taskdeck task new --title <t> [--ticket KEY] [--kind code] [--repo <path>] [--base <ref>] --brief -|<file>`
  - `taskdeck handoff [--task <id>] --brief -|<file>` (`FromAgent` = `TASKDECK_CHAT` is set and names the caller)
  - `taskdeck update "<words>"` with no id uses the caller's task.
  - `taskdeck skill install` — writes the embedded SKILL.md to `~/.claude/skills/taskdeck/SKILL.md` and `~/.agents/skills/taskdeck/SKILL.md` (creating folders), printing each path; `func InstallSkill(userHome string) ([]string, error)`.
- `--brief -` reads stdin; `--brief <file>` reads the file.

SKILL.md (exact):

```markdown
---
name: taskdeck
description: Split work into new chats, start new tasks, or hand this chat off, through the taskdeck command. Use only when the person asks to split work, start a separate ticket, or start fresh.
---

# taskdeck

You are running inside a taskdeck task. taskdeck keeps the person's tasks and the chats that work on them.

Only act when the person asks. Never split work or hand off on your own.

## Write the brief yourself

Every command below takes a brief on stdin. Write it from what you know, short (at most 15 lines):
Goal, Done so far, Next action, Open questions, Key files. Never paste the conversation.

## Commands

- New chat for part of this task, in its own worktree branched from yours:
  `taskdeck chat new --name "<short name>" --brief - <<'EOF' … EOF`
  Add `--same-worktree` when the person wants it in this folder.
- New task for a separate ticket:
  `taskdeck task new --title "<title>" --ticket <KEY> --brief - <<'EOF' … EOF`
  If this repo's instructions say pull requests target a branch other than the default one, pass `--base <that branch>`.
- Hand this chat off to a fresh chat (when the person says start fresh, or this chat is too long):
  `taskdeck handoff --brief - <<'EOF' … EOF`
- Record what happened on the task: `taskdeck update "<plain words>"`.

Each command prints what it did; tell the person in one line.
```

Each verb is split into a parser in `main.go` that returns plain values (tested in `main_test.go`, like today's `parseCommandLine`) and an app call already tested in Tasks 10 and 11: `parseChatNew(arguments []string, stdin io.Reader) (chatNewArguments, error)` with `chatNewArguments{Name, Agent, TaskID, Brief string; SameWorktree bool}`; `parseTaskNew(arguments []string, stdin io.Reader) (app.AddRequest, error)`; `parseHandoff(arguments []string, stdin io.Reader) (taskID, brief string, err error)`; `readBrief(value string, stdin io.Reader) (string, error)`.

- [ ] **Step 1: Write the failing tests**

```go
func TestParseChatNewReadsTheBriefFromStdin(t *testing.T) // ["--name","api fix","--brief","-"], stdin "Goal: x" -> Name "api fix", Brief "Goal: x"
func TestParseChatNewReadsTheBriefFromAFile(t *testing.T) // --brief <temp file> -> its content
func TestParseChatNewNeedsAName(t *testing.T)             // no --name -> error contains "--name"
func TestParseTaskNewPassesBase(t *testing.T)             // --title t --base main --brief - -> AddRequest.Base "main", Kind "code" by default
func TestParseUpdateWithOnlyWordsHasNoID(t *testing.T)    // ["shipped it"] -> id "", text "shipped it" (main then resolves the caller)
func TestInstallSkillWritesBothPlaces(t *testing.T)       // app package; temp home -> both files exist, content starts with "---\nname: taskdeck"
```

- [ ] **Step 2: Run** — `go test . ./internal/app/ -run 'ChatNew|TaskNew|UpdateWithoutID|InstallSkill' -v` → FAIL

- [ ] **Step 3: Implement; update the usage text with the new verbs**

- [ ] **Step 4: Run** — `go test ./... ` → PASS

- [ ] **Step 5: Commit** — `git commit -m "Add chat, task new and handoff commands, and a skill that teaches agents to use them"`

---

### Task 14: `taskdeck rpc`

**Files:**
- Create: `internal/rpc/rpc.go`, `internal/rpc/view.go`
- Modify: `main.go` (`rpc` verb)
- Test: `internal/rpc/rpc_test.go`

**Interfaces:**
- Consumes: Tasks 3, 8, 9, 10, 12 (through an interface, so tests use a fake).
- Produces:
  - `type Engine interface { Refresh(ctx context.Context) (app.Board, error); OpenChat(ctx, taskID, chatID string) (string, error); NewChat(ctx, taskID, name string, sameWorktree bool, brief string) (string, error); RetireChat(ctx, taskID, chatID string) error; RestoreChat(ctx, taskID, chatID string) error; ToggleChatNeed(ctx, taskID, chatID string) error; NewTask(ctx, request app.AddRequest) (string, error); UpdateTask(ctx, taskID, words string) (string, error); ParkTask(ctx, taskID, note string) (string, error); DoneTask(ctx, taskID string) (string, error); EditTask(ctx, taskID string, request app.EditRequest) (string, error); Handoff(ctx, taskID, chatID, brief string) (string, error); TaskCard(ctx, taskID string) (CardView, error); OpenAssistant(ctx) error; ClearAssistant(ctx) error }`
  - `func Serve(ctx context.Context, engine Engine, input io.Reader, output io.Writer, refreshEvery time.Duration) error`
  - Wire format, one JSON object per line: request `{"id": <int>, "method": "<name>", "params": {…}}`; response `{"id": <int>, "result": …}` or `{"id": <int>, "error": {"message": "…"}}`; push `{"method": "board.changed", "params": <BoardView>}`.
  - Methods: `board.get`, `task.get`, `chat.open`, `chat.new`, `chat.retire`, `chat.restore`, `chat.toggleNeed`, `task.new`, `task.update`, `task.park`, `task.done`, `task.edit`, `handoff`, `assistant.open`, `assistant.clear`, `hint.refresh`.
  - `type BoardView struct { NeedsYou int; Problems []string; Sections []SectionView }`, `type SectionView struct { Title string; Count int; Rows []RowView }`, `type RowView struct { Kind string /* "task"|"chat" */; Number int /* 1-9, 0 = none */; TaskID, ChatID, TaskKind, Title, Hint, Reason, Group string }`, `type CardView struct { TaskID, Title, Kind, Ticket, Why, Summary, Status, Next, Due string; Priority int; Recent []string; Chats []ChatView }`, `type ChatView struct { ID, Name, State, Status, Directory string; Main, Retired, NeedsYou bool }`.
  - `func BoardViewOf(board app.Board) BoardView` — rows in the same order and numbering as the terminal home.
  - Serve refreshes every `refreshEvery` (5 seconds from `main.go`) and on `hint.refresh`; it pushes `board.changed` only when the encoded `BoardView` differs from the last one sent.

- [ ] **Step 1: Write the failing tests**

```go
func TestBoardGetReturnsRowsWithNumbers(t *testing.T)    // fake board: 1 task + 2 chat rows -> numbers 1,2,3; Kind "task","chat","chat"
func TestUnknownMethodIsAnError(t *testing.T)            // {"id":1,"method":"nope"} -> {"id":1,"error":{"message":"unknown method nope"}}
func TestBoardChangedIsPushedOnlyOnChange(t *testing.T)  // two refreshes, same board -> one push; board changes -> second push
func TestHintRefreshRefreshesAtOnce(t *testing.T)        // hint.refresh -> engine.Refresh called before the next tick
func TestChatOpenCallsTheEngine(t *testing.T)            // {"method":"chat.open","params":{"task":"t","chat":"c2"}} -> fake records ("t","c2")
```

- [ ] **Step 2: Run** — `go test ./internal/rpc/ -v` → FAIL

- [ ] **Step 3: Implement `internal/rpc`, an `app`-backed `Engine` adapter in `internal/rpc/engine.go`, and the `rpc` verb**

- [ ] **Step 4: Run** — `go test ./... ` → PASS

- [ ] **Step 5: Commit** — `git commit -m "Serve the board and actions as JSON lines with taskdeck rpc"`

---

### Task 15: Chat rows and chat actions in the terminal home

**Files:**
- Modify: `internal/tui/model.go` (rows, keys), `internal/tui/view.go` (chat rows, card chats), `internal/tui/form.go` (new chat, handoff, retire confirm forms)
- Test: `internal/tui/model_test.go`, `internal/tui/height_test.go`

**Interfaces:**
- Consumes: Tasks 3, 9, 10 (`app.OpenChat`, `NewChat`, `Handoff`, `RetireChat`, `ToggleChatNeed`), `app.Board` sections with `ChatRows`.
- Produces:
  - `type homeRow struct { Ranked store.RankedTask; Chat *store.RankedChat }`; `Model.rows []homeRow`; the cursor, `selectedID` (now `"<taskID>"` or `"<taskID>/<chatID>"`), hover, 1-9 and zones (`"row:<taskID>"`, `"row:<taskID>/<chatID>"`) all work on these rows.
  - Chat rows render under their task: `"  └ " + chat name` in the title column, hint = chat `NextAction` else `StatusLine`, reason coloured like task reasons; they carry numbers like any row.
  - Keys: on a chat row `enter`/click-again opens that chat (`OpenChat(…, focus true)`), `n` → `ToggleChatNeed`, `x` → retire confirm; every other task key acts on the row's task. On any row: `s` → New chat dialog (name, same worktree yes/no, brief text), `h` → Handoff dialog (brief text, prefilled empty; empty = taskdeck writes it). Footer hints gain `s new chat  h handoff`.
  - Card: a "Chats" section listing live chats (main first): state dot, name, one-line status; `"+ N retired · v to show"` when any, and `v` toggles retired chats into the list (spec 2, "show retired"); buttons `+ Chat` and `⇢ Handoff` beside the existing ones (dropped first on small screens, after Recent and Summary, per today's `cardLevel` order).

- [ ] **Step 1: Write the failing tests**

```go
func TestChatRowsFollowTheirTask(t *testing.T)            // board with task + 2 ChatRows -> rows[1].Chat != nil, rendered line contains "└ api fix"
func TestNumberKeysReachChatRows(t *testing.T)            // press "2" -> selectedID "<task>/c2"
func TestEnterOnChatRowOpensThatChat(t *testing.T)        // fake runner sees command with "--resume s2"
func TestNOnChatRowTogglesTheChat(t *testing.T)           // chat NeedsMe flips; task.json NeedsMe unchanged
func TestXAsksBeforeRetiring(t *testing.T)                // "x" opens confirm form; "enter" retires
func TestNewChatDialogNeedsANameAndBrief(t *testing.T)    // submit empty -> form error; filled -> NewChat called with FromAgent false
func TestCardListsChats(t *testing.T)                     // card text contains "Chats", "main", "api fix"
func TestVShowsRetiredChats(t *testing.T)                 // retired "old main" hidden; after "v" the card contains it
```

Add the chat-heavy board (one task with 6 chats, 4 needing you) to `TestViewAlwaysFitsTheTerminal`'s fixtures.

- [ ] **Step 2: Run** — `go test ./internal/tui/ -v` → FAIL

- [ ] **Step 3: Implement**

- [ ] **Step 4: Run** — `go test ./internal/tui/ -v` and `go test -race ./...` → PASS

- [ ] **Step 5: Commit** — `git commit -m "Show chats that need you under their task, and add chat actions to the home screen"`

---

### Task 16: Docs, install and a live check

**Files:**
- Modify: `README.md` (tasks and chats, new verbs, surfaces, `surface`/`orca_bin`/`base_branches` settings, the skill, rpc, removal of the resume thresholds, and how to run the home in a terminal tab of an Orca folder workspace named "taskdeck" so the phone can open it — spec 6.9), `docs/claude-code-paths.md` (note `claude agents --json` as the state source)

- [ ] **Step 1: Update README.md and docs as listed**

- [ ] **Step 2: Full check**

Run: `cd ~/Documents/taskdeck && gofmt -l . && go vet ./... && go test -race ./...`
Expected: no gofmt output, vet clean, all packages PASS.

- [ ] **Step 3: Live check with a throwaway home (never the real `~/.taskdeck`)**

Run, in order: `scratch=$(mktemp -d) && go build -o "$scratch/taskdeck" . && TASKDECK_HOME="$scratch/home" "$scratch/taskdeck" doctor`; add a code task in a scratch repo; `chat new` with a brief from inside its chat folder (set `TASKDECK_CHAT`); `chat list`; `handoff --brief -`; `echo '{"id":1,"method":"board.get"}' | "$scratch/taskdeck" rpc` (Ctrl-C after the reply).
Expected: each command prints what it did; `chat list` shows `c1 main`, the new chat, and after handoff the retired chat; `board.get` returns rows with numbers. With Orca running and `surface` set to `"orca"`, the new chat appears in Orca as a child workspace of the task's workspace and its comment shows the task status.

- [ ] **Step 4: Install and migrate the real home**

Run: `cp -R ~/.taskdeck ~/.taskdeck.backup-12-28-26 && go build -o ~/.local/bin/taskdeck . && taskdeck chat list --task <a real task id> && taskdeck skill install`
Expected: the backup exists; every real task shows its main chat (and retired chats for its other sessions).

- [ ] **Step 5: Commit** — `git commit -m "Document tasks with several chats, the new commands and the Orca surface"`
