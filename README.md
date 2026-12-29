# taskdeck

A terminal home screen for one person's work: coding tasks that run a Claude Code agent in a
git worktree, plus plain tasks (emails, reviews, anything else).

```
go build -o ~/.local/bin/taskdeck .
taskdeck            # from any terminal; no tmux knowledge needed
taskdeck help       # the CLI
```

## How it works

`taskdeck` opens a workspace: a private tmux server (`tmux -L taskdeck`, separate from any
tmux you use) whose first window is the home screen. Run `taskdeck` again from anywhere to come
back; `q` on the home screen leaves and keeps everything running.

**A task holds chats.** A code task has a main chat and any number of sub-chats (for example an
"api fix" and a "backfill" split off the same ticket), each usually in its own worktree.

**Chats open where you are.** Enter in the terminal home opens a chat in taskdeck's terminal
window; Enter in the Orca panel opens it in an Orca terminal (which Orca's phone app shows). A
chat still running in the other place is never opened twice: press `m` to move it here (it stops
there and resumes here, same conversation; a chat in the middle of working is not moved). A new
chat an agent starts opens where that agent runs. To force one place, set `"surface"` in
config.json to `"tmux"` or `"orca"`; the default is `"here"`.

Inside a chat, a slim bar at the bottom always shows **⌂ Home**, **⏸ Park** and **✓ Done**, plus
how many tasks need you. Click them, or press `Ctrl-b h`, `Ctrl-b P`, `Ctrl-b D`.

## The home screen

The list is grouped by whose move it is:

- **NEEDS YOU NOW**: it depends on you. An agent finished and needs you, you said it's yours,
  a check-back time arrived, or it went untouched past its stale limit (24h by default). When a
  task has several chats, each chat that needs you gets its own numbered row under the task
  (`└ api fix   asks you`), so nothing that needs you hides inside a task.
- **IN PROGRESS**: it depends on someone or something else. The row says what: "agent working"
  (only while the chat's agent is actually mid-turn), "back 09:42" (waiting, with a check-back
  time), "waiting on CircleCI", or when it was last updated.
- **PARKED**: set aside on purpose, optionally until a wake time.

The card on the right says why the selected task is where it is, with its status, next action,
its **Chats** (`v` shows retired ones), a **Summary** (its brief) and recent activity. Hover a row to preview its card. Everything is
clickable; click a selected row again to open it.

| Key | Does |
|---|---|
| `↑` `↓` / `j` `k` | move |
| `1`-`9` | jump to a row, chat rows included |
| `⏎` | open: a code task's main chat, a chat row's chat, or the Update dialog for anything else |
| `u` | update: say what happened in plain words, or pick Mine / Wait 15m / Wait 1h / Tomorrow |
| `e` | details: title, next action, due date, priority |
| `p` | park, with an optional note and wake time (an empty note uses the agent's last message) |
| `d` | done: archive (asks first; worktree and chat history stay on disk) |
| `n` | flag or unflag as your move (on a chat row: that chat) |
| `s` | new chat for this task, from a short brief, in its own worktree or this folder |
| `h` | hand off: a fresh chat from a brief replaces the chat (taskdeck writes the brief if you leave it empty) |
| `x` | on a chat row: retire the chat (its transcript and worktree stay) |
| `m` | move a chat here (on a task row: its main chat), for a chat running in Orca |
| `l` | chats: open one of the task's chats, or file another chat under it (paste a session id to find one) |
| `a` | new task (a code task creates a branch, worktree and chat) |
| `i` | import an existing worktree (also the **⇣ Import** button) |
| `c` | open or close the assistant beside the list (also `Ctrl-b a`); `C` clears it |
| `/` | search; `esc` clears |
| `r` | refresh now |
| `q` | leave the workspace (agents keep running) |

## How tasks keep themselves up to date

- **Chat state comes from the agent tools**: `claude agents --json` (working, blocked and on
  what, done), Orca's agent states for chats in Orca, and the transcript as a last resort.
  taskdeck never decides an agent's state itself. Background work (sync, readings, alerts, Orca
  write-back) runs in one taskdeck process at a time.
- **Chats are found automatically** when their agent worked in the task's folders. A session that
  starts after a chat's own session ended (`/clear`) continues that chat; an agent started next
  to a running one becomes a new sub-chat. **☰ Chats** files any other chat under the task.
- **Opening always resumes** the chat with `claude --resume`, however long or old it is. When a
  chat gets too long, hand it off instead (`h`).
- **When an agent finishes a turn**, a small model (Haiku by default) reads the end of that chat
  and fills in its status, next action and whose move it is; each chat keeps its own reading. If you must act, you get an
  alert with the next action; if it's waiting on CI or a person, it gets a check-back time.
- **Update reads plain words**. "released the hold, waiting on CI, check in 15 min" becomes:
  waiting on CircleCI, check back 09:42. If what you typed is ambiguous, the note is saved and
  the task stays where it was. `taskdeck summarize <id>` re-reads a chat on demand.
- **The assistant** (✦ Ask) edits the files that shape all this: `prompts/summary.md`,
  `prompts/update.md`, `prompts/brief.md`, `prompts/preferences.md` and `config.json`. Ask it
  things like "CircleCI usually takes 20 minutes" or "make summaries shorter". Its chat starts
  over after 30 minutes of quiet, or with ⟲ Clear.

Times can be typed as `thu 09:00`, `tomorrow`, `+2h`, `12/10/26 09:00` or `2026-12-10 09:00`.
Dates are shown as MM/DD/YY.

## Splitting work, new tickets, handoffs

Agents do this for you through the `taskdeck` command (run `taskdeck skill install` once to teach
Claude Code and other agents): ask the chat to "split this into the api fix and the backfill" or
"start a separate ticket for the backfill" or "hand off and start fresh", and it writes a short
brief and runs one of:

```
taskdeck chat new --name "api fix" --brief - <<'EOF' … EOF        # sub-chat, own worktree
taskdeck chat new --name "reviewer" --same-worktree --brief - …   # sub-chat in this folder
taskdeck task new --title "…" --ticket PSUP-3200 [--base main] --brief - …
taskdeck handoff --brief - …                                      # fresh chat, old one retired
taskdeck update "released the hold, waiting on CI"                # inside a chat: no id needed
taskdeck chat list | retire <chat> | restore <chat>
```

A new chat starts from its brief (saved in the task's `briefs/` folder) plus pointers to the
repo's `GLOSSARY.md` and `docs/adr/` (as the grill-with-docs skill writes them), never from a copy
of another conversation. A sub-chat's worktree branches from its caller's branch; in Orca it is a
child workspace of the task's main workspace. A new ticket branches from `--base`, else
`base_branches` in config.json, else the remote's default branch.

**Orca:** taskdeck writes each task's status and next action into its Orca workspace comment
(only when it changes), sets the workspace's unread dot once per new need, and marks it completed
when the task is done. It never clears the dot. To see the whole list on your phone, open a
terminal tab in an Orca folder workspace named "taskdeck" and run `taskdeck home` in it.

`taskdeck rpc` serves the same board and actions as JSON lines on stdin and stdout, for the Orca
panel that is coming next.

## taskdeck inside Orca

In Orca, taskdeck uses Orca's own pieces: a task is an Orca worktree in the left bar, and its
chats are Orca's chats, in the Chat or CLI view your Orca setting picks. The home screen is the
same program as the terminal home, in one tab of a "taskdeck" entry at the top of the left bar.

Set it up once:

```
taskdeck orca setup                                   # adds the taskdeck folder to Orca's left bar
orca plugin dev load ~/Documents/taskdeck/orca-plugin  # Orca asks you to approve it
```

- **⌘⇧H** (or clicking "N need you" in the status bar) shows the home tab with the keys working
  at once. **⌘⇧W** in a worktree opens that chat's walkthrough as a tab, or goes back to it;
  quitting the walkthrough closes its tab and returns to the chat.
- **One tab per chat.** Opening a chat switches to its tab, found by Orca's own ids, even after
  Orca restarts. A chat whose conversation is not running reopens in a terminal tab (Orca
  continues conversations only there). Orca cannot switch to a Chat-view tab by command, so for
  one taskdeck shows its worktree and you click the tab.
- **In step both ways.** Chats you start in Orca in a task's worktree join that task. The first
  time, the home lists Orca's worktrees that belong to no task: bring each in, delete it, or
  ignore it for good (`O` lists them again; the header counts them). A worktree removed in Orca
  moves its task to history; a chat closed in Orca is retired.
- **Done** removes a finished task's worktree only when nothing is unsaved or unpushed, and
  otherwise asks. **X** deletes a task and its worktree after a confirmation that names what it
  loses.
- **✦ Ask** opens as an Orca chat in the taskdeck entry.
- **Alerts** come as Orca notifications; they cannot be clicked through, so they name ⌘⇧H.
- The plugin finds taskdeck at `~/.local/bin/taskdeck`; change it under the plugin's settings.

## Walk through the changes

Press `w` on a code task or chat (the home screen or the Orca panel), or from inside a chat
press Ctrl-b then `W` or click "⌕ Walk" in the status bar. Neovim opens on that chat's folder
with a helper beside the code. Pressing it again (say after Ctrl-b `h` to go home) goes back to
the walkthrough that is already open. Pick what to look at:

1. What the agent changed in its last turn
2. Everything on this ticket (since the branch started)
3. Changes since the last commit
4. How the code works (no diff; the helper plans a short tour)

The changes view steps through only what changed; "how the code works" is a tour the helper
plans of the code's flow, which may include code that did not change. The tour is kept, so
switching between the two is instant; `\t` plans a new one. The old and new code sit side by
side. The helper explains each part in a few short sentences
and points at the lines. Ask it anything in the chat box, such as "where is this called from?";
it searches, jumps there, and `\b` brings you back. The helper only reads; it never changes
files.

Each part of the code has its own card in the chat: its explanation and the questions you
asked there. Moving on shows the next part's card; going back shows the saved one, without
asking again. The helper still remembers the whole walk, so you can refer to earlier parts.

At the top of the chat, a row of dots shows every part (the one you are on is highlighted,
with "3 of 12" beside it); click a dot to go there. When the helper opens another file to
answer you, that place becomes a dot right below the part you asked from; the next place from
that part goes one row further down. Click a dot to go back there. The buttons above the dots
do the same as the keys, and when the chat is hidden, "Show chat" in the code's top bar brings
it back.

Walkthroughs are saved. Opening one again shows what was already explained, and the helper
carries on the same conversation; only parts whose code changed are explained again. "↻ Redo"
(or `\r`) explains the part you are on from scratch. The home screen's card shows how many
parts of the selected chat are explained.

| Key | Does |
| --- | --- |
| `Tab` / `Shift-Tab` | next / previous part |
| `\l` | line by line on or off |
| `\a` | ask (type, then Enter; Esc goes back to the code) |
| `\s` | stop the helper's answer |
| `\r` | explain this part again |
| `\t` | plan a new tour of how the code works |
| `\b` | back after a jump |
| `\m` | switch between the changes and how the code works |
| `\f` | chat beside the code or floating |
| `\h` | hide or show the chat |
| `\q` | close |

The bar at the top of the chat has the same buttons for the mouse. From any terminal, run
`taskdeck walk` in a git folder (`--mode last|ticket|commit|flow` skips the menu). "The agent's
last turn" needs two finished turns: taskdeck saves a snapshot of the folder each time an agent
finishes one (under `refs/taskdeck/snapshots/`, the newest 20 per chat; your files and staging
are not touched).

## Notifications

- **Your Orca and Claude Code alerts keep working:** the workspace passes Orca's hook variables
  and terminal bells through to every chat.
- **taskdeck adds a macOS notification** when an agent finishes its turn and is waiting on you,
  and when a task's wake time or a chat's check-back time arrives. Each is sent once. For chats
  in Orca, Orca sends the "agent finished" alert itself (desktop and phone), so taskdeck doesn't.
- Turn them off with `"notifications": false` in `~/.taskdeck/config.json`.

## Bringing in existing work

Click **⇣ Import** (or press `i`): it lists the worktrees of your last-used repo that aren't tasks
yet, with how many Claude chats each has. Type to search, pick one, press Import. Change the repo
folder at the top and press enter to look somewhere else. From the shell:

```
taskdeck adopt <worktree> [--title "…"]   # one worktree, as a parked code task
taskdeck adopt --scan <repo>              # list the repo's worktrees that aren't tasks, pick some
```

Adopt links the worktree's Claude Code sessions, writes a brief from the newest one, and ages
the task from its real last activity. It only reads the worktree and the transcripts. Where
Claude Code keeps transcripts, and how that was verified, is in `docs/claude-code-paths.md`.

## Settings (`~/.taskdeck/config.json`)

`stale_after_default` (24h), `brief_every_turns` (5), `tmux_session` (taskdeck), `claude_bin`
(claude), `default_repo`, `mouse` (true), `notifications` (true), `auto_summary` (true),
`summary_model` (haiku), `surface` (here), `orca_bin` (the Orca app's `orca`), `base_branches`
(per repo root, the branch new tickets start from). `resume_max_messages` (200) and
`resume_max_age` (72h) mark **⇢ Handoff (suggested)** on a chat that has grown that long or old.
Prompts and preferences live in `~/.taskdeck/prompts/`.

## Trade-offs to know

- **Selecting text in a chat:** clickable bar buttons need tmux's mouse mode. In a chat, a plain
  drag selects through tmux and copies to the clipboard. Hold Option while dragging for your
  terminal's own selection. `"mouse": false` turns this off; the keys still work.
- **Ctrl-b inside a chat:** tmux's prefix is the default `Ctrl-b`. Claude Code's own `Ctrl-b`
  (run in background) needs to be pressed twice.
- **Done closes the chat:** it ends that agent; its transcript stays on disk.
- **Resuming a chat:** a chat always resumes with `claude --resume`; a chat whose transcript is
  gone starts a new session from the brief. Hand off (`h`) when a chat has grown too long; the
  card marks Handoff as suggested then.
- **Handoff from a command** (`taskdeck handoff`) never closes a terminal, since the agent may be
  handing itself off; close the old chat when you're done reading it. `h` on the home screen
  closes it for you.
- **Orca terminals:** Orca renames tabs and changes terminal handles when it restarts; taskdeck
  remembers each chat's last terminal and checks it still exists before using it.
