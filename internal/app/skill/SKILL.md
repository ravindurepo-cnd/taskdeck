---
name: taskdeck
description: Split work into new chats, start new tasks, or hand this chat off, through the taskdeck command. Use only when the person asks to split work, start a separate ticket, or start fresh.
---

# taskdeck

You are running inside a taskdeck task. taskdeck keeps the person's tasks and the chats that work on them.

Only act when the person asks. Never split work or hand off on your own.

## Write the brief yourself

Every command below takes a brief on stdin. Write it from what you know, short (at most 15 lines):
Goal, Done so far, Next action, Open questions, Key files. Never paste the conversation.

## Commands

- New chat for part of this task, in its own worktree branched from yours:
  `taskdeck chat new --name "<short name>" --brief - <<'EOF' … EOF`
  Add `--same-worktree` when the person wants it in this folder.
- New task for a separate ticket:
  `taskdeck task new --title "<title>" --ticket <KEY> --brief - <<'EOF' … EOF`
  If this repo's instructions say pull requests target a branch other than the default one, pass `--base <that branch>`.
- Hand this chat off to a fresh chat (when the person says start fresh, or this chat is too long):
  `taskdeck handoff --brief - <<'EOF' … EOF`
- Record what happened on the task: `taskdeck update "<plain words>"`.

Each command prints what it did; tell the person in one line.
