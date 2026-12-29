-- The walkthrough's chat panel: a conversation and an input, beside the code (never over it) or
-- floating at the right edge, or hidden; plus the clickable button bar and the keys footer.
local M = {}

M.keys_footer = "Keys: Tab next · Shift-Tab previous · \\l line by line · \\a ask · \\b back · \\m diff or normal · " ..
  "\\f float or side · \\h hide chat · \\q close"

--- The input's top line: what Enter and Esc do there.
M.input_hint = " ⏎ send · Esc back to the code"

--- Creates the chat's buffers for a walkthrough: the conversation (read-only) and a one-line input.
function M.create(walk)
  local conversation = vim.api.nvim_create_buf(false, true)
  local input = vim.api.nvim_create_buf(false, true)
  vim.bo[conversation].filetype = "taskdeck-walk-chat"
  vim.bo[conversation].modifiable = false
  pcall(vim.treesitter.start, conversation, "markdown")
  vim.bo[input].filetype = "taskdeck-walk-input"
  vim.b[input].completion = false
  walk.chat = { conversation = conversation, input = input, windows = {}, messages = { { who = "note", text = M.keys_footer } } }
end

--- The button bar shown at the top of the conversation; each button is clickable.
function M.button_bar(walk)
  local place = walk.layout == "float" and "⇄ Side" or "⇄ Float"
  local mode = walk.mode == "normal" and "Diff│[Normal]" or "[Diff]│Normal"
  local function button(number, label)
    return "%" .. number .. "@v:lua.taskdeck_walk_click@ " .. label .. " %X"
  end
  return button(1, "‹ Prev") .. button(2, "Next ›") .. button(3, place) .. button(4, mode) .. button(5, "Hide")
end

--- Sets the conversation and input windows' look.
local function dress(walk)
  local windows = walk.chat.windows
  local conversation = windows.conversation
  vim.wo[conversation].wrap = true
  vim.wo[conversation].linebreak = true
  vim.wo[conversation].number = false
  vim.wo[conversation].relativenumber = false
  vim.wo[conversation].signcolumn = "no"
  vim.wo[conversation].winbar = M.button_bar(walk)
  vim.wo[conversation].statusline = " Walk through"
  local input = windows.input
  vim.wo[input].number = false
  vim.wo[input].relativenumber = false
  vim.wo[input].signcolumn = "no"
  vim.wo[input].winbar = M.input_hint
  vim.wo[input].statusline = M.input_hint
end

--- How wide the panel is: 38% of the screen, at least 40 columns.
local function panel_width()
  return math.max(40, math.floor(vim.o.columns * 0.38))
end

--- Shows the chat as the walkthrough's layout says ("side" or "float"); does nothing while hidden.
--- The input is two lines tall in both: its hint bar and the line typed in.
function M.show(walk)
  M.close_windows(walk)
  if walk.hidden then
    return
  end
  local windows = walk.chat.windows
  local return_to = vim.api.nvim_get_current_win()
  if walk.layout == "float" then
    local width = panel_width()
    local height = math.max(8, math.floor((vim.o.lines - 2) * 0.7))
    windows.conversation = vim.api.nvim_open_win(walk.chat.conversation, false, { relative = "editor", anchor = "NE", row = 1,
      col = vim.o.columns, width = width, height = height - 3, border = "rounded", style = "minimal", zindex = 50 })
    windows.input = vim.api.nvim_open_win(walk.chat.input, false, { relative = "editor", anchor = "NE", row = height,
      col = vim.o.columns, width = width, height = 2, border = "rounded", style = "minimal", zindex = 50 })
  else
    vim.api.nvim_set_current_win(walk.windows.after)
    vim.cmd("botright vsplit")
    windows.conversation = vim.api.nvim_get_current_win()
    vim.api.nvim_win_set_buf(windows.conversation, walk.chat.conversation)
    vim.api.nvim_win_set_width(windows.conversation, panel_width())
    vim.cmd("belowright split")
    windows.input = vim.api.nvim_get_current_win()
    vim.api.nvim_win_set_buf(windows.input, walk.chat.input)
    vim.api.nvim_win_set_height(windows.input, 3)
    vim.wo[windows.conversation].winfixwidth = true
    vim.wo[windows.input].winfixheight = true
  end
  dress(walk)
  if vim.api.nvim_win_is_valid(return_to) then
    vim.api.nvim_set_current_win(return_to)
  end
  M.render(walk)
end

--- Closes the chat's windows; its buffers and conversation stay.
function M.close_windows(walk)
  for name, window in pairs(walk.chat.windows) do
    if window and vim.api.nvim_win_is_valid(window) then
      pcall(vim.api.nvim_win_close, window, true)
    end
    walk.chat.windows[name] = nil
  end
end

--- Redraws the conversation from its messages and keeps the newest line in view.
function M.render(walk)
  local lines = {}
  for _, message in ipairs(walk.chat.messages) do
    local label = message.who == "you" and "you: " or (message.who == "note" and "· " or "helper: ")
    local text_lines = vim.split(message.text, "\n", { plain = true })
    for index, line in ipairs(text_lines) do
      table.insert(lines, (index == 1 and label or "  ") .. line)
    end
    table.insert(lines, "")
  end
  if walk.chat.status then
    table.insert(lines, "· " .. walk.chat.status)
  end
  local buffer = walk.chat.conversation
  vim.bo[buffer].modifiable = true
  vim.api.nvim_buf_set_lines(buffer, 0, -1, false, lines)
  vim.bo[buffer].modifiable = false
  local window = walk.chat.windows.conversation
  if window and vim.api.nvim_win_is_valid(window) then
    vim.api.nvim_win_set_cursor(window, { math.max(1, #lines), 0 })
    vim.wo[window].winbar = M.button_bar(walk)
  end
end

--- Shows a status line under the conversation ("thinking…"), or none when text is nil.
function M.set_status(walk, text)
  walk.chat.status = text
  M.render(walk)
end

--- Adds a message: who is "you", "helper" or "note".
function M.add(walk, who, text)
  table.insert(walk.chat.messages, { who = who, text = text })
  M.render(walk)
end

--- Adds streamed text to the helper's newest message, starting one when needed.
function M.stream(walk, delta)
  local newest = walk.chat.messages[#walk.chat.messages]
  if not newest or newest.who ~= "helper" or newest.finished then
    table.insert(walk.chat.messages, { who = "helper", text = "" })
    newest = walk.chat.messages[#walk.chat.messages]
  end
  newest.text = newest.text .. delta
  M.render(walk)
end

--- Marks the helper's newest message finished, so the next answer starts a new one.
function M.finish(walk)
  local newest = walk.chat.messages[#walk.chat.messages]
  if newest and newest.who == "helper" then
    newest.finished = true
  end
end

return M
