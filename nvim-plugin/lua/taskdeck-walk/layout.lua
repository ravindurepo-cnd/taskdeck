-- The walkthrough's chat panel, beside the code (never over it), floating at the right edge, or
-- hidden. From the top: a button bar and the steps (a dot per step, branch rows for places the
-- helper jumped to), the conversation for the shown part of the code, and an input.
local navigator = require("taskdeck-walk.navigator")

local M = {}

M.keys_footer = "Keys: Tab next · Shift-Tab previous · \\l line by line · \\a ask · \\s stop · \\r redo · " ..
  "\\b back · \\m diff or normal · \\t new tour · \\f float or side · \\h hide chat · \\q close"

--- The input's top line: what Enter and Esc do there.
M.input_hint = " ⏎ send · Esc back to the code"

--- Most branch rows shown under the steps; older ones scroll away.
M.most_branch_rows = 6

local chat_namespace = vim.api.nvim_create_namespace("taskdeck_walk_chat")
local steps_namespace = vim.api.nvim_create_namespace("taskdeck_walk_steps")

--- The foreground colour of a highlight group, following links.
local function foreground(group)
  return vim.api.nvim_get_hl(0, { name = group, link = false }).fg
end

--- The walkthrough's colours, taken from the colour scheme's diagnostics so they fit any theme.
local function define_highlights()
  local blue, green, yellow, cyan = foreground("DiagnosticInfo"), foreground("DiagnosticOk"), foreground("DiagnosticWarn"),
    foreground("DiagnosticHint")
  vim.api.nvim_set_hl(0, "TaskdeckWalkYou", { fg = blue })
  vim.api.nvim_set_hl(0, "TaskdeckWalkYouLabel", { fg = blue, bold = true })
  vim.api.nvim_set_hl(0, "TaskdeckWalkYouText", { fg = blue })
  vim.api.nvim_set_hl(0, "TaskdeckWalkHelper", { fg = green })
  vim.api.nvim_set_hl(0, "TaskdeckWalkHelperLabel", { fg = green, bold = true })
  vim.api.nvim_set_hl(0, "TaskdeckWalkCurrent", { fg = yellow, bold = true })
  vim.api.nvim_set_hl(0, "TaskdeckWalkDone", { fg = green })
  vim.api.nvim_set_hl(0, "TaskdeckWalkBranch", { fg = cyan })
  vim.api.nvim_set_hl(0, "TaskdeckWalkNote", { default = true, link = "Comment" })
  vim.api.nvim_set_hl(0, "TaskdeckWalkTodo", { default = true, link = "Comment" })
  vim.api.nvim_set_hl(0, "TaskdeckWalkLine", { default = true, link = "Comment" })
  vim.api.nvim_set_hl(0, "TaskdeckWalkCount", { default = true, link = "Comment" })
  vim.api.nvim_set_hl(0, "TaskdeckWalkTitle", { default = true, link = "Title" })
  vim.api.nvim_set_hl(0, "TaskdeckWalkButton", { default = true, link = "TabLine" })
  vim.api.nvim_set_hl(0, "TaskdeckWalkButtonOn", { default = true, link = "TabLineSel" })
end

--- Creates the chat's buffers for a walkthrough: the steps, the conversation (both read-only) and
--- the input. A click or Enter on a dot in the steps calls walk.navigate_at(line, byte).
function M.create(walk)
  define_highlights()
  local steps = vim.api.nvim_create_buf(false, true)
  local conversation = vim.api.nvim_create_buf(false, true)
  local input = vim.api.nvim_create_buf(false, true)
  vim.bo[steps].filetype = "taskdeck-walk-steps"
  vim.bo[steps].modifiable = false
  vim.bo[conversation].filetype = "taskdeck-walk-chat"
  vim.bo[conversation].modifiable = false
  pcall(vim.treesitter.start, conversation, "markdown")
  vim.bo[input].filetype = "taskdeck-walk-input"
  vim.b[input].completion = false
  local function choose_dot()
    local cursor = vim.api.nvim_win_get_cursor(0)
    if walk.navigate_at then
      walk.navigate_at(cursor[1], cursor[2] + 1)
    end
  end
  vim.keymap.set("n", "<LeftRelease>", choose_dot, { buffer = steps })
  vim.keymap.set("n", "<CR>", choose_dot, { buffer = steps })
  walk.chat = { navigator = steps, conversation = conversation, input = input, windows = {}, cards = {}, current = nil,
    keys_card = nil, navigator_targets = {} }
end

--- Puts saved cards back: their messages, and the explanations already given (done), so those
--- are not asked for again.
function M.restore_cards(walk, saved_cards)
  for key, saved in pairs(saved_cards or {}) do
    local done = type(saved.done) == "table" and saved.done or {}
    walk.chat.cards[key] = { title = saved.title or "", messages = saved.messages or {}, asked = vim.deepcopy(done), done = done }
  end
