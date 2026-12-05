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
tmux you use) whose first window is the home screen. Every code task's Claude chat is a window
beside it. Run `taskdeck` again from anywhere to come back; `q` on the home screen leaves and
keeps everything running.

Inside a chat, a slim bar at the bottom always shows **⌂ Home**, **⏸ Park** and **✓ Done**, plus
how many tasks need you. Click them, or press `Ctrl-b h`, `Ctrl-b P`, `Ctrl-b D`.

## The home screen

The list is grouped by whose move it is:

- **NEEDS YOU NOW**: it depends on you. An agent finished and needs you, you said it's yours,
  a check-back time arrived, or it went untouched past its stale limit (24h by default).
- **IN PROGRESS**: it depends on someone or something else. The row says what: "agent working"
  (only while the chat's agent is actually mid-turn), "back 09:42" (waiting, with a check-back
  time), "waiting on CircleCI", or when it was last updated.
- **PARKED**: set aside on purpose, optionally until a wake time.

The card on the right says why the selected task is where it is, with its status, next action,
a **Summary** (its brief) and recent activity. Hover a row to preview its card. Everything is
clickable; click a selected row again to open it.

| Key | Does |
|---|---|
| `↑` `↓` / `j` `k` | move |
| `⏎` | open: a code task's chat, or the Update dialog for anything else |
| `u` | update: say what happened in plain words, or pick Mine / Wait 15m / Wait 1h / Tomorrow |
| `e` | details: title, next action, due date, priority |
| `p` | park, with an optional note and wake time (an empty note uses the agent's last message) |
| `d` | done: archive (asks first; worktree and chat history stay on disk) |
| `n` | flag or unflag as your move |
| `l` | chats: pick which chat this task opens (its linked chats first, then recent ones; paste a session id to find one) |
| `a` | new task (a code task creates a branch, worktree and chat) |
| `i` | import an existing worktree (also the **⇣ Import** button) |
| `c` | open or close the assistant beside the list (also `Ctrl-b a`); `C` clears it |
| `/` | search; `esc` clears |
| `r` | refresh now |
| `q` | leave the workspace (agents keep running) |

## How tasks keep themselves up to date

- **Chats are found automatically** when their agent worked inside the task's worktree, wherever
  the transcript is stored (a chat that started in a parent folder and moved in counts). To open
  a particular chat, or one that works on the worktree from somewhere else (an Orca workspace),
  use **☰ Chats**: it lists the task's chats first, then recent ones that mention the worktree,
  and the one you pick becomes the task's chat and opens with `claude --resume`.
- **When an agent finishes a turn**, a small model (Haiku by default) reads the end of the chat
  and fills in the status, the next action and whose move it is. If you must act, you get an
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

## Notifications

- **Your Orca and Claude Code alerts keep working:** the workspace passes Orca's hook variables
  and terminal bells through to every chat.
- **taskdeck adds a macOS notification** when an agent finishes its turn and is waiting on you,
  and when a wake time arrives. Each is sent once.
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

`stale_after_default` (24h), `resume_max_messages` (200), `resume_max_age` (72h),
`brief_every_turns` (5), `tmux_session` (taskdeck), `claude_bin` (claude), `default_repo`,
`mouse` (true), `notifications` (true), `auto_summary` (true), `summary_model` (haiku). Prompts
and preferences live in `~/.taskdeck/prompts/`.

## Trade-offs to know

- **Selecting text in a chat:** clickable bar buttons need tmux's mouse mode. In a chat, a plain
  drag selects through tmux and copies to the clipboard. Hold Option while dragging for your
  terminal's own selection. `"mouse": false` turns this off; the keys still work.
- **Ctrl-b inside a chat:** tmux's prefix is the default `Ctrl-b`. Claude Code's own `Ctrl-b`
  (run in background) needs to be pressed twice.
- **Done closes the chat:** it ends that agent; its transcript stays on disk.
- **Resuming a chat:** a short, recent chat resumes with `claude --resume`. A long or old one
  starts fresh from the brief, with the old transcript's path included.
