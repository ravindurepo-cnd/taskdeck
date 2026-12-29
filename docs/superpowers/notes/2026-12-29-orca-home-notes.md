# taskdeck in Orca, rebuilt: notes (12/29/26)

Branch `orca-home`, 9 commits on main 07eb9c5. All Go tests (with the race detector) and the plugin's 15 tests pass.

## Decisions I made along the way

- Task 1: Ruling: the new agent type is AgentSession (the client already had Agent for worktree status); a terminal's PaneKey is tabId:leafId from terminal list — cost if wrong: none.
- Task 2: Ruling: new or resumed is read from the start command (--session-id means new, its prompt follows --), so the Surface interface stays as it is — cost if wrong: a future agent with other flags needs its own check.
- Task 2: Ruling: chats Orca launches do not get TASKDECK_CHAT (agent launch takes no environment); the taskdeck skill falls back to finding the chat by folder — cost if wrong: a folder with several chats asks which one.
- Task 2: Ruling: a chat in a folder inside a shared workspace still opens as a terminal that changes into the folder (agent launch starts at the workspace root) — cost if wrong: that chat ignores the Chat | CLI setting.
- Task 2: Ruling: the guess by agent type is removed; two older tests (TestTerminalNeverOpensAChatRunningInOrcaTwice, TestNewChatInOrcaIsAChildWorkspace) now give their chats Orca's lasting ids and expect Orca's launch — cost if wrong: chats saved before this change and never reopened are found only by their old handle until Orca restarts, then reopen as a resumed terminal.
- Task 3: Ruling: the main chat is never retired when Orca stops showing it (the task would be left with no live chat); reopening resumes it in a terminal — cost if wrong: a closed main chat stays listed.
- Task 3: Ruling: a task is moved to history only when Orca listed its worktree before (Task.InOrca) and the folder is gone from disk too — cost if wrong: a worktree removed from Orca's list but left on disk keeps its task live.
- Task 3: Ruling: each refresh asks Orca for its worktree list and its agent list (one call each), plus a tab list only for a terminal chat missing from the agent list — cost if wrong: a little more time per refresh with Orca running.
- Task 4: Ruling: the checklist key is O, not o (o already opens a task); the checklist is one dialog with a Leave · Bring in · Delete · Ignore row per worktree (←→ choose, ⏎ apply, esc later) instead of b/x/i keys — cost if wrong: none.
- Task 4: Ruling: unlinked worktrees leave out each Orca project's own checkout and the taskdeck folder; a worktree held by any task, live or in history, is not unlinked — cost if wrong: an archived task's leftover worktree is never offered for deletion here.
- Task 4: Ruling: "unpushed" means commits not on the upstream, or on no remote when the branch has no upstream — cost if wrong: a branch whose commits exist only under another remote name counts as pushed.
- Task 4: Ruling: Done and Delete remove only worktrees Orca lists for the task (InOrca); the terminal version's own worktrees are left on disk as before — cost if wrong: none.
- Task 4: Ruling: the tests run the start-up steps one at a time (the test runner cannot run a batch of commands) — test-only.
- Task 5: Ruling: Ask in Orca starts with the assistant's instructions as its first message (agent launch takes no system prompt) — cost if wrong: the instructions show as the first message of the Ask chat.
- Task 5: Ruling: inside Orca (ORCA_PANE_KEY set) every taskdeck command counts as "here = Orca", so chats opened from an Orca tab open in Orca — cost if wrong: none.
- Task 5: Ruling: three older tests of replaced behaviour were removed (Ask as an Orca terminal; walkthrough tab found by title) and one updated to the new setup message; TestWalkInOrcaReusesItsTab and TestAskInOrcaLaunchesAChatInTheTaskdeckFolder replace them — cost if wrong: none.
- Task 5: Ruling: the walkthrough tab finds itself by ORCA_PANE_KEY, assumed to be the same "<tab>:<pane>" key terminal list reports — to be confirmed in the live check.
- Task 6: Ruling: the plugin asks for workspace:write on top of the old access (to focus a tab and show a workspace); version 0.2.0 — cost if wrong: the owner must approve again, as expected.
- Task 6: Ruling: shortcut failures and "open a worktree first" are told through a desktop alert titled taskdeck (a command has no other way to speak) — cost if wrong: none.
- Task 6: Ruling: Orca's bundle showed no existing use of ⌘⇧H or ⌘⇧W, but shortcuts may be stored in another form; to be confirmed live — cost if wrong: a different key.
- Final: Ruling: ties in a transcript's start time fall back to file time (the old order) — an older test depended on it — cost if wrong: none.
- Final: Ruling: an Orca terminal outside tmux counts as Orca (so agents and Ask in Orca open tasks in Orca); inside tmux, and for the tmux bar's commands, never — cost if wrong: a taskdeck run by hand in a plain Orca terminal opens chats in Orca.
- Final: Ruling: a chat found in Orca takes a transcript only if written in the last 10 minutes; an idle one stays unlinked until it is used — cost if wrong: an idle found chat shows no status until its next message.
- Final: Ruling: older test updated: TestCreateTerminalQuotesTheCommand's reply now carries a pane (otherwise the new fallback lookup runs) — test-only.

