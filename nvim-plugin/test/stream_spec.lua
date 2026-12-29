local stream = require("taskdeck-walk.stream")

local function collect()
  local seen = { text = {}, tools = {}, done = 0, session = nil }
  local reader = stream.new({
    text = function(delta) table.insert(seen.text, delta) end,
    tool = function(name, input) table.insert(seen.tools, { name = name, input = input }) end,
    done = function() seen.done = seen.done + 1 end,
    session = function(id) seen.session = id end,
  })
  return reader, seen
end

local delta = function(text)
  return vim.json.encode({ type = "stream_event", event = { type = "content_block_delta", delta = { type = "text_delta", text = text } } })
end

return {
  ["stream passes text deltas in order"] = function()
    local reader, seen = collect()
    reader.feed(delta("It keeps ") .. "\n" .. delta("the chat.") .. "\n")
    assert(table.concat(seen.text) == "It keeps the chat.", vim.inspect(seen.text))
  end,
  ["stream reports tool uses"] = function()
    local reader, seen = collect()
    reader.feed(vim.json.encode({ type = "assistant", message = { content = {
      { type = "text", text = "Looking." },
      { type = "tool_use", name = "mcp__walk__walk_show", input = { side = "after", start_line = 4 } },
    } } }) .. "\n")
    assert(#seen.tools == 1 and seen.tools[1].name == "mcp__walk__walk_show" and seen.tools[1].input.start_line == 4)
  end,
  ["stream reports the end of a turn"] = function()
    local reader, seen = collect()
    reader.feed(vim.json.encode({ type = "system", subtype = "init", session_id = "s-1" }) .. "\n")
    reader.feed(vim.json.encode({ type = "result", subtype = "success", result = "hi" }) .. "\n")
    assert(seen.session == "s-1" and seen.done == 1)
  end,
  ["stream survives split lines and junk"] = function()
    local reader, seen = collect()
    local line = delta("whole")
    reader.feed("not json\n" .. line:sub(1, 10))
    reader.feed(line:sub(11) .. "\n{\"type\":\"rate_limit_event\"}\n")
    assert(table.concat(seen.text) == "whole", vim.inspect(seen.text))
  end,
}
