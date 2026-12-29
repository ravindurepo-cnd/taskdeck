local walk = require("taskdeck-walk")
local state = require("taskdeck-walk.state")
local tools = require("taskdeck-walk.tools")

local function git(folder, ...)
  local result = vim.system({ "git", "-C", folder, ... }, { text = true }):wait()
  assert(result.code == 0, table.concat({ ... }, " ") .. ": " .. (result.stderr or ""))
  return vim.trim(result.stdout or "")
end

local function numbered(count, prefix)
  local lines = {}
  for line = 1, count do
    table.insert(lines, (prefix or "line ") .. line)
  end
  return lines
end

--- A repository with a.go (30 lines) and b.go committed, then a.go changed at lines 2-3 and 25 and
--- c.go added: three sections against HEAD.
local function repository(changed)
  local folder = vim.fn.tempname()
  vim.fn.mkdir(folder, "p")
  git(folder, "init", "-q", "-b", "main")
  git(folder, "config", "user.email", "t@example.com")
  git(folder, "config", "user.name", "t")
  vim.fn.writefile(numbered(30), folder .. "/a.go")
  vim.fn.writefile(numbered(5, "b "), folder .. "/b.go")
  git(folder, "add", "-A")
  git(folder, "commit", "-q", "-m", "first")
  if changed ~= false then
    local lines = numbered(30)
    lines[2], lines[3], lines[25] = "changed 2", "changed 3", "changed 25"
    vim.fn.writefile(lines, folder .. "/a.go")
    vim.fn.writefile({ "brand new" }, folder .. "/c.go")
  end
  return folder
end

local function sent_messages(log)
  local messages = {}
  for _, line in ipairs(vim.fn.filereadable(log) == 1 and vim.fn.readfile(log) or {}) do
    table.insert(messages, vim.json.decode(line).message.content)
  end
  return messages
end

--- Opens a walkthrough of a fresh repository with the stand-in helper; returns the folder and its message log.
local function open(mode, options)
  options = options or {}
  local folder = options.folder or repository(options.changed)
  local log = vim.fn.tempname()
  vim.env.FAKE_CLAUDE_LOG = log
  walk.settings_path = options.settings_path or vim.fn.tempname()
  walk.open(mode, {
    info = { taskId = "t1", chatId = "c1", title = "Track 860", folder = folder, head = git(folder, "rev-parse", "HEAD"),
      commitFrom = git(folder, "rev-parse", "HEAD"), ticketFrom = "", lastTurnFrom = "", turnSnapshots = 0 },
    helper = { claude = _G.test_folder .. "/fake-claude.sh", taskdeck = "taskdeck", work_folder = vim.fn.tempname() },
  })
  return folder, log
end

local function close_all()
  if state.current then
    walk.close()
  end
  vim.cmd("silent! tabonly!")
end

local function code_windows()
  local current = state.current
  return { current.windows.before, current.windows.after }
end

local function overlaps(first, second)
  local first_position, second_position = vim.api.nvim_win_get_position(first), vim.api.nvim_win_get_position(second)
  local first_right = first_position[2] + vim.api.nvim_win_get_width(first)
  local second_right = second_position[2] + vim.api.nvim_win_get_width(second)
  local first_bottom = first_position[1] + vim.api.nvim_win_get_height(first)
  local second_bottom = second_position[1] + vim.api.nvim_win_get_height(second)
  return first_position[2] < second_right and second_position[2] < first_right and first_position[1] < second_bottom and second_position[1] < first_bottom
end

