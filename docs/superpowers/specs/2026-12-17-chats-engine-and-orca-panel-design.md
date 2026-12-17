# taskdeck v2: tasks with several chats, one engine, an Orca panel

Status: design, waiting for approval (12/17/26)

## 1. Why

taskdeck is one person's home screen for "whose move is it": code tickets worked by agents,
plus email, reviews and anything else. It already ranks tasks into NEEDS YOU NOW, IN PROGRESS and
PARKED, reads finished agent turns with Haiku, takes updates in plain words, and alerts.

Three things changed what it has to be:

- **One ticket is rarely one chat.** A ticket starts with one long chat. Once the plan is clear,
  the work splits into follow-ups that each deserve a fresh agent, usually in its own worktree.
  Sometimes the split is big enough to become separate tickets. Today taskdeck links a task to
  one chat at a time.
- **Long chats should be retired, not copied.** After hours of discussion a chat carries far more
  context than the next piece of work needs. A new chat should start from a short brief plus
  the project's shared language (the `GLOSSARY.md` and `docs/adr/` that the grill-with-docs skill
  writes), never from a copy of the whole conversation.
- **It should be more than a terminal, and it should reach the phone.** The owner and some
  teammates want a nicer UI than a TUI and want to follow work from their phones. Orca (which
  they already use for worktrees) has a plugin system with real sidebar panels and a phone app;
  Rex cannot draw custom panes yet (see 4).

Success: working in Orca, the owner sees every task at a glance in an Orca sidebar panel, clicks
into any chat, asks an agent to split work and sees the new chats appear under the task, retires
long chats through a handoff, and sees the same structure and pings on the phone through Orca's
app. The terminal home keeps working everywhere else.

## 2. What the person sees

### Home (same list in the Orca panel and the terminal home)

```
 NEEDS YOU NOW · 3
 1  PSUP-2380 delivery day       2 of 4 chats need you
 2    └ api fix                  asks: run the one-off on UAT?
 3    └ sync backfill            done · PR #44,812 ready
 4  Reply to Priya               check-back time passed
 IN PROGRESS · 2
 5  PSUP-3121 driver link        3 chats · 1 working
 6  Track+ SMS                   waiting on CircleCI · back 15:30
 PARKED · 4
 ...
```

- A task is one row. A chat that needs the person gets its own indented row under its task, so
  attention is never hidden inside a task. Chats that don't need the person fold into the task
  row's summary ("3 chats · 1 working").
- Numbers 1-9 go on every visible row, chat rows included, top to bottom.
- Enter or click on a task row opens the task's main chat (code) or its card (non-code). Enter or
  click on a chat row opens that chat.
- The card for the selected task lists all its chats (main first, then sub-chats, retired ones
  hidden behind a "show retired" toggle), each with its state and a one-line summary.

### Splitting work (one ticket, several chats)

In the main chat the person says "split this: the API fix and the backfill, new worktrees". The
agent writes a short brief for each and runs `taskdeck chat new` twice (taught by a taskdeck
skill). taskdeck creates each worktree from the main chat's branch, starts the agent with the
brief, files the chat under the task, and in Orca shows it as a child workspace of the task's
workspace. The new rows appear on home. The person can do the same by hand from the card
("New chat").

### New tickets

The agent runs `taskdeck task new --title … --ticket PSUP-3200 --brief -` for each. Each becomes
its own task on home with its own main chat.

### Handoff ("start from scratch")

The person asks the agent to hand off, or presses Handoff on the chat. The agent writes the brief;
taskdeck starts a fresh chat in the same worktree with that brief and the glossary pointers,
marks the old chat retired (hidden, transcript kept, can be brought back), and closes its terminal.

### Phone

Orca's phone app lists workspaces with agent status and pushes when an agent finishes. taskdeck
writes into Orca's own fields (a task's workspace and its child workspaces, the status comment,
the unread dot), so the phone shows taskdeck's structure without a taskdeck phone app. The
terminal home also runs in a terminal tab of an Orca "taskdeck" folder workspace, so the full
list, non-code tasks included, can be opened on the phone as a terminal.

## 3. Goals, non-goals, anti-goals

