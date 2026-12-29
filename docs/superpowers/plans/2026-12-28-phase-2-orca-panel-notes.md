# Phase 2 build notes

Decisions made while building (each with what it costs if wrong), and findings left for later. Copied from the build ledger on 12/29/26.

## Rulings

- Task 1: Ruling: NewChatRequest gains Here (set by the home screen's s and the panel's chat.new) so a person's new chat starts where the person is, while an agent's (CLI) starts where the agent runs — the plan said "s uses chosenSurface" but the TUI resolves the task's main chat as caller — cost if wrong: none.
- Task 1: Ruling: a move closes the chat in Orca by the terminal its lookup finds (not only the stored handle), then waits up to 3 s for the agent to exit before resuming — Close keeps the stored-handle-only rule for retire/handoff — cost if wrong: a slow-exiting agent makes the first move ask again.
- Task 1: Ruling: TestOpenOrcaChatCreatesTerminalAndSwitches and TestOpenOrcaChatFocusesExistingTerminal now set Here = orca (opened from Orca), since an Orca chat opened from the terminal now opens in the terminal — cost if wrong: none.
- Task 2: Ruling: the main-chat lookup for handoff and new chat lives in app as CallerFor(taskID, chatID) and its test is in the app package (the rpc package has no app fixtures) — cost if wrong: none.
- Task 2: Ruling: orcaHomeFor uses the chat's own folder when Orca's workspace list cannot be read, and a chat whose workspace Orca made (OrcaWorkspace set) uses its folder without asking — a just-created workspace may not be listed yet — cost if wrong: a chat in an unlisted folder fails to open with Orca's own error instead of taskdeck's.
- Task 2: Ruling: the Orca Ask terminal's handle is remembered in memory by the rpc process, so c again focuses it instead of opening another; a restart forgets it — cost if wrong: one extra Ask terminal after a restart.
- Task 2: Ruling: TestRefreshIsSingleFlight now waits for its first refresh before the test ends (a cleanup race showed up once the refresh did more work) — test-only — cost if wrong: none.
- Task 3: Ruling: `orca plugin validate` could not run (installed Orca 1.4.237 has no plugin command); the manifest is checked against Orca's v1.4.324 manifest reference by hand, and validate runs in Task 7 — cost if wrong: a manifest fix after the update.
- Task 3: Ruling: the client accepts calls as soon as the process exists (stdin buffers before "spawn"), not only once it reports running — a panel's first board.get would otherwise race the start — cost if wrong: none.
- Task 4: Ruling: hint.refresh goes out at once on the first event, then at most once more at the end of each 500 ms window (leading and trailing) — a refresh is never lost when events keep coming — cost if wrong: one extra refresh per burst.
- Task 4: Ruling: taskdeck.open runs `orca plugin open local.taskdeck --panel home` (development-folder key); a catalog install for teammates will need its own key later — cost if wrong: the status bar item does not open the panel for a catalog install.
- Task 4: Ruling: the status bar test expects "1 need you" (the stand-in board has one task needing you), not the plan's "2 need you" — cost if wrong: none.
- Task 4: Ruling: the refresh test now checks the real rule (a burst → the first refresh at once plus one at the end of the window, 2 in all) and every test's worker is shut down in afterEach — the first version raced the trailing refresh and, on failure, left its engine running so the test run never ended — cost if wrong: none.
- Task 5: Ruling: a shared fixtures.ts holds the sample board the panel tests use — cost if wrong: none.
- Task 6: Ruling: the card's buttons and a sixth view test (dialog fields and errors) go beyond the plan's list; actions refresh the board right after they finish (hint.refresh) — cost if wrong: none.
- Task 7: Ruling: Orca.Version and VersionAtLeast live in the orca package; doctor's Orca check runs only when an Orca program is configured — cost if wrong: none.
- Final: Ruling: declined "terminal home uses Here = tmux inside an Orca terminal" — owner's 12/29/26 call — cost if wrong: none.
- Final: Ruling: declined "panel handoff starts the new chat where the old one ran" — a handoff continues the same chat's place — cost if wrong: the person presses m once.
- Final: Ruling: declined "an exited agent's Orca terminal still counts as open" — phase 1 assumption; m handles it — cost if wrong: one extra press.
- Final: Ruling: declined "isSessionRunning relies on the session id in process arguments" — phase 1 — cost if wrong: a /resume'd session inside claude is missed.
- Final: Ruling: declined "task ids over rpc not checked for traversal" — the store validates ids (idCharacters) — cost if wrong: none.
- Final: Ruling: declined "state.json written by two processes without a lock" — phase 1 — cost if wrong: a lost assistant-session id.
- Final: Ruling: declined "taskdeck.open uses the development key only" — catalog install is later — cost if wrong: none now.
- Final: Ruling: declined "Park has no wake time, Edit cannot clear Next, no restore in the panel" — not in 6.8's list — cost if wrong: use the terminal home for those.
- Final: Ruling: declined "--base starting with -" — phase 1 path — cost if wrong: git refuses it.
- Final: Ruling: declined "1-9 select rather than open" — matches the terminal home — cost if wrong: none.
- Final: Ruling: the double-press guard lives in the terminal home (rpc already handles one request at a time); a home screen and the panel moving the same chat at the same moment is not locked across processes — cost if wrong: a very unlikely second agent on one chat.
- Final: Ruling: new tasks from the panel default to "other" as in the terminal home, with repo, branch and brief sent only for code tasks — cost if wrong: none.

## Deferred minors

- when the terminal home holds the background lock, alerts go through osascript, not Orca.
- the rpc Notify counts an alert as sent even when the worker cannot show it.
- register the worker's handlers before awaiting settings.
- rpc handles requests one at a time; panel actions queue behind refreshes.
- with Orca briefly unreachable, the panel starts chats in the hidden tmux session.
- write-back keys on Surface, so an Orca-made workspace stops getting comments once its chat is opened from the terminal.
- a chat running outside both places (e.g. iTerm) can be marked moved without moving.
- the card hides the single chat's place ("in Orca"/"in terminal").
- c focuses a remembered Ask terminal whose assistant has exited; no panel key for assistant.clear.
- raw Orca errors (selector_not_found) when Orca's workspace list cannot be read.
- the worker's environment lacks shell-rc variables for claude -p and tmux (check in the live run).
- capitalized user-facing Go error strings; import grouping in assistant.go.
