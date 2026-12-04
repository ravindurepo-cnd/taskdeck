# taskdeck

A terminal home screen for one person's work: coding tasks that run a Claude Code agent in a
git worktree, plus plain tasks (emails, reviews, anything else). Built from `SPEC.md` v1.

```
go build -o taskdeck .        # one binary
./taskdeck                    # the home screen (best run inside tmux)
./taskdeck help               # the CLI
```

## Keys

`j`/`k` or arrows move · `enter` resume · `p` park · `a` add · `/` search · `d` done ·
`n` toggle needs-me · `r` refresh · `esc` clear search · `q` quit (agents keep running)

Park prompt: `note | wake`. Leave it empty for an automatic note from the agent's last
message. A time on its own (`thu 09:00`, `+2h`, `12/10/26 09:00`, `2026-12-10 09:00`,
`tomorrow`) parks until then.

## Answers to the spec's open items (section 14)

Checked on this machine with Claude Code 2.1.336 and tmux 3.6a.

- **Transcripts** live at `~/.claude/projects/<dir>/<session-id>.jsonl`, where `<dir>` is the
  working directory with every character other than a letter or digit replaced by `-`
  (`$CLAUDE_CONFIG_DIR/projects` when that is set). Each line is JSON; `type` is `user` or
  `assistant` for messages, with `message.content` and `message.stop_reason`, which is
  `end_turn` when the agent has finished and is waiting.
- **`claude --resume <id>`** works as expected and continues the same transcript file.
  `claude --session-id <uuid>` lets taskdeck choose the id, so it never has to guess which
  file is newest. Sessions started another way in a task's worktree (`/clear`, a manual
  `claude`) are still found by scanning that worktree's folder.
- **tmux**: taskdeck creates the `taskdeck` session (detached) on first use. Windows are
  named after the task id and addressed by window id, because task ids contain a `.`.

## Choices the spec left open

- Dates are shown as MM/DD/YY. Wake and due times accept both MM/DD/YY and the spec's
  YYYY-MM-DD.
- Parked tasks stay in PARKED whatever their age or needs-me flag; only a passed wake time
  brings them back to NEEDS YOU NOW.
- `sync` sets needs-me when the agent's last turn has ended (it is waiting on you), and clears
  it while the agent is working. `n` lets you set it yourself.
- Brief rewrites run as a detached `taskdeck brief <id>` so parking stays instant. They use
  `claude -p --no-session-persistence --tools ""` from the taskdeck root, so no project
  settings load and no transcript is saved.
- A pasted ticket is kept in `ticket.md`, and every task gets a first `brief.md` when added.
- `resume_max_messages` counts every user and assistant entry, tool calls included.
- The windows taskdeck opens drop to a shell in the worktree when claude exits.

Not built in v1: the brief rewrite "when a task goes idle" (spec section 2). Briefs are
rewritten on park, or with `taskdeck brief <id>`.