return {
  ["opens the picker and a range"] = function()
    local offered
    local original = vim.ui.select
    vim.ui.select = function(items, _, on_choice)
      offered = items
      on_choice(items[3], 3)
    end
    open("")
    vim.ui.select = original
    assert(offered and #offered == 4, "no picker")
    local current = state.current
    assert(current and current.mode == "diff" and #current.sections == 3, vim.inspect(current and current.sections))
    for _, window in ipairs({ current.windows.before, current.windows.after, current.chat.windows.conversation, current.chat.windows.input }) do
      assert(window and vim.api.nvim_win_is_valid(window), "a window is missing")
    end
    local conversation_text = table.concat(vim.api.nvim_buf_get_lines(current.chat.conversation, 0, -1, false), "\n")
    assert(conversation_text:find("Tab next", 1, true) and conversation_text:find("\\q close", 1, true), conversation_text)
    assert(vim.b[current.chat.input].completion == false, "completion would take Enter in the chat input")
    close_all()
  end,
  ["next and previous move between sections and ask the helper"] = function()
    local _, log = open("commit")
    assert(state.current.index == 1)
    walk.next()
    assert(state.current.index == 2, tostring(state.current.index))
    walk.previous()
    assert(state.current.index == 1)
    assert(vim.fn.maparg("<Tab>", "n") ~= "", "Tab is not mapped in the walkthrough")
    assert(vim.wait(5000, function() return #sent_messages(log) >= 3 end), vim.inspect(sent_messages(log)))
    assert(sent_messages(log)[2]:find("Section 2 of 3", 1, true), sent_messages(log)[2])
    close_all()
  end,
  ["line by line moves one changed line"] = function()
    open("commit")
    walk.next()
    walk.next()
    walk.previous()
    walk.previous()
    walk.toggle_lines()
    local before = vim.api.nvim_win_get_cursor(state.current.windows.after)[1]
    assert(state.current.line_mode)
    walk.next()
    assert(state.current.index == 1, "left the section")
    local after = vim.api.nvim_win_get_cursor(state.current.windows.after)[1]
    assert(after == before + 1 or state.current.sections[1].new_count == 1, before .. " → " .. after)
    close_all()
  end,
  ["an empty range goes back to the picker"] = function()
    local offered = 0
    local original = vim.ui.select
    vim.ui.select = function() offered = offered + 1 end
    open("commit", { changed = false })
    vim.ui.select = original
    assert(offered == 1, "the picker did not come back")
    assert(state.current == nil or state.current.sections == nil or #state.current.sections == 0)
    close_all()
  end,
  ["the chat starts beside the code and never covers it"] = function()
    open("commit")
    local chat = state.current.chat.windows
    for _, chat_window in ipairs({ chat.conversation, chat.input }) do
      assert(vim.api.nvim_win_get_config(chat_window).relative == "", "the chat floats")
      for _, code_window in ipairs(code_windows()) do
        assert(not overlaps(chat_window, code_window), "the chat covers the code")
      end
    end
    close_all()
  end,
  ["float and side keep the conversation"] = function()
    open("commit")
    assert(vim.wait(5000, function() return table.concat(vim.api.nvim_buf_get_lines(state.current.chat.conversation, 0, -1, false)):find("checks the chat", 1, true) end))
    local before = vim.api.nvim_buf_get_lines(state.current.chat.conversation, 0, -1, false)
    walk.toggle_float()
    assert(vim.api.nvim_win_get_config(state.current.chat.windows.conversation).relative ~= "", "not floating")
    assert(vim.deep_equal(vim.api.nvim_buf_get_lines(state.current.chat.conversation, 0, -1, false), before))
    walk.toggle_float()
    assert(vim.api.nvim_win_get_config(state.current.chat.windows.conversation).relative == "", "not back beside the code")
    close_all()
  end,
  ["hide and show keep the conversation"] = function()
    open("commit")
    walk.toggle_hidden()
    assert(state.current.chat.windows.conversation == nil, "still shown")
    walk.toggle_hidden()
    assert(vim.api.nvim_win_is_valid(state.current.chat.windows.conversation), "not shown again")
    close_all()
  end,
  ["diff or normal keeps the place"] = function()
    open("commit")
    walk.next()
    local path = state.current.sections[2].path
    walk.toggle_mode()
    assert(vim.wait(5000, function() return state.current.mode == "normal" end), "not in normal mode")
    local shown = vim.api.nvim_buf_get_name(vim.api.nvim_win_get_buf(state.current.windows.after))
    assert(vim.fn.resolve(shown) == vim.fn.resolve(state.current.folder .. "/" .. path), shown)
    walk.toggle_mode()
    assert(state.current.mode == "diff" and state.current.index == 2, state.current.mode .. " " .. state.current.index)
    close_all()
  end,
  ["back returns after a jump"] = function()
    local folder = open("commit")
    tools.call(vim.json.encode({ tool = "walk_goto", arguments = { path = folder .. "/b.go", line = 3 } }))
    assert(vim.api.nvim_buf_get_name(vim.api.nvim_win_get_buf(state.current.windows.after)):find("b.go", 1, true))
    walk.back()
    local shown = vim.api.nvim_buf_get_name(vim.api.nvim_win_get_buf(state.current.windows.after))
    assert(shown:find("a.go", 1, true), shown)
    close_all()
  end,
  ["editing the after file keeps the sections usable"] = function()
    open("commit")
    vim.api.nvim_buf_set_lines(state.current.buffers.after, 0, 0, false, { "x", "y", "z" })
    walk.next()
    walk.next()
    walk.previous()
    walk.previous()
    assert(state.current.index == 1)
    vim.cmd("silent! bufdo! edit!")
    close_all()
  end,
  ["the last layout is remembered"] = function()
    local settings = vim.fn.tempname()
    open("commit", { settings_path = settings })
    walk.toggle_float()
    close_all()
    open("commit", { settings_path = settings })
    assert(state.current.layout == "float", state.current.layout)
    close_all()
  end,
  ["a walkthrough taskdeck opened quits Neovim when it closes"] = function()
    local quits = 0
    local original = walk.quit_neovim
    walk.quit_neovim = function() quits = quits + 1 end
    vim.env.TASKDECK_WALK_LAUNCHED = "1"
    open("commit")
    walk.close()
    vim.env.TASKDECK_WALK_LAUNCHED = nil
    open("commit")
    walk.close()
    walk.quit_neovim = original
    vim.cmd("silent! tabonly!")
    assert(quits == 1, "quit " .. quits .. " times")
  end,
  ["closing stops the helper and leaves the files alone"] = function()
    local folder = open("commit")
    local status = git(folder, "status", "--porcelain")
    local helper = state.current.helper
    walk.close()
    assert(state.current == nil, "still open")
    assert(not helper.alive(), "the helper still runs")
    assert(git(folder, "status", "--porcelain") == status, "the files changed")
    vim.cmd("silent! tabonly!")
  end,
}
