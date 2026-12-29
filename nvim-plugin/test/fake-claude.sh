#!/bin/sh
# Stands in for `claude -p` stream-json in tests: answers every message with two text pieces and
# the end of the turn. FAKE_CLAUDE_FAIL makes it fail at once; FAKE_CLAUDE_LOG records messages.
if [ -n "$FAKE_CLAUDE_FAIL" ]; then
  echo "Not logged in · Please run /login" >&2
  exit 1
fi
printf '%s\n' '{"type":"system","subtype":"init","session_id":"fake-session"}'
while IFS= read -r line; do
  if [ -n "$FAKE_CLAUDE_LOG" ]; then
    printf '%s\n' "$line" >> "$FAKE_CLAUDE_LOG"
  fi
  printf '%s\n' '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"This part "}}}'
  printf '%s\n' '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"checks the chat."}}}'
  printf '%s\n' '{"type":"result","subtype":"success","result":"This part checks the chat."}'
done
