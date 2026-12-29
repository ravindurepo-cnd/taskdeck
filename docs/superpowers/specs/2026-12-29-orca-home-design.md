# taskdeck in Orca, rebuilt — Design

Decided with the owner on 12/29/26 in a question-by-question session (Q1–Q25, all "yes"). Replaces the
right-sidebar panel from phase 2. The engine and the terminal (tmux) version stay as they are.

## Why

In Orca, taskdeck opened new tabs all the time, the walkthrough left an empty terminal when it closed,
the panel needed a click before keys worked, and the list sat above the card in a narrow sidebar. The
terminal version is seamless; Orca should feel the same while using Orca's own worktrees and chats, so
Orca's features (its chat view, agent status, bots, phone app) keep working.

## What the person gets

1. **Home tab.** taskdeck's home screen (the same program as the terminal home: list and card side by
   side, full screen, numbers, arrows, Enter, `w`, `m`…) runs in one tab of a "taskdeck" entry at the top
   of Orca's left bar (the taskdeck folder, added to Orca once, with the owner's permission). It shows on
   the phone too, since Orca's phone app shows terminals.
2. **Shortcuts.** Cmd+Shift+H (a key Orca does not use) shows the home tab with the keyboard in it,
   creating the tab if it is gone; pressing the status bar's "N need you" does the same. Cmd+Shift+W, in a
   worktree, opens that chat's walkthrough as a tab of the worktree, or goes back to it.
3. **Tasks are Orca worktrees; chats are Orca chats.** A new code task's worktree is created by Orca.
   Chats open in the view the person's Orca "Chat | CLI" setting picks. Each chat is remembered by Orca's
   own ids (its session id, and for a terminal its tab and pane), never by a tab handle, so opening a chat
   switches to its tab even after Orca restarts and never makes a second one.
4. **Old conversations reopen as terminal tabs** (Q23): Orca can only continue a Claude conversation in a
   terminal. New chats follow the setting.
5. **Chat-view tabs** (Q24): Orca refuses to switch to a chat-view tab by command, so Enter on such a chat
   brings up its worktree; the person may need one click on the tab.
6. **Walkthrough** opens as a tab in its worktree, one per chat. Closing it closes the tab and returns to
   the chat; no empty terminal is left.
7. **Two-way sync.**
   - Tasks made in taskdeck appear in Orca (their worktrees are Orca's).
   - Chats started directly in Orca in a task's worktree appear under that task.
   - Orca worktrees that belong to no task show in a short "Not in taskdeck" list. The first time, taskdeck
     shows them as a checklist: **bring in** (becomes a task), **delete** (removed from Orca), or **ignore**
     (never shown again).
   - **Done** finishes a task: it goes to history and its Orca worktree is removed only when nothing is
     unsaved or unpushed; otherwise taskdeck asks. **Delete** is for rubbish: one confirmation, warning
     about unsaved work, then the task and its worktree go.
   - A worktree removed in Orca moves its task to history; a chat closed in Orca is retired. Nothing is
     erased without a record.
8. **Ask** opens as an Orca chat in the taskdeck entry.
9. **Kept:** the status bar's "N need you" and desktop alerts. **Dropped:** the right-side panel.
10. **Unchanged:** the engine's data, the terminal (tmux) version, which keeps working without Orca.

## What Orca allows (checked 12/29/26, Orca 1.4.326)

- A plugin cannot draw a full-screen page of its own; only custom editors for a file type, and nothing
  moves keyboard focus to them. A terminal can be focused (`terminal.focus`, worker).
- The phone app shows terminals and chats, not plugin screens.
- `orca agent launch --agent claude --worktree path:<dir> [--prompt] [--focus]` starts a chat in the
  person's chosen view. A chat-view result is `{kind: "structured", sessionId, tabId}`; a terminal result
  is `{kind: "terminal", handle, paneKey}`. Orca's session id is not Claude's; Claude writes its transcript
  under `~/.claude/projects/<folder>` as usual.
- `orca agent list --worktree path:<dir> --json` lists chats and terminal agents with `orcaSessionId`,
  `kind`, `state` (working, blocked, waiting, done), `paneKey`, `title`; `orca agent show <id>` lists
  where one is open (`places`, empty when closed).
- `orca terminal list --json` gives `handle`, `tabId`, `leafId` (a pane key is `<tabId>:<leafId>`),
  `worktreePath`, `title`. `terminal switch` cannot address a chat-view tab.
- A terminal's tab stays open after its command ends, even with `exec`; `orca terminal close --terminal
  <h> --tab` closes it.
- Plugin worker: `workspace.readContext` (focused workspace), `workspace.open`, `terminal.focus`,
  `notifications.show` (title and body only — an alert cannot carry a click action), `statusBar.update`;
  manifest `keybindings` and `statusBarItems` run plugin commands.
- `orca worktree create`, `orca worktree rm [--force] [--delete-branch]`, `orca worktree list --json`,
  `orca repo add --path <p> --kind folder`.

## Approaches

1. **Home as a pinned terminal tab running the existing home (chosen, Q14).** Same program as the
   terminal version, keys work immediately (`terminal.focus`), phone access for free; jumps go to Orca's
   own worktrees and chats.
2. A custom-editor page in the plugin: native look, but no keyboard focus and no phone access, and a
   second copy of every screen.
3. Keep the sidebar panel and fix it: the focus and layout limits are Orca's, so it cannot become
   seamless.

## Not possible, told to the owner

Clicking a desktop alert cannot open the chat (Q22): Orca's alerts take only a title and body. The alert
text says which shortcut goes home.
