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
    local decoded = vim.json.decode(line)
    if decoded.type == "user" then
      table.insert(messages, decoded.message.content)
    end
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
      commitFrom = git(folder, "rev-parse", "HEAD"), ticketFrom = options.ticket_from or "", lastTurnFrom = options.last_turn_from or "", turnSnapshots = 0,
      saveFile = options.save_file or vim.fn.tempname() },
    helper = { claude = _G.test_folder .. "/fake-claude.sh", taskdeck = "taskdeck", work_folder = vim.fn.tempname() },
  })
  return folder, log
end

--- Runs git with its own index file, as taskdeck's snapshots do.
local function git_with_index(folder, index, ...)
  local result = vim.system({ "git", "-C", folder, ... }, { text = true, env = { GIT_INDEX_FILE = index } }):wait()
  assert(result.code == 0, table.concat({ ... }, " ") .. ": " .. (result.stderr or ""))
  return vim.trim(result.stdout or "")
end

local function conversation_text()
  return table.concat(vim.api.nvim_buf_get_lines(state.current.chat.conversation, 0, -1, false), "\n")
end

--- The lines in the stand-in Claude's argument log that begin a start.
local function helper_starts(log)
  return vim.tbl_filter(function(line) return line:find("^START") ~= nil end,
    vim.fn.filereadable(log) == 1 and vim.fn.readfile(log) or {})
end

local function count_answers(text)
  local _, answers = ("\n" .. text .. "\n"):gsub("\n  Helper\n", "")
  return answers
end

--- The navigator's target entry for wanted ({step = n} or {branch = n, place = n}).
local function navigator_entry(wanted)
  for _, entry in ipairs(state.current.chat.navigator_targets or {}) do
    if vim.deep_equal(entry.target, wanted) then
      return entry
    end
  end
end

local function shown_file()
  return vim.fn.fnamemodify(vim.api.nvim_buf_get_name(vim.api.nvim_win_get_buf(state.current.windows.after)), ":t")
end

