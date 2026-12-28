# Where Claude Code keeps session transcripts

Verified on 12/05/26 on macOS with Claude Code 2.1.336 (2.1.337 installed later).

## Folder

`~/.claude/projects/` (or `$CLAUDE_CONFIG_DIR/projects/` when that is set) holds one folder
per working directory. Each session is a file named `<session-id>.jsonl` in the folder of the
directory it was started in. `claude --session-id <uuid>` chooses the id; `claude --resume <id>`
appends to the same file.

## Encoding rule

The folder name is the absolute working directory with **every character that is not a
letter or a digit replaced by `-`**. A leading `/` therefore becomes a leading `-`, and `/.`
becomes `--`.

Checked against real folders on this Mac:

| Working directory | Folder under `~/.claude/projects/` |
|---|---|
| `/Users/user/Documents/CutDry/cut-and-dry` | `-Users-user-Documents-CutDry-cut-and-dry` |
| `/Users/user/Documents/CutDry/cut-and-dry/.claude/worktrees/psup-2380-writers` | `-Users-user-Documents-CutDry-cut-and-dry--claude-worktrees-psup-2380-writers` |
| `/Users/user/orca/workspaces/cut-and-dry/S-W-route-522` | `-Users-user-orca-workspaces-cut-and-dry-S-W-route-522` (matched to a running `claude` whose cwd is that path) |
| `/private/tmp/claude-501/s/…/scratchpad/resume-probe` | `-private-tmp-claude-501-s-…-scratchpad-resume-probe` (created by a probe session) |

Different directories can encode to the same folder (`/a/b-c` and `/a/b/c`), so taskdeck also
reads the `cwd` recorded in the transcript and only trusts an exact match. `adopt` goes
further: it links only transcripts whose recorded `cwd` is exactly the worktree path.

## File format

JSON lines. The entries taskdeck reads:

- `type` is `user` or `assistant` for messages; other types (`mode`, `attachment`,
  `file-history-snapshot`, `last-prompt`, …) are skipped.
- `isMeta: true` marks injected user entries (skill text, reminders); `isSidechain: true`
  marks subagent traffic. Both are skipped.
- `timestamp` (RFC 3339, UTC) and `cwd` are on every message.
- `message.content` is a string for a typed prompt, or a list of blocks (`text`,
  `thinking`, `tool_use`, `tool_result`).
- `message.stop_reason` is `end_turn` on the assistant entries of a finished turn, which is
  how taskdeck knows the agent is waiting for the user.
- Files named `<id>.orphaned-….jsonl` are leftovers and are ignored.

`internal/claude/transcript_test.go` (`TestProjectDirEncoding`) pins the rule with these paths.

## Chat state

taskdeck reads chat state from `claude agents --json --all` (Claude Code 2.1.349): background
sessions carry `state` (working, blocked, done, failed, stopped) and, when blocked, `waitingFor`;
live interactive sessions carry `status` (busy, waiting, idle). The transcripts in this folder
are the fallback when a session is not listed.
