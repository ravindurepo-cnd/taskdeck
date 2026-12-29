#!/bin/sh
# Stands in for `claude -p` stream-json in tests: answers every message with two text pieces and
# the end of the turn. Settings: FAKE_CLAUDE_FAIL fails at once; FAKE_CLAUDE_DIE_ON=n dies on the
# n-th message; FAKE_CLAUDE_DELAY waits before answering; FAKE_CLAUDE_ERROR answers with an error
# result; FAKE_CLAUDE_TOUR answers tour requests with one stop; FAKE_CLAUDE_LOG, _ARGS_LOG and
# _ENV_LOG record the messages, the arguments and the environment. A control request (Stop) is
# acknowledged and not answered.
if [ -n "$FAKE_CLAUDE_ARGS_LOG" ]; then
  printf 'START %s\n' "$*" >> "$FAKE_CLAUDE_ARGS_LOG"
fi
if [ -n "$FAKE_CLAUDE_ENV_LOG" ]; then
  env > "$FAKE_CLAUDE_ENV_LOG.partial" && mv "$FAKE_CLAUDE_ENV_LOG.partial" "$FAKE_CLAUDE_ENV_LOG"
fi
if [ -n "$FAKE_CLAUDE_FAIL" ]; then
  echo "Not logged in · Please run /login" >&2
  exit 1
fi
printf '%s\n' '{"type":"system","subtype":"init","session_id":"fake-session"}'
count=0
while IFS= read -r line; do
  if [ -n "$FAKE_CLAUDE_LOG" ]; then
    printf '%s\n' "$line" >> "$FAKE_CLAUDE_LOG"
  fi
  case "$line" in
    *'"control_request"'*)
      printf '%s\n' '{"type":"control_response","response":{"subtype":"success"}}'
      continue
      ;;
  esac
  count=$((count + 1))
  if [ -n "$FAKE_CLAUDE_DIE_ON" ] && [ "$count" -eq "$FAKE_CLAUDE_DIE_ON" ]; then
    echo "connection lost" >&2
    exit 1
  fi
  if [ -n "$FAKE_CLAUDE_DELAY" ]; then
    sleep "$FAKE_CLAUDE_DELAY"
  fi
  if [ -n "$FAKE_CLAUDE_ERROR" ]; then
    printf '%s\n' '{"type":"result","subtype":"success","is_error":true,"result":"You have hit your usage limit"}'
    continue
  fi
  case "$line" in
    *"Plan a tour"*)
      if [ -n "$FAKE_CLAUDE_TOUR" ]; then
        printf '%s\n' '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"[{\"path\":\"a.go\",\"start_line\":1,\"end_line\":3,\"title\":\"start\"}]"}}}'
        printf '%s\n' '{"type":"result","subtype":"success","result":"tour"}'
        continue
      fi
      ;;
  esac
  printf '%s\n' '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"This part "}}}'
  printf '%s\n' '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"checks the chat."}}}'
  printf '%s\n' '{"type":"result","subtype":"success","result":"This part checks the chat."}'
done
