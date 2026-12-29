# Code walkthrough in Neovim — design

Owner: the taskdeck owner. Written 12/29/26. Status: for approval.

## 1. Why

Agents change a lot of code. The owner wants to understand what changed, and how the code flows, without reading raw diffs: a guided walk through the code, section by section, with a helper beside it that explains each part in very short, simple sentences, points at the exact lines, answers questions, and can go and find things ("where is this called from?") and show them. It must work wherever the owner works: a plain terminal, taskdeck's terminal window, an Orca terminal, Rex.

## 2. What the person sees

**Starting.** On the taskdeck home (terminal or Orca panel), a key or button on a code task or chat row opens a walkthrough of that chat's folder where the person is (a taskdeck terminal window, or an Orca terminal). `taskdeck walk` typed in any terminal (plain, Rex, an Orca tab) opens it right in that terminal, for the chat working in the current folder. Inside a Neovim that is already open, `:TaskdeckWalk` does the same. LazyVim opens with a picker:

```
 Walk through
 1  What the agent changed in its last turn
 2  Everything on this ticket (since the branch started)
 3  Changes since the last commit
 4  How the code works (no diff)
```

**Diff mode (1-3).** The current section's file shows side by side, before on the left and after on the right, with the changed lines marked. A line at the bottom says `Section 3 of 12 · internal/app/move.go`. The chat is a panel attached to the right edge. On arriving at each section the helper explains it in one to three short sentences and highlights the lines it is talking about.

**The chat never covers the code.** By default it is a side panel: the code panes shrink to make room. One key (or a click on its button) switches it to a floating window and back; another hides it completely and shows it again. The person's last choice is remembered for the next walkthrough.

```
┌ before ──────────────┬ after ───────────────┬ [⇄ Float] [Diff│Normal] [‹ Prev] [Next ›] ┐
│ ...                  │ ...                  │ helper: This keeps the chat where it ran   │
│                      │ ▌highlighted lines   │ until its agent has exited.                │
│                      │                      │ you: where is MoveChatHere called from?    │
│                      │                      │ helper: searching… From the m key in the   │
│                      │                      │ home screen (model.go 316).                │
│ Section 3 of 12 · internal/app/move.go      │ > ask anything                             │
└──────────────────────┴──────────────────────┴────────────────────────────────────────────┘
```

**Switching mode.** One key (or a click on `Diff│Normal`) switches between diff mode and normal mode where the person is: from diff mode, normal mode starts a tour from the current section's code; from normal mode, diff mode shows the current file's changes in the range picked at the start (or says there are none and offers the picker).

**Normal mode (4).** One pane. The helper plans a short tour (up to 12 stops: a file, the lines, a one-line title) from where the cursor is, or from a question ("walk me through how a handoff works"), and the person steps through it the same way.

**Moving.** One key goes to the next section, one to the previous (also clickable as `‹ Prev` and `Next ›`). A key switches to line by line inside the current section (next and previous then move by line) and back. Movement is instant: the editor moves, then the explanation arrives.

**Asking.** A key focuses the chat's input. The person types any question; the answer streams in, short. When the helper looks something up ("where is this called from?") the window says it is searching, then the helper moves the cursor to what it found, highlights it and explains it. A key goes back to where the person was. The helper remembers the whole walkthrough, so later questions about earlier sections are quick.

**Closing.** A key closes the walkthrough and stops the helper; the files are never changed by it.

## 3. Goals, non-goals, anti-goals

