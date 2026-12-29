-- The Neovim side of the helper's tools (`taskdeck walk-tools` calls tools.call through
-- nvim --server --remote-expr): show lines, go to a place, read lines.
local state = require("taskdeck-walk.state")

local M = {}

--- The tool's answer as walk-tools reads it.
local function answer(text, is_error)
  return vim.json.encode({ text = text, isError = is_error })
end

--- A path from the helper, relative to the repository's top folder unless it is absolute.
local function full_path(walk, path)
  if type(path) ~= "string" or path == "" then
    error("a path is needed")
  end
  if path:sub(1, 1) == "/" then
    return path
  end
  return (walk.root or walk.folder) .. "/" .. path
end

--- Opens path at line in the walkthrough's main code window. Somewhere other than the step's own
--- code, it remembers where the person was (for back) and records the place as a dot under the
--- step it was asked from.
local function open_file(walk, path, line)
  if vim.fn.filereadable(path) == 0 then
    error("not readable: " .. path)
  end
  local window = walk.windows.after
  local own = walk.is_own_place and walk.is_own_place(path, line or 1, line or 1)
  if not own then
    table.insert(walk.back_stack, walk.remember_place and walk.remember_place() or {
      buffer = vim.api.nvim_win_get_buf(window), cursor = vim.api.nvim_win_get_cursor(window) })
    if walk.leave_diff then
      walk.leave_diff()
    end
  end
  local buffer = vim.fn.bufadd(path)
  vim.fn.bufload(buffer)
  vim.bo[buffer].buflisted = true
  if vim.api.nvim_win_get_buf(window) ~= buffer then
    vim.api.nvim_win_set_buf(window, buffer)
  end
  local last = vim.api.nvim_buf_line_count(buffer)
  local shown_line = math.max(1, math.min(line or 1, last))
  vim.api.nvim_win_set_cursor(window, { shown_line, 0 })
  vim.api.nvim_win_call(window, function() vim.cmd("normal! zz") end)
  if walk.record_place and not own then
    walk.record_place(path, shown_line, shown_line)
  end
  return buffer, window
end

--- The buffer and window a side names; "file" opens path first.
local function target(walk, arguments)
  local side = arguments.side or "after"
  if side == "file" then
    return open_file(walk, full_path(walk, arguments.path), arguments.start_line)
  end
  local buffer, window = walk.buffers[side], walk.windows[side]
  if not buffer or not vim.api.nvim_buf_is_valid(buffer) then
    error("there is no " .. side .. " side here")
  end
  return buffer, window
end

--- Clears every highlight the helper drew, on every buffer.
function M.clear()
  for _, buffer in ipairs(vim.api.nvim_list_bufs()) do
    if vim.api.nvim_buf_is_valid(buffer) then
      vim.api.nvim_buf_clear_namespace(buffer, state.namespace, 0, -1)
    end
  end
end

local handlers = {}

--- Highlights lines first to last of buffer with an optional note, clearing earlier highlights,
--- and brings them into view in window when it shows buffer. Returns the lines used.
function M.highlight(buffer, window, first, last, note)
  local line_count = vim.api.nvim_buf_line_count(buffer)
  first = math.max(1, math.min(tonumber(first) or 1, line_count))
  local final = math.max(first, math.min(tonumber(last) or first, line_count))
  M.clear()
  for line = first, final do
    vim.api.nvim_buf_set_extmark(buffer, state.namespace, line - 1, 0, { line_hl_group = "TaskdeckWalkFocus", priority = 200 })
  end
  if note and note ~= "" then
    vim.api.nvim_buf_set_extmark(buffer, state.namespace, first - 1, 0, { virt_text = { { "  ← " .. note, "TaskdeckWalkNote" } },
      virt_text_pos = "eol" })
  end
  if window and vim.api.nvim_win_is_valid(window) and vim.api.nvim_win_get_buf(window) == buffer then
    vim.api.nvim_win_set_cursor(window, { first, 0 })
    vim.api.nvim_win_call(window, function() vim.cmd("normal! zz") end)
  end
  return first, final
end

function handlers.walk_show(walk, arguments)
  local buffer, window = target(walk, arguments)
  local first, final = M.highlight(buffer, window, arguments.start_line, arguments.end_line, arguments.note)
  if arguments.side == "file" and walk.record_place then
    walk.record_place(full_path(walk, arguments.path), first, final, arguments.note)
  end
  return string.format("Showing %s lines %d-%d.", arguments.side or "after", first, final)
end

function handlers.walk_goto(walk, arguments)
  local path = full_path(walk, arguments.path)
  open_file(walk, path, tonumber(arguments.line) or 1)
  return string.format("Opened %s at line %d. The person can press \\b to go back.", vim.fn.fnamemodify(path, ":~:."), tonumber(arguments.line) or 1)
end

function handlers.walk_read(walk, arguments)
  local lines
  if (arguments.side or "after") == "file" then
    local path = full_path(walk, arguments.path)
    local buffer = vim.fn.bufnr(path)
    lines = buffer > 0 and vim.api.nvim_buf_get_lines(buffer, 0, -1, false) or vim.fn.readfile(path)
  else
    local buffer = walk.buffers[arguments.side or "after"]
    if not buffer or not vim.api.nvim_buf_is_valid(buffer) then
      error("there is no " .. tostring(arguments.side) .. " side here")
    end
    lines = vim.api.nvim_buf_get_lines(buffer, 0, -1, false)
  end
  local first = math.max(1, tonumber(arguments.start_line) or 1)
  local final = math.min(#lines, tonumber(arguments.end_line) or (first + 199))
  local numbered = {}
  for line = first, final do
    table.insert(numbered, line .. ": " .. lines[line])
  end
  return table.concat(numbered, "\n")
end

--- Runs one tool call given as JSON ({tool, arguments}) and returns the answer as JSON.
function M.call(json_string)
  local decoded, request = pcall(vim.json.decode, json_string)
  if not decoded or type(request) ~= "table" then
    return answer("Could not read the request", true)
  end
  local walk = state.current
  if not walk then
    return answer("No walkthrough is open", true)
  end
  local answering_elsewhere = walk.running and walk.chat and walk.running.card ~= walk.chat.current
  if (request.tool == "walk_show" or request.tool == "walk_goto") and answering_elsewhere then
    return answer("The person has moved on, so this was not shown.", false)
  end
  local handler = handlers[request.tool]
  if not handler then
    return answer("No tool named " .. tostring(request.tool), true)
  end
  local worked, result = pcall(handler, walk, type(request.arguments) == "table" and request.arguments or {})
  if not worked then
    return answer(tostring(result):gsub("^.-:%d+: ", ""), true)
  end
  return answer(result, false)
end

vim.api.nvim_set_hl(0, "TaskdeckWalkFocus", { default = true, link = "Visual" })
vim.api.nvim_set_hl(0, "TaskdeckWalkNote", { default = true, link = "DiagnosticInfo" })

return M