--- Waits until the helper has been sent count messages and has answered them all.
local function wait_for_answers(log, count)
  return vim.wait(6000, function() return #sent_messages(log) >= count and state.current.running == nil end)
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

--- The lines of the steps at the top of the chat.
local function navigator_lines()
  return vim.api.nvim_buf_get_lines(state.current.chat.navigator, 0, -1, false)
end

local function count_text(text, wanted)
  local _, found = text:gsub(vim.pesc(wanted), "")
  return found
end

return {
  ["pointing at the step's own lines makes no new row"] = function()
    vim.env.FAKE_CLAUDE_DELAY = "2"
    local folder = open("commit")
    vim.env.FAKE_CLAUDE_DELAY = nil
    tools.call(vim.json.encode({ tool = "walk_show", arguments = { side = "file", path = folder .. "/a.go", start_line = 2, end_line = 3 } }))
    local lines, before = navigator_lines(), state.current.windows.before
    local before_shown = before ~= nil and vim.api.nvim_win_is_valid(before)
    close_all()
    assert(#lines == 1, vim.inspect(lines))
    assert(before_shown, "the diff was left for the step's own lines")
  end,
  ["a second jump from a step goes one row further down"] = function()
    vim.env.FAKE_CLAUDE_DELAY = "2"
    local folder = open("commit")
    vim.env.FAKE_CLAUDE_DELAY = nil
    tools.call(vim.json.encode({ tool = "walk_goto", arguments = { path = folder .. "/b.go", line = 3 } }))
    tools.call(vim.json.encode({ tool = "walk_goto", arguments = { path = folder .. "/c.go", line = 1 } }))
    local lines = navigator_lines()
    close_all()
    assert(#lines == 3 and lines[2] == " ●  b.go:3" and lines[3] == " ◉  c.go:1", vim.inspect(lines))
  end,
  ["reopening shows the saved explanations without asking again"] = function()
    local save_file = vim.fn.tempname()
    local folder, first_log = open("commit", { save_file = save_file })
    wait_for_answers(first_log, 1)
    close_all()
    local _, second_log = open("commit", { folder = folder, save_file = save_file })
    vim.wait(700)
    local messages, text = sent_messages(second_log), conversation_text()
    close_all()
    assert(#messages == 0, vim.inspect(messages))
    assert(count_answers(text) == 1 and count_text(text, "Keys:") == 1, text)
  end,
  ["a part whose code changed is explained again"] = function()
    local save_file = vim.fn.tempname()
    local folder, first_log = open("commit", { save_file = save_file })
    wait_for_answers(first_log, 1)
    close_all()
    local lines = vim.fn.readfile(folder .. "/a.go")
    lines[2] = "changed again 2"
    vim.fn.writefile(lines, folder .. "/a.go")
    local _, second_log = open("commit", { folder = folder, save_file = save_file })
    local asked = wait_for_answers(second_log, 1)
    local messages = sent_messages(second_log)
    close_all()
    assert(asked and messages[1]:find("Section 1 of 3", 1, true), vim.inspect(messages))
  end,
  ["the helper continues its conversation when reopened"] = function()
    local save_file, arguments_log = vim.fn.tempname(), vim.fn.tempname()
    vim.env.FAKE_CLAUDE_ARGS_LOG = arguments_log
    local folder, first_log = open("commit", { save_file = save_file })
    wait_for_answers(first_log, 1)
    close_all()
    open("commit", { folder = folder, save_file = save_file })
    vim.wait(3000, function() return #helper_starts(arguments_log) == 2 end)
    local starts = helper_starts(arguments_log)
    vim.env.FAKE_CLAUDE_ARGS_LOG = nil
    close_all()
    assert(#starts == 2 and starts[2]:find("--resume", 1, true), vim.inspect(starts))
  end,
  ["reopening a code tour shows its stops and explanations"] = function()
    local save_file = vim.fn.tempname()
    vim.env.FAKE_CLAUDE_TOUR = "1"
    local folder, first_log = open("flow", { save_file = save_file })
    walk.ask_question("how does it work?")
    wait_for_answers(first_log, 2)
    vim.env.FAKE_CLAUDE_TOUR = nil
    local toured = state.current.stops and state.current.stops[1] and state.current.stops[1].title
    close_all()
    local _, second_log = open("flow", { folder = folder, save_file = save_file })
    vim.wait(700)
    local stops, messages, text = state.current.stops, sent_messages(second_log), conversation_text()
    close_all()
    assert(toured == "start", tostring(toured))
    assert(stops and stops[1] and stops[1].title == "start", vim.inspect(stops))
    assert(#messages == 0 and count_answers(text) == 1, vim.inspect(messages) .. "\n" .. text)
  end,
  ["switching back to normal shows the same tour at once"] = function()
    vim.env.FAKE_CLAUDE_TOUR = "1"
    local _, log = open("commit")
    wait_for_answers(log, 1)
    walk.toggle_mode()
    local toured = vim.wait(5000, function() return state.current.mode == "normal" end)
    wait_for_answers(log, 3)
    walk.toggle_mode()
    local back_in_diff = state.current.mode == "diff"
    walk.toggle_mode()
    local instantly = state.current.mode == "normal"
    vim.wait(700)
    vim.env.FAKE_CLAUDE_TOUR = nil
    local tours = vim.tbl_filter(function(message) return message:find("Plan a tour", 1, true) ~= nil end, sent_messages(log))
    close_all()
    assert(toured and back_in_diff and instantly, tostring(toured) .. " " .. tostring(back_in_diff) .. " " .. tostring(instantly))
    assert(#tours == 1, vim.inspect(tours))
  end,
  ["a saved tour is ready when the changes are opened again"] = function()
    local save_file = vim.fn.tempname()
    vim.env.FAKE_CLAUDE_TOUR = "1"
    local folder, first_log = open("commit", { save_file = save_file })
    wait_for_answers(first_log, 1)
    walk.toggle_mode()
    vim.wait(5000, function() return state.current.mode == "normal" end)
    wait_for_answers(first_log, 3)
    close_all()
    local _, second_log = open("commit", { folder = folder, save_file = save_file })
    walk.toggle_mode()
    local instantly = state.current.mode == "normal" and state.current.stops[1].title == "start"
    vim.wait(700)
    vim.env.FAKE_CLAUDE_TOUR = nil
    local tours = vim.tbl_filter(function(message) return message:find("Plan a tour", 1, true) ~= nil end, sent_messages(second_log))
    close_all()
    assert(instantly and #tours == 0, tostring(instantly) .. " " .. vim.inspect(tours))
  end,
  ["a new tour can be asked for"] = function()
    vim.env.FAKE_CLAUDE_TOUR = "1"
    local _, log = open("commit")
    wait_for_answers(log, 1)
    walk.toggle_mode()
    vim.wait(5000, function() return state.current.mode == "normal" end)
    wait_for_answers(log, 3)
    walk.new_tour()
    vim.wait(3000, function()
      return #vim.tbl_filter(function(message) return message:find("Plan a tour", 1, true) ~= nil end, sent_messages(log)) == 2
    end)
    vim.env.FAKE_CLAUDE_TOUR = nil
    local tours = vim.tbl_filter(function(message) return message:find("Plan a tour", 1, true) ~= nil end, sent_messages(log))
    close_all()
    assert(#tours == 2, vim.inspect(tours))
  end,
  ["redo explains the part again"] = function()
    local _, log = open("commit")
    wait_for_answers(log, 1)
    walk.redo()
    local asked = wait_for_answers(log, 2)
    local messages, text = sent_messages(log), conversation_text()
    close_all()
    assert(asked and messages[2]:find("Section 1 of 3", 1, true), vim.inspect(messages))
    assert(count_answers(text) == 1, text)
  end,
  ["the button bar has redo"] = function()
    open("commit")
    local bar = vim.wo[state.current.chat.windows.navigator].winbar
    close_all()
    assert(bar:find("Redo", 1, true), bar)
  end,
  ["a place the helper jumps to becomes a dot you can go back to"] = function()
    vim.env.FAKE_CLAUDE_DELAY = "2"
    local folder = open("commit")
    vim.env.FAKE_CLAUDE_DELAY = nil
    tools.call(vim.json.encode({ tool = "walk_goto", arguments = { path = folder .. "/b.go", line = 3 } }))
    local navigator_text = table.concat(vim.api.nvim_buf_get_lines(state.current.chat.navigator, 0, -1, false), "\n")
    walk.next()
    local place = navigator_entry({ column = 1, place = 1 })
    walk.navigator_click(place.line, place.first)
    local file, line = shown_file(), vim.api.nvim_win_get_cursor(state.current.windows.after)[1]
    local step = navigator_entry({ step = 1 })
    walk.navigator_click(step.line, step.first)
    local back_file, index = shown_file(), state.current.index
    local before_shown = state.current.windows.before and vim.api.nvim_win_is_valid(state.current.windows.before)
    close_all()
    assert(navigator_text:find("\n ◉  b.go:3", 1, true), navigator_text)
    assert(file == "b.go" and line == 3, file .. ":" .. line)
    assert(back_file == "a.go" and index == 1 and before_shown, back_file .. " " .. index)
  end,
  ["clicking a step dot goes to that step"] = function()
    open("commit")
    local second = navigator_entry({ step = 2 })
    vim.api.nvim_set_current_win(state.current.chat.windows.navigator)
    walk.navigator_click(second.line, second.first)
    local index, window = state.current.index, vim.api.nvim_get_current_win()
    local after = state.current.windows.after
    close_all()
    assert(index == 2, tostring(index))
    assert(window == after, "the code window does not have the cursor")
  end,
  ["a hidden chat has a button in the code window to show it"] = function()
    open("commit")
    walk.toggle_hidden()
    local bar = vim.wo[state.current.windows.after].winbar
    _G.taskdeck_walk_click(9)
    local shown = vim.wait(2000, function()
      local window = state.current.chat.windows.conversation
      return window ~= nil and vim.api.nvim_win_is_valid(window)
    end)
    close_all()
    assert(bar:find("Show chat", 1, true), bar)
    assert(shown, "the chat did not come back")
  end,
  ["messages are labelled and coloured by who wrote them"] = function()
    local _, log = open("commit")
    wait_for_answers(log, 1)
    walk.ask_question("why is it written twice?")
    wait_for_answers(log, 2)
    local lines = vim.api.nvim_buf_get_lines(state.current.chat.conversation, 0, -1, false)
    local groups = {}
    for _, mark in ipairs(vim.api.nvim_buf_get_extmarks(state.current.chat.conversation, -1, 0, -1, { details = true })) do
      local details = mark[4]
      groups[details.hl_group or (details.virt_text and details.virt_text[1][2]) or ""] = true
    end
    close_all()
    assert(vim.tbl_contains(lines, "  You") and vim.tbl_contains(lines, "  Helper"), vim.inspect(lines))
    assert(groups.TaskdeckWalkYou and groups.TaskdeckWalkHelper, vim.inspect(groups))
  end,
  ["stop ends the helper's answer"] = function()
    vim.env.FAKE_CLAUDE_DELAY = "1"
    local _, log = open("commit")
    vim.env.FAKE_CLAUDE_DELAY = nil
    walk.stop_answer()
    local interrupted = vim.wait(5000, function()
      return vim.fn.filereadable(log) == 1 and table.concat(vim.fn.readfile(log), "\n"):find('"interrupt"', 1, true) ~= nil
        and state.current.running == nil
    end)
    local text = conversation_text()
    close_all()
    assert(interrupted, "no interrupt was sent")
    assert(text:find("stopped", 1, true), text)
  end,
  ["the button bar has the actions"] = function()
    open("commit")
    local bar = vim.wo[state.current.chat.windows.navigator].winbar
    close_all()
    for _, label in ipairs({ "Prev", "Next", "Views", "Old side", "Lines", "Stop", "Redo", "Float", "Hide" }) do
      assert(bar:find(label, 1, true), label .. " is missing: " .. bar)
    end
  end,
  ["each section shows only its own explanation"] = function()
    local _, log = open("commit")
    wait_for_answers(log, 1)
    walk.next()
    wait_for_answers(log, 2)
    local text = conversation_text()
    close_all()
    assert(count_answers(text) == 1 and text:find("Section 2 of 3", 1, true), text)
  end,
  ["going back shows the saved explanation without asking again"] = function()
    local _, log = open("commit")
    wait_for_answers(log, 1)
    walk.next()
    wait_for_answers(log, 2)
    walk.previous()
    vim.wait(700)
    local messages, text = sent_messages(log), conversation_text()
    close_all()
    assert(#messages == 2, vim.inspect(messages))
    assert(count_answers(text) == 1 and text:find("Section 1 of 3", 1, true), text)
  end,
  ["a question stays with its section"] = function()
    local _, log = open("commit")
    wait_for_answers(log, 1)
    walk.ask_question("what does line 2 do?")
    wait_for_answers(log, 2)
    walk.next()
    wait_for_answers(log, 3)
    local section_two = conversation_text()
    walk.previous()
    local section_one = conversation_text()
    close_all()
    assert(not section_two:find("what does line 2 do?", 1, true), section_two)
    assert(section_one:find("what does line 2 do?", 1, true) and count_answers(section_one) == 2, section_one)
  end,
  ["an answer that arrives after moving on stays with its section"] = function()
    vim.env.FAKE_CLAUDE_DELAY = "0.6"
    local _, log = open("commit")
    vim.env.FAKE_CLAUDE_DELAY = nil
    walk.next()
    wait_for_answers(log, 2)
    local section_two = conversation_text()
    walk.previous()
    vim.wait(500)
    local section_one, messages = conversation_text(), sent_messages(log)
    close_all()
    assert(count_answers(section_two) == 1, section_two)
    assert(count_answers(section_one) == 1, section_one)
    assert(#messages == 2, vim.inspect(messages))
  end,
  ["a section skipped before it was explained is explained on return"] = function()
    vim.env.FAKE_CLAUDE_DELAY = "0.5"
    local _, log = open("commit")
    vim.env.FAKE_CLAUDE_DELAY = nil
    walk.next()
    walk.next()
    wait_for_answers(log, 2)
    walk.previous()
    wait_for_answers(log, 3)
    local messages, text = sent_messages(log), conversation_text()
    close_all()
    assert(#messages == 3 and messages[3]:find("Section 2 of 3", 1, true), vim.inspect(messages))
    assert(count_answers(text) == 1, text)
  end,
  ["the last turn shows a file the agent made earlier as unchanged, not deleted"] = function()
    local folder = repository(false)
    vim.fn.writefile({ "made by the agent" }, folder .. "/u.go")
    local index = vim.fn.tempname()
    git_with_index(folder, index, "read-tree", "HEAD")
    git_with_index(folder, index, "add", "-A")
    local tree = git_with_index(folder, index, "write-tree")
    local snapshot = git(folder, "commit-tree", tree, "-p", "HEAD", "-m", "snapshot")
    local lines = numbered(30)
    lines[5] = "changed 5"
    vim.fn.writefile(lines, folder .. "/a.go")
    open("last", { folder = folder, last_turn_from = snapshot })
    local paths = vim.tbl_map(function(section) return section.path .. " " .. section.kind end, state.current.sections)
    close_all()
    assert(vim.deep_equal(paths, { "a.go change" }), vim.inspect(paths))
  end,
  ["file names with spaces and accents open with their lines"] = function()
    local folder = repository(false)
    vim.fn.writefile({ "one", "two" }, folder .. "/plain file.go")
    vim.fn.writefile({ "un" }, folder .. "/café.go")
    git(folder, "add", "-A")
    git(folder, "commit", "-q", "-m", "names")
    vim.fn.writefile({ "one", "TWO" }, folder .. "/plain file.go")
    vim.fn.writefile({ "deux" }, folder .. "/café.go")
    open("commit", { folder = folder })
    local paths = vim.tbl_map(function(section) return section.path end, state.current.sections)
    local shown = vim.api.nvim_buf_get_lines(state.current.buffers.after, 0, -1, false)
    local before = vim.api.nvim_buf_get_lines(state.current.buffers.before, 0, -1, false)
    close_all()
    assert(vim.deep_equal(paths, { "café.go", "plain file.go" }), vim.inspect(paths))
    assert(vim.deep_equal(shown, { "deux" }) and vim.deep_equal(before, { "un" }), vim.inspect({ shown, before }))
  end,
  ["a helper error is shown in the chat"] = function()
    vim.env.FAKE_CLAUDE_ERROR = "1"
    open("commit")
    vim.env.FAKE_CLAUDE_ERROR = nil
    local shown = vim.wait(5000, function() return conversation_text():find("You have hit your usage limit", 1, true) ~= nil end)
    local text = conversation_text()
    close_all()
    assert(shown, text)
  end,
  ["the chat says the helper is thinking until it answers"] = function()
    vim.env.FAKE_CLAUDE_DELAY = "1"
    open("commit")
    vim.env.FAKE_CLAUDE_DELAY = nil
    local thinking = conversation_text():find("thinking…", 1, true) ~= nil
    local answered = vim.wait(5000, function() return conversation_text():find("checks the chat", 1, true) ~= nil end)
    local still_thinking = conversation_text():find("thinking…", 1, true) ~= nil
    close_all()
    assert(thinking and answered and not still_thinking, tostring(thinking) .. " " .. tostring(answered) .. " " .. tostring(still_thinking))
  end,
  ["moving quickly asks only about the newest section"] = function()
    vim.env.FAKE_CLAUDE_DELAY = "0.5"
    local _, log = open("commit")
    vim.env.FAKE_CLAUDE_DELAY = nil
    walk.next()
    walk.next()
    vim.wait(6000, function() return #sent_messages(log) >= 2 and state.current.running == nil end)
    vim.wait(700)
    local messages = sent_messages(log)
    close_all()
    assert(#messages == 2, vim.inspect(messages))
    assert(messages[2]:find("Section 3 of 3", 1, true), messages[2])
  end,
  ["a pointer from an answer the person moved past is not shown"] = function()
    vim.env.FAKE_CLAUDE_DELAY = "2"
    open("commit")
    vim.env.FAKE_CLAUDE_DELAY = nil
    walk.next()
    local answer = vim.json.decode(tools.call(vim.json.encode({ tool = "walk_show", arguments = { side = "after", start_line = 1 } })))
    local marks = vim.api.nvim_buf_get_extmarks(state.current.buffers.after, state.namespace, 0, -1, {})
    close_all()
    assert(#marks == 0, "the old answer's pointer was shown")
    assert(answer.text:find("moved on", 1, true), answer.text)
  end,
  ["after the helper restarts a tour is read as a tour"] = function()
    local arguments_log = vim.fn.tempname()
    vim.env.FAKE_CLAUDE_ARGS_LOG, vim.env.FAKE_CLAUDE_DIE_ON, vim.env.FAKE_CLAUDE_TOUR = arguments_log, "2", "1"
    open("commit")
    vim.wait(5000, function() return conversation_text():find("checks the chat", 1, true) ~= nil end)
    walk.next()
    local stopped = vim.wait(5000, function() return state.current.helper_failed == true end)
    vim.env.FAKE_CLAUDE_DIE_ON = nil
    walk.ask()
    vim.cmd("stopinsert")
    walk.toggle_mode()
    local toured = vim.wait(5000, function() return state.current.mode == "normal" end)
    local stops, starts = state.current.stops, helper_starts(arguments_log)
    vim.env.FAKE_CLAUDE_ARGS_LOG, vim.env.FAKE_CLAUDE_TOUR = nil, nil
    close_all()
    assert(stopped, "the helper did not stop")
    assert(toured and stops[1] and stops[1].title == "start", vim.inspect(stops))
    assert(#starts == 2 and starts[2]:find("--resume", 1, true), vim.inspect(starts))
  end,
  ["a helper that never started begins a new conversation when started again"] = function()
    local arguments_log = vim.fn.tempname()
    vim.env.FAKE_CLAUDE_ARGS_LOG, vim.env.FAKE_CLAUDE_FAIL = arguments_log, "1"
    open("commit")
    local stopped = vim.wait(5000, function() return state.current.helper_failed == true end)
    vim.env.FAKE_CLAUDE_FAIL = nil
    walk.ask()
    vim.cmd("stopinsert")
    vim.wait(3000, function() return #helper_starts(arguments_log) == 2 end)
    local starts = helper_starts(arguments_log)
    vim.env.FAKE_CLAUDE_ARGS_LOG = nil
    close_all()
    assert(stopped and #starts == 2, vim.inspect(starts))
    assert(not starts[2]:find("--resume", 1, true) and starts[2]:find("--session-id", 1, true), starts[2])
  end,
  ["switching modes in a code tour never quits Neovim"] = function()
    local quits = 0
    local original_quit, original_select = walk.quit_neovim, vim.ui.select
    walk.quit_neovim = function() quits = quits + 1 end
    vim.ui.select = function() end
    vim.env.TASKDECK_WALK_LAUNCHED = "1"
    open("flow")
    walk.toggle_mode()
    vim.env.TASKDECK_WALK_LAUNCHED = nil
    local still_open, quits_while_switching = state.current ~= nil, quits
    vim.ui.select = original_select
    close_all()
    walk.quit_neovim = original_quit
    assert(quits_while_switching == 0 and still_open, "quits " .. quits_while_switching .. ", open " .. tostring(still_open))
  end,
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
    assert(vim.fn.maparg("<Tab>", "n") ~= "", "Tab is not mapped in the walkthrough")
    walk.next()
    assert(state.current.index == 2, tostring(state.current.index))
    assert(vim.wait(5000, function() return #sent_messages(log) >= 2 and state.current.running == nil end), vim.inspect(sent_messages(log)))
    assert(sent_messages(log)[2]:find("Section 2 of 3", 1, true), sent_messages(log)[2])
    walk.previous()
    assert(state.current.index == 1)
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
  ["the newest code is on the left and the old code on the right"] = function()
    open("commit")
    local after, before = state.current.windows.after, state.current.windows.before
    local newest_left = vim.api.nvim_win_get_position(after)[2] < vim.api.nvim_win_get_position(before)[2]
    close_all()
    assert(newest_left, "the old code is on the left")
  end,
  ["the code bar names the view"] = function()
    open("commit")
    local bar = vim.wo[state.current.windows.after].winbar
    close_all()
    assert(bar:find("Since the last commit · Section 1 of 3", 1, true), bar)
  end,
  ["\\d hides and shows the old side, keeping the place"] = function()
    open("commit")
    walk.next()
    walk.toggle_old()
    local hidden = state.current.windows.before == nil or not vim.api.nvim_win_is_valid(state.current.windows.before)
    local index, card = state.current.index, state.current.chat.current
    walk.toggle_old()
    local before = state.current.windows.before
    local shown = before ~= nil and vim.api.nvim_win_is_valid(before) and vim.wo[before].diff
    close_all()
    assert(hidden and shown, "hidden " .. tostring(hidden) .. ", shown again " .. tostring(shown))
    assert(index == 2 and card ~= nil, tostring(index))
  end,
  ["\\d in how the code works compares a changed file with where the branch started"] = function()
    vim.env.FAKE_CLAUDE_TOUR = "1"
    local folder = repository()
    local _, log = open("flow", { folder = folder, ticket_from = git(folder, "rev-parse", "HEAD") })
    walk.ask_question("how does it work?")
    vim.wait(5000, function() return state.current.stops and #state.current.stops > 0 end)
    vim.env.FAKE_CLAUDE_TOUR = nil
    local hidden_at_first = state.current.windows.before == nil
    walk.toggle_old()
    local before = state.current.windows.before
    local old_lines = before and vim.api.nvim_win_is_valid(before) and vim.api.nvim_buf_get_lines(vim.api.nvim_win_get_buf(before), 0, 3, false) or {}
    local compared = before ~= nil and vim.api.nvim_win_is_valid(before) and vim.wo[before].diff
    wait_for_answers(log, 1)
    close_all()
    assert(hidden_at_first, "the tour showed the old side before \\d")
    assert(compared and old_lines[2] == "line 2", vim.inspect(old_lines))
  end,
  ["\\d in how the code works says when a file did not change"] = function()
    vim.env.FAKE_CLAUDE_TOUR = "1"
    local folder = repository(false)
    local _, log = open("flow", { folder = folder, ticket_from = git(folder, "rev-parse", "HEAD") })
    walk.ask_question("how does it work?")
    vim.wait(5000, function() return state.current.stops and #state.current.stops > 0 end)
    vim.env.FAKE_CLAUDE_TOUR = nil
    walk.toggle_old()
    local before = state.current.windows.before
    local bar = vim.wo[state.current.windows.after].winbar
    wait_for_answers(log, 1)
    close_all()
    assert(before == nil or not vim.api.nvim_win_is_valid(before), "an old side for an unchanged file")
    assert(bar:find("unchanged since the branch started", 1, true), bar)
  end,
  ["the view menu marks the view you are in and the ones you started"] = function()
    local folder = repository()
    open("commit", { folder = folder, ticket_from = git(folder, "rev-parse", "HEAD") })
    local first = walk.view_menu_items()
    walk.switch_view("ticket")
    local second = walk.view_menu_items()
    close_all()
    local function label(items, view)
      for _, item in ipairs(items) do
        if item.view == view and item.action == "view" then return item.label end
      end
      return ""
    end
    assert(label(first, "commit"):find("^● ") and label(first, "ticket"):find("^  "), vim.inspect(first))
    assert(label(second, "ticket"):find("^● ") and label(second, "commit"):find("^✓ "), vim.inspect(second))
    assert(vim.tbl_contains(vim.tbl_map(function(item) return item.action end, first), "start_over"), vim.inspect(first))
  end,
  ["picking another view switches in the same tab and resumes where you left off"] = function()
    local folder = repository()
    open("commit", { folder = folder, ticket_from = git(folder, "rev-parse", "HEAD") })
    walk.next()
    local tab, running_helper = state.current.tabpage, state.current.helper
    walk.switch_view("ticket")
    local in_ticket = state.current.range_mode == "ticket" and state.current.index == 1 and state.current.mode == "diff"
    walk.switch_view("commit")
    local same_tab, same_helper = state.current.tabpage == tab, state.current.helper == running_helper
    local resumed = state.current.range_mode == "commit" and state.current.index == 2
    close_all()
    assert(in_ticket and resumed, "ticket " .. tostring(in_ticket) .. ", resumed " .. tostring(resumed))
    assert(same_tab and same_helper, "the walkthrough was reopened")
  end,
  ["a walkthrough opened again resumes the view where you left off"] = function()
    local save_file = vim.fn.tempname()
    local folder = open("commit", { save_file = save_file })
    walk.next()
    close_all()
    open("commit", { folder = folder, save_file = save_file })
    local index = state.current.index
    close_all()
    assert(index == 2, tostring(index))
  end,
  ["start over forgets this view's explanations and explains again"] = function()
    local _, log = open("commit")
    wait_for_answers(log, 1)
    local key = state.current.sections[1].key
    walk.next()
    walk.start_over()
    local cleared = #state.current.chat.cards[key].messages <= 1 and state.current.index == 1
    wait_for_answers(log, 3)
    local asked = vim.tbl_filter(function(message) return message:find("Section 1 of 3", 1, true) ~= nil end, sent_messages(log))
    close_all()
    assert(cleared, vim.inspect(state.current and state.current.chat.cards[key]))
    assert(#asked == 2, vim.inspect(sent_messages(log)))
  end,
  ["start over in how the code works forgets the tour"] = function()
    vim.env.FAKE_CLAUDE_TOUR = "1"
    local _, log = open("flow")
    walk.ask_question("how does it work?")
    vim.wait(5000, function() return state.current.stops and #state.current.stops > 0 end)
    vim.env.FAKE_CLAUDE_TOUR = nil
    wait_for_answers(log, 2)
    walk.start_over()
    local stops, card = state.current.stops, state.current.chat.current
    close_all()
    assert(#stops == 0 and card == "tour:start", vim.inspect(stops) .. " " .. tostring(card))
  end,
  ["start over finds the parts again from the current files"] = function()
    local folder = open("commit")
    local before = #state.current.sections
    vim.fn.writefile({ "b 1", "b changed 2", "b 3", "b 4", "b 5" }, folder .. "/b.go")
    walk.start_over()
    local paths = vim.tbl_map(function(section) return section.path end, state.current.sections)
    close_all()
    assert(before == 3 and #paths == 4 and vim.tbl_contains(paths, "b.go"), before .. " " .. vim.inspect(paths))
  end,
}
