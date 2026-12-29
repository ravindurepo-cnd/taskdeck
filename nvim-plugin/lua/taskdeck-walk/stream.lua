-- Reads the helper's stream-json output (claude -p --output-format stream-json) line by line.
local M = {}

--- Calls handlers for one decoded event: text deltas, tool uses, the end of a turn and the
--- session id; every other event is ignored.
local function dispatch(event, handlers)
  if event.type == "stream_event" then
    local inner = event.event or {}
    local delta = inner.delta or {}
    if inner.type == "content_block_delta" and delta.type == "text_delta" and handlers.text then
      handlers.text(delta.text or "")
    end
  elseif event.type == "assistant" and handlers.tool then
    for _, item in ipairs((event.message or {}).content or {}) do
      if item.type == "tool_use" then
        handlers.tool(item.name, item.input or {})
      end
    end
  elseif event.type == "result" and handlers.done then
    handlers.done(event)
  elseif event.type == "system" and event.subtype == "init" and handlers.session then
    handlers.session(event.session_id)
  end
end

--- A reader whose feed(chunk) takes output as it arrives, split anywhere, and skips lines that
--- are not JSON.
function M.new(handlers)
  local buffered = ""
  return {
    feed = function(chunk)
      buffered = buffered .. chunk
      while true do
        local newline = buffered:find("\n", 1, true)
        if not newline then
          return
        end
        local line = buffered:sub(1, newline - 1)
        buffered = buffered:sub(newline + 1)
        local decoded, event = pcall(vim.json.decode, line)
        if decoded and type(event) == "table" then
          dispatch(event, handlers)
        end
      end
    end,
  }
end

return M
