local tools = require("taskdeck-walk.tools")
local state = require("taskdeck-walk.state")

--- A walkthrough tab with a scratch "before" buffer and a real "after" file, in a fresh folder.
local function fake_walkthrough()
  vim.cmd("tabnew")
  local folder = vim.fn.tempname()
  vim.fn.mkdir(folder, "p")
  local after_path = folder .. "/a.txt"
  vim.fn.writefile({ "alpha", "beta", "gamma" }, after_path)
  vim.cmd("edit " .. vim.fn.fnameescape(after_path))
  local after_window, after_buffer = vim.api.nvim_get_current_win(), vim.api.nvim_get_current_buf()
  vim.cmd("leftabove vnew")
  local before_window, before_buffer = vim.api.nvim_get_current_win(), vim.api.nvim_get_current_buf()
  vim.api.nvim_buf_set_lines(before_buffer, 0, -1, false, { "old alpha", "old beta" })
  state.current = { folder = folder, buffers = { before = before_buffer, after = after_buffer },
    windows = { before = before_window, after = after_window }, back_stack = {} }
  return state.current
end

local function call(tool, arguments)
  return vim.json.decode(tools.call(vim.json.encode({ tool = tool, arguments = arguments })))
end

local function marked_lines(buffer)
  local lines = {}
  for _, mark in ipairs(vim.api.nvim_buf_get_extmarks(buffer, state.namespace, 0, -1, { details = true })) do
    if mark[4].line_hl_group then
      table.insert(lines, mark[2] + 1)
    end
  end
  return lines
end

return {
  ["tools highlight the after side"] = function()
    local walk = fake_walkthrough()
    local answer = call("walk_show", { side = "after", start_line = 2, end_line = 3, note = "here" })
    assert(not answer.isError, answer.text)
    assert(vim.deep_equal(marked_lines(walk.buffers.after), { 2, 3 }), vim.inspect(marked_lines(walk.buffers.after)))
  end,
  ["tools highlight the before side"] = function()
    local walk = fake_walkthrough()
    call("walk_show", { side = "after", start_line = 1 })
    local answer = call("walk_show", { side = "before", start_line = 1, end_line = 2 })
    assert(not answer.isError, answer.text)
    assert(vim.deep_equal(marked_lines(walk.buffers.before), { 1, 2 }))
    assert(#marked_lines(walk.buffers.after) == 0, "the old highlight stayed")
  end,
  ["tools take paths with spaces and quotes"] = function()
    local walk = fake_walkthrough()
    local odd_path = walk.folder .. "/it's a \"file\".txt"
    vim.fn.writefile({ "one", "two" }, odd_path)
    local answer = call("walk_show", { side = "file", path = odd_path, start_line = 2, note = "don't \\ panic" })
    assert(not answer.isError, answer.text)
    local shown = vim.api.nvim_win_get_buf(walk.windows.after)
    assert(vim.fn.resolve(vim.api.nvim_buf_get_name(shown)) == vim.fn.resolve(odd_path), vim.api.nvim_buf_get_name(shown))
    assert(vim.deep_equal(marked_lines(shown), { 2 }))
    assert(#walk.back_stack == 1, "no way back")
  end,
  ["walk_read returns numbered lines"] = function()
    fake_walkthrough()
    local answer = call("walk_read", { side = "after", start_line = 1, end_line = 2 })
    assert(answer.text == "1: alpha\n2: beta", answer.text)
  end,
  ["tools say when no walkthrough is open"] = function()
    state.current = nil
    local answer = call("walk_goto", { path = "/x", line = 1 })
    assert(answer.isError and answer.text == "No walkthrough is open", vim.inspect(answer))
  end,
}
