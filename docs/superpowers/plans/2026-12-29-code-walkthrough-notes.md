# Code walkthrough: rulings and deferred findings

Built 12/29/26 from [the plan](2026-12-29-code-walkthrough.md). Final review: one fresh reviewer, "with fixes"; all Critical and Important findings fixed with tests.

## Rulings

- Task 1: Ruling: Snapshot gains Ref (the git ref keeping it) so pruning can delete it; snapshots run from Sync (CLI sync and the home refresh) after the per-task lock, one goroutine per finished turn — cost if wrong: none.
- Task 2: Ruling: the plugin is embedded from package main (walkplugin.go; go:embed cannot reach ../nvim-plugin from internal/app) and InstallWalkPlugin takes an fs.FS — cost if wrong: none.
- Task 2: Ruling: WalkCommand returns WalkLaunch{Directory, Command, Environment}; the plugin folder is added with `lua vim.opt.rtp:prepend([==[…]==])` so paths with spaces work — cost if wrong: a path containing ]==] breaks it.
- Task 2: Ruling: TicketFrom tries the base branch, then origin/<base>; "" when neither has a merge base — cost if wrong: the ticket view is offered only when a base is known.
- Task 3: Ruling: walk-tools is dispatched before app.Open (no taskdeck home needed, starts fast); the Lua side returns {"text","isError"} JSON, and a non-JSON answer is passed through as text — cost if wrong: none.
- Task 4: Ruling: Lua modules use the usual `local M = {}` module table (the Neovim idiom) while every other name is spelled out — cost if wrong: a rename.
- Task 4: Ruling: test paths also match ^tests?/ (a top-level test folder) besides the plan's four patterns — cost if wrong: none.
- Task 5: Ruling: state.lua (the shared walkthrough record and highlight namespace) is created here, before Task 6, because the tools need it — cost if wrong: none.
- Task 5: Ruling: a new walk_show clears every earlier helper highlight (one thing pointed at a time); the note is virtual text at the end of the first line — cost if wrong: none.
- Task 5: Ruling: test/run.lua resolves its own folder to a full path (a relative one broke programs started in other folders) — test-only — cost if wrong: none.
- Task 6: Ruling: the key list is the chat's first message and the input's top bar, not a statusline — LazyVim uses one global statusline (laststatus=3), so a per-window footer would never show — cost if wrong: none.
- Task 6: Ruling: the plugin loads from a -c command (rtp, package.path, dofile of plugin/taskdeck-walk.lua) instead of --cmd rtp — lazy.nvim resets the runtime path during startup — cost if wrong: none; covered by TestWalkCommandKeepsTheDebugBridgeOut.
- Task 6: Ruling: :TaskdeckWalk waits for VimEnter during startup; a walkthrough opened by taskdeck closes Neovim's other tabs and quits Neovim on \q (confirm qall, so unsaved edits are asked about) — cost if wrong: a person who opened other tabs in that Neovim is asked before they close.
- Task 6: Ruling: the chat buffer is not filetype markdown (LazyVim turns on spell and markdown linters for it); it uses Tree-sitter markdown highlighting directly. The input sets b:completion=false so the completion menu cannot take Enter — cost if wrong: none.
- Task 6: Ruling: untracked files count as added sections (git diff alone leaves them out); the walkthrough's paths are relative to the repository's top folder — cost if wrong: none.
- Task 7: Ruling: a walkthrough's tmux window has no task tag (Kind "walk", title "⌕ <task>") so FindWindow/FindChatWindow never mistake it for the task's chat window — cost if wrong: none.
- Task 7: Ruling: `taskdeck walk` works in any git folder no task knows (WalkCallerFor: a stand-in caller for the repository); "last turn" is then unavailable — cost if wrong: none.
- Task 7: Ruling: walk --info no longer goes through resolveCaller, which prints an "assumed chat" line to stdout and would break the JSON — TestWalkInfoPrintsOnlyJSON — cost if wrong: none.
- Task 7: Ruling: the ticket range falls back to a local main or master when the repository has no configured or remote default branch — cost if wrong: a repository whose base is another branch shows the ticket from that branch's merge base only when configured.
- Task 7: Ruling: TASKDECK_WALK_LAUNCHED=1 marks a Neovim taskdeck opened only for the walkthrough (Neovim reads an empty variable as unset, so the empty task id of a folder no task knows could not mark it); closing quits that Neovim — found in the live check.
- Task 7: Ruling: run() defers WaitForSnapshots, so one-off commands (taskdeck sync) do not exit mid-snapshot; not unit-tested (one deferred call; WaitForSnapshots itself is tested) — cost if wrong: a leftover temporary index file in TMPDIR.
- Task 7: Ruling: the helper's sentences are capped at 15 words and it no longer says "Searching…" itself (the chat already shows a searching line) — from the live check.
- Task 7: Ruling: the Orca panel keys test was extended in an existing test; its failure before the change was not watched (node's output format hid the count) — cost if wrong: none; the assertions fail without the 'w' case.
- Final: Ruling: the reviewer's "declined to judge" items — (a) real not-logged-in / stdin-merging behaviour: moot now that one turn runs at a time and error results are shown; (b) the default menu path in the owner's LazyVim: checked live, the snacks picker shows and opens the range; (c) model choice: stands (spec accepts the cost); (d) doctor not checking the plugin: stands, the plugin is embedded; (e) Orca w on non-code tasks: stands, it answers with a clear message — cost if wrong: none.

## Review fixes

- C1 last turn shows untracked files as deleted+added — ui_spec "the last turn shows a file the agent made earlier as unchanged, not deleted" RED→GREEN; diff now compares against a now-tree (copy of index + add -A + write-tree); ls-files pass removed. Overturns the Task 6 ruling on untracked files.
- I2 paths with spaces/quotes/accents — sections_spec "paths with spaces quotes and accents are read right", ui_spec "file names with spaces and accents open with their lines" RED→GREEN (core.quotePath=false, explicit a/ b/ prefixes, trailing tab stripped, C-style unquote).
- I3 turn counting after death/restart — helper_spec "alive is false once the helper has exited", ui_spec "after the helper restarts a tour is read as a tour", "a helper that never started begins a new conversation when started again" RED→GREEN (one turn in flight replaces sent/answered; resume only after system/init).
- I4 error results and thinking status — ui_spec "a helper error is shown in the chat", "the chat says the helper is thinking until it answers" RED→GREEN.
- I5 mode switch in flow quits Neovim — ui_spec "switching modes in a code tour never quits Neovim" RED→GREEN (close_view without quitting; toggle shows the picker without closing).
- I6 helper could write via git --output / hooks — helper_spec "the command allows only reading tools" RED→GREEN, walktools TestWalkGitRefusesWritingOptions, TestWalkGitRunsReadOnlyGit RED→GREEN; probe with real claude: 0 hooks fired, tools [Glob, Grep, Read].
- I7 environment and hooks make Orca/Rex see the helper — helper_spec "the helper's environment leaves out Orca, Rex and taskdeck variables" RED→GREEN (+ disableAllHooks, --restricted).
- I8 quick moves queue a turn per section and stale pointers — ui_spec "moving quickly asks only about the newest section", "a pointer from an answer the person moved past is not shown" RED→GREEN; "next and previous…" updated to the new behaviour.
- I9 snapshots slow and unserialized — TestSnapshotKeepsForceAddedIgnoredFiles, TestSnapshotLeavesOutBigUntrackedFiles, TestSnapshotsOfOneChatRunOneAtATime RED→GREEN; 2-minute time limit (untested, one context call).

## Deferred minors

- snapshot refs are never removed when a task is done, and refs from an interrupted run are not pruned.
- closing the walkthrough tab with :tabclose (not \q) leaves the helper running; the delayed SIGTERM never fires when Neovim quits.
- key restore uses maparg(...,true), which can restore a buffer-local mapping into the wrong buffer.
- LazyVim's persistence.nvim saves the walkthrough as the folder's session on quit.
- big or binary files are read whole / shown as text in the view.
- renamed files get an empty before side; a pure rename has no section.
- walk_read uses bufnr(path), which treats brackets in paths as a pattern.
- walk-tools calls to Neovim have no time limit (a Neovim waiting at a prompt hangs the helper).
- a repository with no commits cannot open even the code tour.
- the ticket range prefers a local base branch over origin/<base>, which may be stale.
- the README does not say how to get :TaskdeckWalk in the person's own LazyVim; the code-tour opening note does not suggest the ticket's areas.

## Live checks

- Task 7: Live check (12/29/26): real LazyVim + real helper in a scratch repo (TASKDECK_HOME and XDG_STATE_HOME pointed at scratch folders, own tmux server): diff side by side, section 1 explained with a pointer note, Tab to section 2 (new file), a question answered with a search and a highlight, float/side switch, normal-mode tour of 4 stops, \q quits Neovim and stops the helper and walk-tools; files untouched. The owner's own config shows two startup errors (plugins.bgcolor returns more than one value; plugins/theme.lua missing) that need Enter — not ours.
- Final: suite after the pass — go test ./... (race) all ok, nvim plugin 43/43 (three runs), orca plugin 49/49; live check repeated (menu path, walk_git history question, \q stops everything).