end

--- The card for key (made when new, titled title when given): one part of the code's
--- explanation and the questions asked there. asked holds the explanations already asked for.
function M.card(walk, key, title)
  local card = walk.chat.cards[key]
  if not card then
    card = { title = "", messages = {}, asked = {}, done = {} }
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
  walk.chat.keys_card = walk.chat.keys_card or key
  walk.chat.current = key
  M.render(walk)
  return card
end

--- The card key names, or the shown card when key is nil.
local function card_for(walk, key)
  return M.card(walk, key or walk.chat.current or "start")
end

--- Text safe inside a statusline or winbar, where % starts an item.
function M.escape_bar(text)
  return (text:gsub("%%", "%%%%"))
end

--- A clickable winbar button; number is what _G.taskdeck_walk_click receives.
function M.button(number, label, on)
  return "%" .. number .. "@v:lua.taskdeck_walk_click@%#" .. (on and "TaskdeckWalkButtonOn" or "TaskdeckWalkButton") .. "# " ..
    label .. " %*%X"
end

--- The button bar at the top of the chat. When the panel is too narrow, the buttons on the right
--- are cut first (%<), so Prev and Next always show.
function M.button_bar(walk)
  local mode = walk.mode == "normal" and "Diff·[Normal]" or "[Diff]·Normal"
  local place = walk.layout == "float" and "Side" or "Float"
  return table.concat({ M.button(1, "‹ Prev"), M.button(2, "Next ›"), "%<" .. M.button(4, mode), M.button(6, "Lines", walk.line_mode),
    M.button(8, "■ Stop"), M.button(10, "↻ Redo"), M.button(3, place), M.button(5, "Hide") }, " ")
end

--- Sets the chat windows' look.
local function dress(walk)
  local windows = walk.chat.windows
  for _, window in pairs(windows) do
    vim.wo[window].number = false
    vim.wo[window].relativenumber = false
    vim.wo[window].signcolumn = "no"
    vim.wo[window].foldcolumn = "0"
    vim.wo[window].cursorline = false
  end
  vim.wo[windows.navigator].wrap = false
  vim.wo[windows.navigator].winbar = M.button_bar(walk)
  vim.wo[windows.navigator].statusline = " Walk through"
  local conversation = windows.conversation
  vim.wo[conversation].wrap = true
  vim.wo[conversation].linebreak = true
  vim.wo[conversation].breakindent = true
  vim.wo[conversation].winbar = ""
  vim.wo[conversation].statusline = " Walk through"
  vim.wo[windows.input].winbar = M.input_hint
  vim.wo[windows.input].statusline = M.input_hint
end

--- How wide the panel is: 38% of the screen, at least 40 columns.
local function panel_width()
  return math.max(40, math.floor(vim.o.columns * 0.38))
end

--- The steps window's height: its rows plus the button bar.
local function navigator_height(walk)
  return vim.api.nvim_buf_line_count(walk.chat.navigator) + 1
end

--- Places the floating chat at the right edge: steps on top, then the conversation, then the
--- input (two lines: its hint bar and the line typed in). Opens the windows when create is set.
local function place_floats(walk, create)
  local windows, width = walk.chat.windows, panel_width()
  local total = math.max(16, math.floor((vim.o.lines - 2) * 0.75))
  local steps_height = navigator_height(walk)
  local conversation_row = 1 + steps_height + 2
  local conversation_height = math.max(3, total - steps_height - 8)
  local function config(row, height)
    return { relative = "editor", anchor = "NE", row = row, col = vim.o.columns, width = width, height = height,
      border = "rounded", style = "minimal", zindex = 50 }
  end
  local configs = {
    navigator = config(1, steps_height),
    conversation = config(conversation_row, conversation_height),
    input = config(conversation_row + conversation_height + 2, 2),
  }
  local buffers = { navigator = walk.chat.navigator, conversation = walk.chat.conversation, input = walk.chat.input }
  for _, name in ipairs({ "navigator", "conversation", "input" }) do
    if create then
      windows[name] = vim.api.nvim_open_win(buffers[name], false, configs[name])
    elseif windows[name] and vim.api.nvim_win_is_valid(windows[name]) then
      vim.api.nvim_win_set_config(windows[name], configs[name])
    end
  end
end