Goals:

- A task holds several chats: one main chat and any number of sub-chats; chats can be retired.
- Agents can create sub-chats and new tasks through a taskdeck command, with a brief.
- Handoff starts a fresh chat from a brief plus glossary pointers and retires the old chat.
- One engine (Go) serves every face; faces only display and send requests.
- An Orca plugin: a sidebar panel showing home, card and actions, driven by mouse and keys; clicks
  open chats; sub-chats are child workspaces; Orca's fields mirror taskdeck's view for the phone.
- The terminal home shows the same list with chat rows and keeps working in plain terminals.
- Not tied to Claude: agents sit behind an adapter. Claude is the only adapter built now.

Non-goals (this project):

- A Rex face beyond what exists today. Rex extras (session per task, floating home, pickers) are
  phase 3 with their own design. A Rex custom pane is blocked on Rex (see 4).
- A taskdeck phone app, or taskdeck panels on Orca's phone app.
- Copying full conversations into new chats (`/fork`) as the way to split work.
- Supervised multi-agent orchestration (Orca's orchestration, Claude agent teams). The person
  drives each chat.
- Adapters for Codex or other agents (the interface must allow them; none is built).
- Packaging taskdeck for teammates (an install story and a plugin catalog come after phase 2).

Anti-goals (would make this a failure even if it works):

- A two-level home where a chat needing the person is only visible after opening its task.
- taskdeck and Orca fighting over the same field, or taskdeck guessing agent state that Orca or
  Claude already reports exactly.
- Breaking the current daily flow during the move: existing tasks, chats, park, done, updates,
  ✦ Ask, alerts and 1-9 must keep working after migration.
- Claude-only assumptions in the engine's core types.

## 4. Facts this design rests on (checked 12/15/26 to 12/17/26)

Orca (installed 1.4.237; latest release 1.4.312 of 12/16/26):

- Plugins exist in current Orca and are "alpha". A plugin can contribute a sidebar panel
  (`sandboxed-ui`, HTML or TSX "components"), and a `trusted-worker` Node process that can call
  the host API. Panels talk to their own worker with `plugin.request` and receive
  `orca.panels.post` messages. Panels close when hidden unless `whenHidden: "keep"`.
- Host API methods used here (worker surface unless noted): `workspace.list` (with status),
  `workspace.create` (new worktree, optional agent), `workspace.open`, `workspace.rename`,
  `terminal.create`, `terminal.list`, `terminal.focus`, `terminal.close`, `terminal.read`,
  `agent.launch`, `agent.resume`, `agents.list` (worker and panel), `notifications.show`,
  `statusBar.update`; events `agent.status.changed` (working, blocked, waiting, done),
  `workspace.changed`, `workspace.created`, `workspace.removed`; hook `agent.launch.before`
  (may change the command and env). Each method has a "since" host API minor version.
- Installed Orca 1.4.237 has no `orca plugin` command: it must be updated.
- The `orca` CLI (also usable from Go) covers the same actions: `worktree ps/list/create/set`
  (`--parent-worktree`, `--comment`, `--workspace-status`, `--unread`), `terminal create/list/
  switch/close/read`, `agent launch`. Selectors: `id:<repoId>::<path>`, `path:`, `branch:`.
- Orca only tracks agents started in its own terminals (its Claude hooks need `ORCA_*`
  variables). A Claude background session is invisible to Orca.
- Orca's phone app shows every workspace with agent status, live terminals (with input),
  desktop browser tabs, and pushes when an agent finishes. It does not document plugin panels.

Rex (installed 1.0.1): block plugins exist only on the nightly channel, are undocumented, and
Rex's apps show "Unsupported block" for any block kind they have no built-in renderer for. Today
Rex offers terminal panes, floating panes, command-palette pickers, key modes, Lua actions,
events and per-tab program status.

Claude Code (installed 2.1.349): reports its own state to terminals with OSC 7501; `claude agents
--json --all` lists sessions with `state` (working, blocked, done, failed, stopped), `status`
and `waitingFor`; `--session-id <uuid>` starts a chat with a chosen id; `--resume <id>` resumes.

## 5. Approaches considered

- **A. Orca first (chosen).** One engine plus an Orca plugin as the main UI, terminal home kept,
  Rex extras later. Only Orca can host a graphical panel today, it already has a phone app with
  push, and teammates can install plugins from a Git catalog. Costs: Orca's plugin system is
  alpha and may change; everyone must update Orca; the panel is TypeScript beside Go.
- **B. Rex first.** Engine plus the terminal home with Rex glue. Most keyboard-centric, but the
  UI stays a terminal UI, Rex's phone app has no push yet, and Rex is at 1.0.
- **C. Terminal only.** Cheapest; delivers neither the graphical UI nor the phone.

The owner chose A, built in three phases: engine and terminal home, then the Orca plugin, then
Rex extras.

## 6. Design

### 6.1 Words

- **Task:** one thing the person owns: a ticket, an email, a review. Has a kind, title, optional
  ticket key, ranking fields (as today), and chats.
- **Chat:** one agent conversation working on a task. Has an agent kind, a session id, a working
  directory (usually a worktree), and where it is open. Exactly one chat per code task is the
  **main chat**; the others are **sub-chats**. A chat can be **retired**.
- **Face:** something that shows the engine's state and sends requests: the terminal home, the
  Orca panel, later Rex extras.
- **Surface:** where a chat runs and how it is opened: Orca (a terminal in an Orca workspace),
  tmux (today's private workspace), later Rex.
- **Agent adapter:** knows how to start, resume and read one agent (Claude now).
- **Brief:** a short handoff text written for a new chat: goal, what is done, next action, open
  questions, key files. Not a transcript.

### 6.2 Data

`Task` keeps its fields. It gains `Ticket string` (optional key such as PSUP-2380) and `SplitFrom
string` (the task it was split from, if any). The single `ChatSession` field and the session links
(`internal/store/sessions.go`) are replaced by a chats list stored in `tasks/<id>/chats.json`:

```
Chat {
  ID               string      // short, unique within the task
  Name             string      // "main", "api fix"
  Main             bool
  Agent            string      // "claude"
  SessionID        string      // the chat's current session
  PreviousSessions []string    // sessions it ran before, such as before a /clear
  Directory        string      // worktree or folder the chat runs in
  Branch           string
  ParentChat       string      // the chat it was split from, if any
  Created          time.Time
  Retired          bool
  RetiredAt        *time.Time
  Surface          string      // "orca", "tmux"
  OrcaWorkspace    string      // "<repoId>::<path>" when Surface is orca
  BriefPath        string      // the brief it started from, if any

  // What the agent tool reports (see 6.4)
  State            string      // working, blocked, done, idle, exited
  WaitingFor       string      // what a blocked chat waits for, when known
  LastActivity     time.Time

  // The chat's own reading of its last finished turn (today's Reading, per chat)
  StatusLine       string      // what it is doing, asking or produced
  NextAction       string
  WhoseMove        string      // me, others, agent
  WaitingOn        string
  CheckBackAt      *time.Time
  NeedsMe          bool        // set by a reading or a block; cleared as in 6.5
  ReadingBasedOn   time.Time   // for today's "based on" conflict check, per chat
}
```

Terminal handles (Orca's and tmux's) are not stored: they change across restarts and are looked
up when needed.

Migration runs once on first start of the new version: the session named by `ChatSession` (else
the newest linked one) becomes the live main chat; every other linked session becomes a retired
chat, so nothing is lost and old tasks don't arrive with a crowd of live sub-chats; the task's
current reading fields are copied onto the main chat; nothing is deleted; the old files stay
readable for one release.

**What a chat is across sessions** (builder's question, settled by the author): a chat is a line
of work, not one session. When a new session starts in a chat's directory after that chat's
current session has ended (for example after `/clear`), the chat takes the new session id and keeps
the old one in `PreviousSessions`. When a session starts in a task's directory while the chat's
session is still running, or an agent is started there outside taskdeck (by hand, or Orca's own
new-agent action), it becomes a new sub-chat named from its AI title: today's automatic linking,
kept. The `l` picker stays for linking a chat from anywhere into a task.

**Opening always resumes.** Today's automatic fresh start for old or long chats
(`resume_max_messages`, `resume_max_age`) is removed. The card offers Handoff instead, and marks it
as suggested when a chat is long or old, so the person decides.

### 6.3 Where chats run and how they are started

The engine never hosts chats itself. A surface starts and opens them:

- **Orca surface:** a chat runs in an Orca terminal in its workspace. Starting: the engine builds
  the agent's start command through the adapter (for Claude: `claude --session-id <uuid>
  "<first prompt>"`, so the engine knows the session id up front) and runs it with `orca terminal
  create --worktree <selector> --command …`. Opening: if an Orca terminal already runs the chat,
  focus it (`terminal switch` / `terminal.focus`); otherwise run the adapter's resume command in a
  new terminal of that workspace, then focus it. Because the agent runs in an Orca terminal,
  Orca's hooks track it and its phone app shows it.
- **tmux surface:** today's private workspace, unchanged in behaviour, now one window per chat.

The surface for a task is chosen per machine in config (`surface: "orca" | "tmux"`, default
`orca` when Orca is reachable, else `tmux`). A task created on one surface can be opened on the
other: the session id and directory are enough.

### 6.4 State: sources and ownership

| Field | Owner | Source |
|---|---|---|
| Chat state (working, blocked, done) and what it waits for | the agent tool | Orca (`worktree ps`, `agent.status.changed`) for chats in Orca; `claude agents --json` for Claude chats elsewhere; the transcript as a last resort |
| Whose move after a finished turn, next action, status line, waiting on, check back | taskdeck, per chat | Haiku reading of that chat's turn (today's `summary.go`, writing to the chat instead of the task) |
| A task's shown status line and next action | derived | see 6.5 |
| Task grouping, ticket, park, wake, waiting on, check back, done | taskdeck | the person, plain-word updates, agent commands |
| Orca workspace comment | taskdeck writes | the task's status line and next action, written when they change |
| Orca unread dot | taskdeck sets; Orca and the person clear | set when a chat newly needs the person; never re-set for the same need |
| Orca workspace status | taskdeck writes on two events only | `in-progress` when taskdeck creates the workspace; `completed` when the task is done |
| Orca workspace display name | taskdeck writes once | at creation (task title or chat name); never overwritten |
| Orca parent and child workspaces | taskdeck writes | a sub-chat in its own worktree is a child of the task's main workspace |

taskdeck never writes agent state anywhere and never overrides the person's own edits to an Orca
name.

### 6.5 Ranking and the home list

- Ranking of tasks stays as today (`store.Rank`, `store.Classify`), with one change: a task's
  group is the most urgent of its own state and its non-retired chats' states.
- **A chat needs the person** when it is blocked, when its own reading says it is the person's
  move, or when its own check-back time has passed. It stops needing them when the person types
  into it (its state goes back to working), when they press `n` on its row, or when it is
  retired.
- **Each chat keeps its own reading** (6.2). A sub-chat saying "waiting on CI, check back in 15
  min" sets that chat's check-back time, not the task's. A plain-word update typed on the task
  still sets the task's own fields as today.
- **Parking keeps today's rule.** Today a finished agent turn unparks its task. So a chat that
  newly needs the person unparks its task; a chat that already needed the person when the task
  was parked does not. A task's own future check-back time never hides a chat that needs the
  person.
- **Any chat activity counts as touching the task**, so a busy task never shows "untouched".
- **The task row's status and next action** come from the chat that most needs the person;
  otherwise from the task's latest plain-word update if it is newer than every chat reading;
  otherwise from the main chat. The Orca workspace comment uses the same text.
- Under each task, the rows for chats that need the person follow the task row, most urgent
  first. Other chats appear only in the task row's summary and on the card.
- Numbers 1-9 cover visible rows of both kinds, top to bottom.
- **Keys on a chat row:** Enter opens that chat, `n` clears or sets that chat's need, `x` retires
  it (with a confirm). Every other key (`u`, `e`, `p`, `d`, ...) acts on its task.
- Alerts are remembered per task, chat, event and time, so each fires once.
- Non-code tasks have no chats and rank exactly as today.

### 6.6 Creating chats and tasks

CLI verbs (used by agents through a skill, by faces, and by hand):

- `taskdeck chat new --name <name> [--same-worktree] [--agent claude] --brief -|<file>`:
  adds a sub-chat to the caller's task. Without `--same-worktree`, creates a worktree branched
  from the caller chat's branch (in Orca: `orca worktree create --parent-worktree … --base-branch
  …`; with tmux: `git worktree add`), then starts the agent with the brief.
- `taskdeck task new --title <title> [--ticket KEY] [--kind code] [--repo <path>] [--base <ref>]
  --brief -|<file>`: creates a task with its main chat in a new worktree (code), or a card
  (non-code). Run from a chat, the repo defaults to the caller chat's repo and the new task records
  the caller's task in `SplitFrom`. A new ticket is independent work, so its branch starts from the
  repo's base, chosen in this order: `--base`; Orca's base ref for the repo; a per-repo
  `base_branches` entry in config.json; the remote's default branch. The command prints the base it
  used. The skill tells agents to pass `--base` when the repo's instructions say PRs target a branch
  other than the default (cut-and-dry: `main`, not `release`).
- `taskdeck handoff --brief -|<file>`: starts a fresh chat in the caller chat's directory with the
  brief, makes it main if the caller was main, retires the caller, and closes the caller's
  terminal once the new chat is running.
- `taskdeck chat retire <chat>` and `taskdeck chat restore <chat>`.
- `taskdeck update "<words>"` without an id updates the caller's task.

Which chat is "the caller": the `TASKDECK_CHAT` variable when the engine started the agent with
it; otherwise the chat whose directory is the current directory; when several chats share that
directory, the one with the most recent activity. The command prints which task and chat it used.

A **taskdeck skill** (installed to `~/.claude/skills/taskdeck`, and to `~/.agents/skills` for other
agents) teaches agents these verbs and when to use them: split work when asked, never on their
own; write the brief themselves; keep it short.

The first prompt of a new chat is fixed text: the path of the brief file, "Shared language:" with
the absolute paths of the parent's `GLOSSARY.md` or `GLOSSARY-MAP.md` and `docs/adr/` when they
exist (paths into the parent worktree, so uncommitted glossary changes are readable), and one line
naming the task and ticket.

Briefs are saved under `tasks/<id>/briefs/<chat>.md`. When the person starts a handoff from a face
instead of the agent, the engine writes the brief with today's brief prompt from the chat's
transcript.

### 6.7 Engine API for faces

`taskdeck rpc` is a long-lived process speaking JSON lines on stdin and stdout: requests with an
id, responses, and pushed notifications. Methods mirror the TUI's actions: `board.get` (groups,
rows, chat rows, counts), `task.get` (card: summary, status, next, recent, chats), `chat.open`,
`chat.new`, `chat.retire`, `chat.restore`, `task.new`, `task.update` (plain words), `task.park`,
`task.done`, `task.edit`, `chat.toggleNeed`, `handoff`, `assistant.open`, `assistant.clear`.
`assistant.open` opens today's interactive ✦ Ask assistant in a terminal (in Orca, a terminal of
the "taskdeck" folder workspace); the panel does not run the assistant itself. Notification:
`board.changed`. A face may send `hint.refresh` (for example when Orca reports an agent status
change) to make the engine refresh at once.

Background work (sync, Haiku readings, alerts, Orca write-back) runs in exactly one process at a
time, chosen by a lock file in `~/.taskdeck`. Any other process (a second face, a CLI verb) reads
and writes tasks but leaves background work to the lock holder, and takes the lock over if the
holder exits.

### 6.8 The Orca plugin

- Lives in `orca-plugin/` in the taskdeck repo; profile `trusted-worker`; one sidebar panel
  ("taskdeck"), with `whenHidden: "keep"` when the running Orca supports it.
- The worker starts `taskdeck rpc`, relays panel requests to it and `board.changed` to the
  panel, subscribes to `agent.status.changed` and `workspace.changed` and forwards them as
  `hint.refresh`, and performs the Orca-only actions the engine asks for that need the desktop
  app (focusing a terminal, opening a workspace).
- The panel draws the home list, the selected task's card and its actions, in Orca's colors.
  Keyboard: the same keys as the terminal home (j/k, 1-9, Enter, u, e, p, d, n, c, /, r).
  Mouse: click a row to select, click again or double-click to open, buttons for every action.
  Dialogs for New task, Update (plain words with quick choices), Park, Done, Edit, New chat,
  Handoff. The ✦ Ask button opens the interactive assistant in an Orca terminal
  (`assistant.open`).
- A status bar item shows "N need you" and opens the panel.
- The plugin checks the host API version and turns off any action whose method the running Orca
  lacks, saying why.
- Installed during development from a folder (Development folders); a Git catalog for teammates
  comes later.

### 6.9 The terminal home

The current TUI, changed to read `board.get`-shaped data: chat rows under tasks, chats on the
card, New chat, Handoff and Retire actions, and opening through the configured surface. It runs
anywhere. In Orca it can run in a terminal tab of a "taskdeck" folder workspace so the phone can
open it.

### 6.10 Alerts

- Kept: check-back and wake times, stale tasks, waiting on others becoming due.
- "An agent needs you": when the chat runs in Orca, Orca already alerts on the desktop and the
  phone, so taskdeck does not send its own; it sets the unread dot and ranks the task. For chats
  on other surfaces, taskdeck alerts as today.
- Desktop alerts go through the plugin's `notifications.show` when the plugin is running,
  otherwise through today's `osascript` path.

### 6.11 Phases

1. **Engine and terminal home.** Chats model and migration; agent adapter interface with Claude;
   state sources (Orca read-only via CLI, `claude agents --json`, transcripts); ranking with chat
   rows; chat/task/handoff verbs; skill; `taskdeck rpc`; Orca surface for starting and opening
   chats via the CLI; Orca write-back; the single background-work lock; TUI changes. Usable
   daily in a terminal (including an Orca terminal) at the end.
2. **Orca plugin.** Panel, worker, events, status bar item, notifications through Orca. Requires
   updating Orca. Usable as the main UI at the end.
3. **Rex extras.** Separate design.

## 7. Risks

- Orca's plugin API is alpha: pin a minimum Orca version, feature-check every method, keep the
  plugin thin so changes stay in one place.
- Orca terminal handles change across restarts: always look chats up again by workspace and
  session id, never store handles.
- Two processes acting on the same task (two faces, or an agent's CLI call while a face is open):
  saves keep today's "based on" check for readings; background work is single-owner.
- Agents splitting work on their own: the skill says to split only when asked.
- Worktree sprawl: retiring a chat never deletes a worktree; removing one is a separate, explicit
  action that refuses when there is uncommitted or unpushed work.

## 8. Calls the author made (for the owner to check)

These came out of the builder check and were settled without asking, because the owner's stated
wishes or today's behaviour point one way:

1. Each chat keeps its own reading (status, next, whose move, waiting on, check back); the task row
   shows the chat that most needs the person.
2. A chat that newly needs the person unparks its task, as a finished turn does today.
3. Opening a chat always resumes it; the automatic fresh start for old or long chats is replaced by
   a suggested Handoff the person chooses.
4. `/clear` continues the same chat; an agent started beside a running one, or outside taskdeck,
   becomes a new sub-chat automatically.
5. Migration keeps one live main chat per task and imports the other linked sessions as retired
   chats.
6. On a chat row, Enter, `n` and `x` act on the chat; every other key acts on the task.
7. A new ticket's branch starts from the repo's base (with `--base` first), not from the caller's
   branch.
8. ✦ Ask in the Orca panel opens the existing interactive assistant in a terminal.

## 9. Left to the builder

- Panel technology (HTML vs TSX components) and its internal layout code.
- The JSON-lines framing details, timeouts and error shapes of `taskdeck rpc`.
- How the worker maps Orca agents and terminals to chats (by session id where Orca reports it,
  else by workspace and agent kind).
- Refresh intervals beyond "push on change, 5 seconds otherwise".
- Exact minimum Orca version and host API minor, from the methods actually used.
- Test approach per package, following the existing fakes (`runnertest`, `claudetest`).
