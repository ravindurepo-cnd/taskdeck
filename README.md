# taskdeck

A home screen for one person's work: coding tasks that each run a Claude Code agent in their own
git worktree, plus plain tasks (emails, reviews, anything else). It ranks everything by whose move
it is, keeps itself up to date from the agents, and opens the right chat in one keypress. It runs
in any terminal (inside its own private tmux) and inside Orca, where tasks
are Orca worktrees and chats are Orca chats.

- [Install](#install)
- [User guide](#user-guide): [in the terminal](#in-the-terminal), [in Orca](#in-orca), [the home
  screen](#the-home-screen), [walkthroughs](#walk-through-the-changes), [settings](#settings-taskdeckconfigjson),
  [when a chat won't open](#when-a-chat-wont-open)

## Install

### What you need

- macOS, with [Homebrew](https://brew.sh)
- Go 1.24 or newer, git and tmux: `brew install go git tmux`
- [Claude Code](https://docs.claude.com/en/docs/claude-code) (the `claude` command), signed in
- Neovim 0.10 or newer, for walkthroughs only: `brew install neovim`
- Optional: Orca 1.4.326 or newer, to use taskdeck inside Orca

### One command

```
git clone https://github.com/ravindurepo-cnd/taskdeck.git ~/Documents/taskdeck && ~/Documents/taskdeck/install.sh
```

Then run `taskdeck` in any terminal. Keep the folder: Orca loads the taskdeck plugin from it.

`install.sh` does all of this, and is safe to run again:

1. Checks that go, git, tmux and claude are installed (and says what is missing).
2. Builds taskdeck into `~/.local/bin/taskdeck`, keeping the old one as
   `taskdeck.backup-MM-DD-YY`, and warns if `~/.local/bin` is not on your PATH.
3. Runs `taskdeck skill install`, which teaches Claude Code (and other agents) the taskdeck
   commands, so a chat can split work or hand off when you ask it to.
4. Runs `taskdeck doctor` to check the setup.
5. Restarts the terminal home if it is running, so it uses the new version.
6. If Orca is installed: runs `taskdeck orca setup` (adds the taskdeck folder to Orca's left bar)
   and loads the plugin with `orca plugin dev load <folder>/orca-plugin`. **Orca then prints an
   approval line** (`orca plugin dev load … --approve …`): run it once to turn the plugin on.
   Orca asks again only when the plugin needs new access. Skip all of this with
   `install.sh --no-orca`.

### Updating

```
cd ~/Documents/taskdeck && git pull && ./install.sh
```

In Orca, close the "taskdeck home" tab and press ⌘⇧H to start it again on the new version.

### Uninstalling

```
rm ~/.local/bin/taskdeck ~/.local/bin/taskdeck.backup-*
orca plugin dev unload ~/Documents/taskdeck/orca-plugin   # if you used Orca
tmux -L taskdeck kill-server                              # stops taskdeck's chats too
```

Your tasks and settings stay in `~/.taskdeck` until you delete that folder. Worktrees and Claude
Code transcripts are never touched.

## User guide

### In the terminal

Run `taskdeck` from any terminal. It opens a workspace: a private tmux server (`tmux -L
taskdeck`, separate from any tmux you use) whose first window is the home screen. Each chat gets
its own window. Run `taskdeck` again from anywhere to come back; `q` on the home screen leaves and
keeps everything running. No tmux knowledge is needed.

Inside a chat, a slim bar at the bottom always shows **⌂ Home**, **⏸ Park** and **✓ Done**, plus
how many tasks need you. Click them, or press `Ctrl-b h`, `Ctrl-b P`, `Ctrl-b D`.

### In Orca

After the install (and approving the plugin), Orca's left bar has a **.taskdeck** entry; its "taskdeck home" tab is the same home screen as in the terminal. Each code task is an Orca
worktree and its chats are Orca's chats, in the Chat or CLI view your Orca setting picks.

- **⌘⇧H** anywhere in Orca (or clicking "taskdeck" / "N need you" in the status bar, or
  "taskdeck: Show home" in the command palette) shows the home with its keys working at once.
  The home always comes back: if its tab was closed, or the home stopped (Ctrl-C, a crash), ⌘⇧H
  opens a fresh one. `q` does not close the home in Orca. **⌘⇧W** in a worktree opens that
  chat's walkthrough as a tab.
- **One tab per chat.** Enter on a chat switches to its tab, found by Orca's own ids, even after
  Orca restarts. A chat that is not running reopens in a terminal tab (Orca continues
  conversations only there). Orca cannot switch to a Chat-view tab by command, so for one taskdeck
  shows its worktree and you click the tab.
- **In step both ways.** Chats you start in Orca in a task's worktree join that task. The first
  time, the home lists Orca's worktrees that belong to no task: for each, choose Bring in, Delete
  or Ignore with ←→, then Enter (every row starts on Leave, so Enter alone changes nothing). `O`
  lists them again, and the header counts them. A worktree removed in Orca moves its task to
  history; a chat closed in Orca is retired.
- **Done** removes a finished task's worktree only when nothing is unsaved or unpushed, and
  otherwise asks. **X** deletes a task and its worktree after a confirmation that names what it
  loses. Neither ever removes a project's own checkout or a folder another task uses.
- **✦ Ask** opens as an Orca chat in the .taskdeck entry.
- **Alerts** come as Orca notifications; they cannot be clicked through, so they name ⌘⇧H.
- The plugin runs taskdeck from `~/.local/bin/taskdeck`; change that in the plugin's settings.

**Chats open where you are.** Enter in the terminal home opens a chat in a tmux window; Enter in
Orca's home opens it in Orca. A chat still running in the other place is never opened twice:
press `m` to move it here (it stops there and resumes here, same conversation; a chat in the
middle of working is not moved). A new chat an agent starts opens where that agent runs. To force
one place, set `"surface"` in config.json to `"tmux"` or `"orca"`; the default is `"here"`.

### The home screen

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
its **Chats** (`v` shows retired ones), a **Summary** (its brief) and recent activity. Hover a row
to preview its card. Everything is clickable; click a selected row again to open it.

| Key | Does |
|---|---|
| `↑` `↓` / `j` `k` | move |
| `1`-`9` | jump to a row, chat rows included |
| `⏎` | open: a code task's main chat, a chat row's chat, or the Update dialog for anything else |
| `u` | update: say what happened in plain words, or pick Mine / Wait 15m / Wait 1h / Tomorrow |
| `e` | details: title, next action, due date, priority |
| `p` | park, with an optional note and wake time (an empty note uses the agent's last message) |
| `d` | done: archive (asks first; in Orca it also removes a clean worktree) |
| `X` | delete the task (asks first; in Orca it also removes its worktree) |
| `n` | flag or unflag as your move (on a chat row: that chat) |
| `s` | new chat for this task, from a short brief, in its own worktree or this folder |
| `h` | hand off: a fresh chat from a brief replaces the chat (taskdeck writes the brief if you leave it empty) |
| `w` | walk through the chat's changes |
| `x` | on a chat row: retire the chat (its transcript and worktree stay) |
| `m` | move a chat here (on a task row: its main chat) when it runs in the other place |
| `l` | chats: open one of the task's chats, or file another chat under it (paste a session id to find one) |
| `a` | new task (a code task creates a branch, worktree and chat) |
| `i` | import an existing worktree (also the **⇣ Import** button) |
| `O` | in Orca: sort Orca's worktrees that are not in taskdeck |
| `c` | Ask: open or close the assistant (also `Ctrl-b a`); `C` clears it |
| `/` | search; `esc` clears |
| `r` | refresh now |
| `q` | leave the workspace (agents keep running) |

### How tasks keep themselves up to date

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

### Splitting work, new tickets, handoffs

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
when the task is done. It never clears the dot.

### Walk through the changes

Press `w` on a code task or chat on the home screen. From inside a chat, press Ctrl-b then `W`
(or click "⌕ Walk" in the status bar) in the terminal, or ⌘⇧W in Orca. Neovim opens on that chat's folder
with a helper beside the code. Pressing it again (say after going home) goes back to the
walkthrough that is already open. In Orca the walkthrough is a tab of the chat's worktree, and
quitting it closes the tab and returns to the chat. Pick what to look at:

1. What the agent changed in its last turn
2. Everything on this ticket (since the branch started)
3. Changes since the last commit
4. How the code works (a tour of the code)

The first three step through only what changed; "how the code works" is a tour the helper
plans of the code's flow, which may include code that did not change. `\t` plans a new tour.

- **Switch views any time:** `\m` (or **☰ Views**) shows the four views again. ● marks the one
  you are in and ✓ the ones you started; picking one resumes where you left off. Its last line,
  **Start over this view**, rebuilds that view from the code as it is now: it finds the parts
  again (picking up changes made since) and explains them from scratch.
- **Always know where you are:** the code's top bar names the view, for example "Since the last
  commit · Section 3 of 12 · Warehouse.php".
- **Newest code on the left,** the old code on the right. `\d` (or **Old side**) hides or shows
  the old side in any view, keeping your place. In "how the code works" it is off at first;
  `\d` compares each stop with where the branch started, and says so when the file has not
  changed.

The helper explains each part in a few short sentences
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
| `\m` | the views: switch to another one, or start this one over |
| `\d` | old side on or off |
| `\f` | chat beside the code or floating |
| `\h` | hide or show the chat |
| `\q` | close |

The bar at the top of the chat has the same buttons for the mouse. From any terminal, run
`taskdeck walk` in a git folder (`--mode last|ticket|commit|flow` skips the menu). "The agent's
last turn" needs two finished turns: taskdeck saves a snapshot of the folder each time an agent
finishes one (under `refs/taskdeck/snapshots/`, the newest 20 per chat; your files and staging
are not touched).

### Notifications

- **Your Orca and Claude Code alerts keep working:** the workspace passes Orca's hook variables
  and terminal bells through to every chat.
- **taskdeck adds a macOS notification** when an agent finishes its turn and is waiting on you,
  and when a task's wake time or a chat's check-back time arrives. Each is sent once. For chats
  in Orca, Orca sends the "agent finished" alert itself (desktop and phone), so taskdeck doesn't.
- Turn them off with `"notifications": false` in `~/.taskdeck/config.json`.

### Bringing in existing work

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

### Settings (`~/.taskdeck/config.json`)

`stale_after_default` (24h), `brief_every_turns` (5), `tmux_session` (taskdeck), `claude_bin`
(claude), `default_repo`, `mouse` (true), `notifications` (true), `auto_summary` (true),
`summary_model` (haiku), `surface` (here), `orca_bin` (the Orca app's `orca`), `base_branches`
(per repo root, the branch new tickets start from). `resume_max_messages` (200) and
`resume_max_age` (72h) mark **⇢ Handoff (suggested)** on a chat that has grown that long or old.
Prompts and preferences live in `~/.taskdeck/prompts/`.

### When a chat won't open

- **"…is open outside this workspace"**: the conversation ran somewhere else within the last 3
  minutes (another terminal, Orca, or Claude's background). taskdeck waits so two agents never
  write one conversation; try again in a few minutes, or finish it where it runs.
- **"…runs in tmux / in Orca; press m"**: it is open in the other place. `m` moves it here.
- **`agent_session_ownership_unknown`** (Orca): Orca still counts a closed tab as the owner of
  the conversation, and refuses to resume it anywhere else. Quit and reopen Orca, or type
  `claude --resume <session id>` yourself in a tab of that worktree.
- `taskdeck doctor` checks the setup and lists broken tasks.

### Trade-offs to know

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