--- Shows the chat as the walkthrough's layout says ("side" or "float"); does nothing while hidden.
function M.show(walk)
  M.close_windows(walk)
  if walk.hidden then
    return
  end
  local windows = walk.chat.windows
  local return_to = vim.api.nvim_get_current_win()
  M.render_navigator(walk)
  if walk.layout == "float" then
    place_floats(walk, true)
  else
    vim.api.nvim_set_current_win(walk.windows.after)
    vim.cmd("botright vsplit")
    windows.navigator = vim.api.nvim_get_current_win()
    vim.api.nvim_win_set_buf(windows.navigator, walk.chat.navigator)
    vim.api.nvim_win_set_width(windows.navigator, panel_width())
    vim.cmd("belowright split")
    windows.conversation = vim.api.nvim_get_current_win()
    vim.api.nvim_win_set_buf(windows.conversation, walk.chat.conversation)
    vim.cmd("belowright split")
    windows.input = vim.api.nvim_get_current_win()
    vim.api.nvim_win_set_buf(windows.input, walk.chat.input)
    vim.api.nvim_win_set_height(windows.input, 3)
    vim.api.nvim_win_set_height(windows.navigator, navigator_height(walk))
    for _, window in pairs(windows) do
      vim.wo[window].winfixwidth = true
    end
    vim.wo[windows.navigator].winfixheight = true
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

--- Redraws the steps from walk.navigator_options(), keeping the clickable dots in
--- walk.chat.navigator_targets and the window as tall as its rows.
function M.render_navigator(walk)
  local options = walk.navigator_options and walk.navigator_options() or { steps = 0, branches = {} }
  local window = walk.chat.windows.navigator
  local shown = window and vim.api.nvim_win_is_valid(window)
  options.width = shown and vim.api.nvim_win_get_width(window) or panel_width()
  local built = navigator.build(options)
  local buffer = walk.chat.navigator
  local old_count = vim.api.nvim_buf_line_count(buffer)
  vim.bo[buffer].modifiable = true
  vim.api.nvim_buf_set_lines(buffer, 0, -1, false, built.lines)
  vim.bo[buffer].modifiable = false
  vim.api.nvim_buf_clear_namespace(buffer, steps_namespace, 0, -1)
  for _, highlight in ipairs(built.highlights) do
    vim.api.nvim_buf_set_extmark(buffer, steps_namespace, highlight[1], highlight[2], { end_col = highlight[3], hl_group = highlight[4] })
  end
  walk.chat.navigator_targets = built.targets
  if not shown then
    return
  end
  vim.wo[window].winbar = M.button_bar(walk)
  if #built.lines ~= old_count then
    if walk.layout == "float" then
      place_floats(walk, false)
    else
      vim.api.nvim_win_set_height(window, navigator_height(walk))
    end
  end
end

--- Redraws the conversation from the shown card: its title, each message under a coloured "You"
--- or "Helper" label with a bar down its side, notes dimmed, and the status at the end; then the
--- steps. Keeps the newest line in view.
function M.render(walk)
  local card = walk.chat.cards[walk.chat.current]
  local lines, marks = {}, {}
  local function push(text, group, bar)
    table.insert(lines, text)
    table.insert(marks, { #lines - 1, group, bar })
  end
  if card and card.title ~= "" then
    push("── " .. card.title, "TaskdeckWalkTitle")
    push("")
  end
  if card and walk.chat.current == walk.chat.keys_card then
    push("· " .. M.keys_footer, "TaskdeckWalkNote")
    push("")
  end
  for _, message in ipairs(card and card.messages or {}) do
    local text_lines = vim.split(message.text, "\n", { plain = true })
    if message.who == "note" then
      for _, line in ipairs(text_lines) do
        push("· " .. line, "TaskdeckWalkNote")
      end
    else
      local from_you = message.who == "you"
      local bar = from_you and "TaskdeckWalkYou" or "TaskdeckWalkHelper"
      push(from_you and "  You" or "  Helper", from_you and "TaskdeckWalkYouLabel" or "TaskdeckWalkHelperLabel", bar)
      for _, line in ipairs(text_lines) do
        push("  " .. line, from_you and "TaskdeckWalkYouText" or nil, bar)
      end
    end
    push("")
  end
  if card and card.status then
    push("· " .. card.status, "TaskdeckWalkNote")
  end
  local buffer = walk.chat.conversation
  vim.bo[buffer].modifiable = true
  vim.api.nvim_buf_set_lines(buffer, 0, -1, false, lines)
  vim.bo[buffer].modifiable = false
  vim.api.nvim_buf_clear_namespace(buffer, chat_namespace, 0, -1)
  for _, mark in ipairs(marks) do
    local row, group, bar = mark[1], mark[2], mark[3]
    if group and #lines[row + 1] > 0 then
      vim.api.nvim_buf_set_extmark(buffer, chat_namespace, row, 0, { end_col = #lines[row + 1], hl_group = group })
    end
    if bar then
      vim.api.nvim_buf_set_extmark(buffer, chat_namespace, row, 0, { virt_text = { { "▎", bar } }, virt_text_win_col = 0,
        virt_text_repeat_linebreak = true })
    end
  end
  local window = walk.chat.windows.conversation
  if window and vim.api.nvim_win_is_valid(window) then
    vim.api.nvim_win_set_cursor(window, { math.max(1, #lines), 0 })
  end
  M.render_navigator(walk)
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