- Goals: works in any terminal Neovim runs in; diff mode for three ranges and normal mode; section by section by default, line by line on request; questions with search and jumps; one conversation for the whole walkthrough; one key from taskdeck; the helper reached through a small adapter so other agents can be added later (Claude first).
- Non-goals: editing code from the walkthrough; a window outside Neovim; a phone-specific layout (it shows in Orca's phone app as a terminal like any other).
- Anti-goals: long answers (answers are short unless the person asks for more); a helper that changes files; waiting on the model to move between sections.

## 4. Facts this rests on (checked 12/29/26)

- Neovim 0.12.2 with LazyVim, snacks.nvim and gitsigns.nvim; diffview.nvim is not installed.
- The owner's Claude-to-Neovim debugging bridge (`~/.config/nvim/claude-dap-bridge`, `~/.config/nvim/lua/claude-dap`) shows the idea works: Claude moving the cursor and highlighting lines in Neovim. It is not used here: its `dap_goto` reuses the first file window of any tab (in a walkthrough that is the diff's "after" pane, or one of the person's own tabs), its tools only reach real files (not the "before" side or deleted lines), its built-in instructions contradict the walkthrough's, and every Neovim it is loaded in takes over its folder's socket and registry entry (`require("claude-dap").setup()` runs at start-up from `lua/plugins/dap.lua`), so a walkthrough Neovim would be driven by the person's other agents in that folder.
- `nvim --server <socket> --remote-expr <expression>` runs an expression in a running Neovim from outside, with no client library.
- Claude Code 2.1.358: `claude -p --input-format stream-json --output-format stream-json --include-partial-messages --verbose` keeps one conversation open, taking messages on stdin and streaming answers and tool calls on stdout; also `--session-id`, `--resume`, `--mcp-config`, `--strict-mcp-config`, `--append-system-prompt`, `--allowedTools`, `--permission-mode`, `--model`. It uses the person's own Claude login.
- taskdeck knows each chat's folder and branch, can find a task's base branch (`resolveBase`), and notices when an agent finishes a turn (its sync).

## 5. Approaches considered

How the custom chat window reaches the helper (the owner chose a custom chat window over a Claude Code terminal in a side panel, 12/29/26, because it must look the same everywhere):

1. **One long-running streaming `claude -p` per walkthrough (chosen).** Follow-ups are fast and keep context; it uses the person's Claude login and all of Claude Code's read and search tools plus the bridge; nothing new to install.
2. A new `claude -p --resume` for each message: simpler, but three to six seconds of start-up per question.
3. A service on the Claude Agent SDK: the most control, but it needs an API key separate from the person's Claude login and a Node service to maintain.

## 6. Design

### 6.1 Pieces

- **`nvim-plugin/` in the taskdeck repo**: a Lua plugin (`taskdeck-walk`), added to LazyVim with a lazy.nvim spec that points at that folder (`dir = …`). It holds the picker, the sections, the diff view, the chat window, the keys, the helper adapter, and the functions the helper's tools call (they know the walkthrough's windows and buffers, the "before" side included).
- **The helper's tools: `taskdeck walk-tools`**, a small MCP server (stdio, in the taskdeck binary, no new dependency). It offers `walk_show` (highlight lines on the before side, the after side, or another file, with a short note), `walk_goto` (open a file at a line inside the walkthrough tab, remembering the place for "back"), and `walk_read` (numbered lines as the walkthrough holds them, either side). Each call runs `nvim --server <the walkthrough's socket> --remote-expr` into the plugin. The owner's debugging bridge is not touched.
- **The walkthrough's Neovim stays out of the debugging bridge**: it is started with a `--cmd` that turns `require("claude-dap").setup()` into a no-op for that Neovim only, so it neither takes over the folder's socket nor appears in the bridge's registry. The owner's config is not changed.
- **The helper**: one `claude -p` streaming process per walkthrough, started by the plugin in its own folder (`~/.taskdeck/walkthroughs/<session>`) with `--add-dir <the chat's folder>` so it can read the code (and so taskdeck never files its session as one of the task's chats), and:
  - `--mcp-config` naming only `taskdeck walk-tools` (with the walkthrough's socket), with `--strict-mcp-config`;
  - `--allowedTools` limited to reading and finding (Read, Grep, Glob, read-only `git log`/`git diff`/`git show`) and `walk_show`, `walk_goto`, `walk_read`; no edit or write tools;
  - a permission mode that never stops to ask (anything not allowed is refused, not prompted);
  - `--append-system-prompt` with the walkthrough instructions (6.4);
  - a new `--session-id`, kept for the walkthrough.
- **taskdeck**: turn snapshots (6.5), the launcher and key (6.6).

### 6.2 Sections

- **Diff mode**: `git diff -U0 <from> <to>` over the folder (`<to>` is the working tree, untracked files included, unless a snapshot is named). Each hunk is a section; hunks in the same file closer than eight lines are merged. Files come in the order git lists them, with test files after the code they test. A section is {file, old lines, new lines}. Added and deleted files are one section each, shown one-sided.
- **Normal mode**: the plugin asks the helper for a tour as JSON — up to 12 stops of {file, start line, end line, title} — and checks every stop (file exists, lines in range) before stepping through; stops that fail the check are dropped.
- **Line by line**: inside the current section, next and previous move one changed line (diff mode) or one line (normal mode); the helper explains each line in one sentence.

### 6.3 Diff display

The "before" side is `git show <from>:<path>` in a read-only scratch buffer with the file's filetype; the "after" side is the file itself (or `git show <to>:<path>` for a snapshot, read-only). Both sides are in Neovim's diff mode and scroll together. The walkthrough runs in its own tab and leaves the person's other tabs alone.

### 6.4 Talking to the helper

- **Arriving at a section**, the plugin sends: `Section 3 of 12: internal/app/move.go, new lines 22-40 (old 22-36). Explain it.` The answer streams into the chat window.
- **A question** goes in as is, with one line naming the current section.
- **Instructions** (appended to the system prompt): answer in at most three short, plain sentences unless asked for more; never change files; always highlight the lines being discussed (`walk_show`; the plugin clears highlights when moving on); to answer "where is X called / defined / used", search, then `walk_goto` there and highlight it; say "searching" before a slow search.
- **Jumps**: when the helper moves the cursor to another place, the plugin remembers where the person was (a stack); back returns there.
- **Status** in the window: thinking, searching, the streamed answer; an error line when the helper fails, with a key to start it again (same session, `--resume`).

### 6.5 Turn snapshots (for "the agent's last turn")

- When taskdeck sees a chat's agent finish a turn, it records a snapshot of the chat's folder without touching the person's files or index: a commit made from a temporary index (`GIT_INDEX_FILE=<temp> git add -A`, `git write-tree`, `git commit-tree`), so untracked files count and ignored ones do not.
- Each snapshot is kept under `refs/taskdeck/snapshots/<task>/<chat>/<n>` so git keeps it; taskdeck keeps the last 20 per chat and deletes older refs. The chat records them as {time, commit}.
- "The agent's last turn" compares the second-newest snapshot with now. With fewer than two snapshots the picker says "No earlier turn recorded yet" and offers the ticket view.
- "Everything on this ticket" compares the merge base of the branch with the task's base branch (recorded on the task when it is created; `resolveBase` for older tasks) with now.

### 6.6 Launching from taskdeck

- `taskdeck walk [--task <id>] [--chat <id>] [--mode last|ticket|commit|flow]` typed in a terminal runs Neovim right in that terminal, for the chat named or the one working in the current folder. From the terminal home the same key opens it in a new taskdeck window; from the Orca panel, in an Orca terminal. Neovim starts with `TaskdeckWalk <mode> <from> <to>`; without `--mode` the picker shows.
- `taskdeck walk --info --json` gives the plugin what it needs for a folder (task, chat, snapshots, base branch), so `:TaskdeckWalk` works inside a Neovim that is already open.
- Normal mode started fresh (no cursor to start from) asks what to walk through, suggesting the areas the ticket changed.
- The terminal home and the Orca panel get the same key and a button.
- `taskdeck doctor` reports when Neovim, the plugin or the bridge is missing.

### 6.7 Layout and switching

- The chat panel is a vertical split on the right of the walkthrough tab (about a third of the width) with a clickable button bar at its top (Neovim's winbar with click handlers) and the input line at its bottom. The code panes keep the rest of the width, so nothing is ever drawn over code.
- Float: the same chat buffer shown in a floating window anchored to the right edge, sized so it covers at most the right third; the code splits take the full width underneath. Switching keeps the conversation and the input text.
- Hide and show keep the conversation; the helper keeps running.
- Every button has a key; the keys are listed in the panel's footer. Mouse support is LazyVim's default (on).
- The mode switch and layout choice are remembered in the plugin's own state file for the next walkthrough.

### 6.8 The helper adapter

The plugin reaches the helper only through `start(options)`, `send(text)`, `on_text(callback)`, `on_activity(callback)` and `stop()`. Claude is the first adapter; another agent that can read files and call MCP tools can be added behind the same calls.

## 7. Risks

- Each answer takes a few seconds and costs model usage; a first search can take 5 to 20 seconds.
- If the helper ever needs a tool that is not allowed, it is refused rather than asking; the instructions and the allowed list must match.
- Keeping the walkthrough's Neovim out of the debugging bridge relies on the bridge being loaded as `require("claude-dap")`; if that changes, a walkthrough Neovim could join the bridge again (it would still work, but the person's other agents could see it).
- Line numbers move if the person edits a file during a walkthrough; the helper re-reads lines through `dap_source` before pointing.
- Snapshots add small git objects; ignored folders such as `node_modules` are left out.

## 8. Calls the author made (for the owner to check)

1. The helper only reads, searches and points; it can never change files.
2. Diff sections come from git and are instant; normal-mode tours are planned by the helper.
3. "The agent's last turn" needs snapshots, so it works only for turns after this ships; the other three views work at once.
4. The plugin lives in the taskdeck repo and LazyVim loads it from there.
5. Answers stream into the window as they arrive.
6. The chat starts as a side panel, never over the code; float and hide are one key or click away, and the last choice is remembered (the owner asked for this 12/29/26).
7. The walkthrough has its own pointing tools (in taskdeck) instead of reusing the debugging bridge, and its Neovim stays out of that bridge; the owner's Neovim config is not changed.
8. `taskdeck walk` in a terminal opens right there; from taskdeck's home it opens where the person is.
9. The helper runs in its own folder and reads the code through `--add-dir`, so taskdeck never mistakes it for a chat.

## 9. Left to the builder

The exact keys (one each for next, previous, line by line, ask, back, close, float or side, hide, and diff or normal; shown in the window's footer; no clash with LazyVim's defaults in the walkthrough tab), window sizes and colours, the hunk-merge distance, and the exact wording of the tour request.