## Final review

- Final review: opus reviewer, 1 critical, 6 important, 8 minor; all critical and important fixed in one pass.
- Final: fixed wrong transcript for pending chats — TestBroughtInChatTakesItsLiveTranscriptNotAnOldOne, TestTwoNewChatsInOneFolderEachGetTheirOwnTranscript RED→GREEN, suite green (race)
- Final: fixed twin chats for chats saved before panes — TestChatsSavedBeforePanesAreNotAddedTwice RED→GREEN
- Final: fixed second tab on an unreadable tab list — TestOpenWithAnUnreadableTabListOpensNothing RED→GREEN
- Final: fixed tmux behaving as Orca — TestHereIsOrcaInOrcaButNeverInsideTmux RED→GREEN, TestOrcaHomeCreatesItsTabOnce (TASKDECK_HERE in the home tab) RED→GREEN
- Final: fixed state wiped by a new code task — TestAddCodeTaskCreatesWorktreeAndStartsInvestigation (keeps OrcaChecklistDone) RED→GREEN
- Final: fixed removal of a main checkout or another task's folder — TestDeleteNeverRemovesAMainCheckoutOrAnotherTasksFolder, TestWorktreesMarkTheMainCheckout RED→GREEN
- Final: fixed new tab without a pane — TestCreateTerminalFindsItsPaneWhenTheReplyHasNone RED→GREEN (live check already showed the reply carries paneKey; this is a fallback)

## Left for later (small)

- Done says "worktree left at …" even after removing it.
- refresh cost — worktree ps three times per refresh; LoadBoard reads every archived task's chats; no time limit on the not-in-taskdeck count.
- chats found in Orca are always Claude and idle (Orca's state not mapped; a Codex chat would reopen as Claude).
- Close closes the chat's whole tab, so moving a chat out of a split tab closes the other pane too.
- walkthrough tab clean-up — WalkPane left stale after closing itself; a Neovim error is never seen; a walkthrough in a shared workspace folder leaves its tab open.
- "not in taskdeck" is a header count, not a short list.
- minimum Orca version still 1.4.291; the new commands were checked on 1.4.326.
- X runs git status on the screen's thread (a brief pause on a large worktree).

## Live check

- Task 7: Live check (12/29/26) with the new build, a scratch taskdeck home and one throwaway quickbooks-service worktree (owner's Q25), all removed after: taskdeck add made the worktree through Orca; the main chat started as Orca's own agent (terminal view, per the owner's setting) with its pane saved; reopening switched to the same tab (no new tab); a refresh linked the chat to its real Claude transcript; ORCA_PANE_KEY inside a tab equals tab:leaf from terminal list; orca worktree activate works; a walkthrough tab (taskdeck walk --orca) showed its menu, and quitting Neovim closed its own tab.
- Task 7: Not checked live yet (needs the owner): taskdeck orca setup adding the taskdeck folder, approving the 0.2.0 plugin, ⌘⇧H/⌘⇧W focusing tabs with keys working.
