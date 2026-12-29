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
  walk.chat = { conversation = conversation, input = input, windows = {}, cards = {}, current = nil, keys_shown = false }
end

--- The card for key (made when new, titled title when given): one part of the code's
--- explanation and the questions asked there. asked holds the explanations already asked for.
function M.card(walk, key, title)
  local card = walk.chat.cards[key]
  if not card then
    card = { title = "", messages = {}, asked = {} }
    walk.chat.cards[key] = card
  end
  if title then
    card.title = title
  end
  return card
end

--- Shows key's card in the chat, and only it. The first card shown also lists the keys.
function M.show_card(walk, key, title)
  local card = M.card(walk, key, title)
  if not walk.chat.keys_shown then
    walk.chat.keys_shown = true
    table.insert(card.messages, 1, { who = "note", text = M.keys_footer })
  end
  walk.chat.current = key
  M.render(walk)
  return card
end

--- The card key names, or the shown card when key is nil.
local function card_for(walk, key)
  return M.card(walk, key or walk.chat.current or "start")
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

--- Redraws the conversation from the shown card's title, messages and status, keeping the newest
--- line in view.
function M.render(walk)
  local card = walk.chat.cards[walk.chat.current]
  local lines = {}
  if card and card.title ~= "" then
    vim.list_extend(lines, { "── " .. card.title, "" })
  end
  for _, message in ipairs(card and card.messages or {}) do
    local label = message.who == "you" and "you: " or (message.who == "note" and "· " or "helper: ")
    local text_lines = vim.split(message.text, "\n", { plain = true })
    for index, line in ipairs(text_lines) do
      table.insert(lines, (index == 1 and label or "  ") .. line)
    end
    table.insert(lines, "")
  end
  if card and card.status then
    table.insert(lines, "· " .. card.status)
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

--- Shows a status line ("thinking…") at the end of key's card (the shown card when nil), or
--- none when text is nil.
function M.set_status(walk, text, key)
  card_for(walk, key).status = text
  M.render(walk)
end

--- Adds a message to key's card (the shown card when nil): who is "you", "helper" or "note".
function M.add(walk, who, text, key)
  table.insert(card_for(walk, key).messages, { who = who, text = text })
  M.render(walk)
end

--- Adds streamed text to the helper's newest message in key's card, starting one when needed.
function M.stream(walk, delta, key)
  local messages = card_for(walk, key).messages
  local newest = messages[#messages]
  if not newest or newest.who ~= "helper" or newest.finished then
    table.insert(messages, { who = "helper", text = "" })
    newest = messages[#messages]
  end
  newest.text = newest.text .. delta
  M.render(walk)
end

--- Marks the helper's newest message in key's card finished, so the next answer starts a new one.
function M.finish(walk, key)
  local messages = card_for(walk, key).messages
  local newest = messages[#messages]
  if newest and newest.who == "helper" then
    newest.finished = true
  end
end

return M
