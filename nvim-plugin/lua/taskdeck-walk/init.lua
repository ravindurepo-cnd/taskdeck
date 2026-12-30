-- The walkthrough: a range's changes (or a tour of the code) section by section, side by side
-- with a chat panel whose helper explains each part, points at lines and answers questions.
local diff = require("taskdeck-walk.diff")
local helper = require("taskdeck-walk.helper")
local layout = require("taskdeck-walk.layout")
local state = require("taskdeck-walk.state")
local saved = require("taskdeck-walk.saved")
local tools = require("taskdeck-walk.tools")
local tour = require("taskdeck-walk.tour")

local M = {}

--- Where the chat's layout (side or float, hidden or not) is remembered between walkthroughs.
M.settings_path = vim.fn.stdpath("state") .. "/taskdeck-walk.json"

local section_namespace = vim.api.nvim_create_namespace("taskdeck_walk_section")
local walk_counter = 0
local pick, close_view, show_tour_old_side

local choices = {
  { mode = "last", label = "What the agent changed in its last turn" },
  { mode = "ticket", label = "Everything on this ticket (since the branch started)" },
  { mode = "commit", label = "Changes since the last commit" },
  { mode = "flow", label = "How the code works (a tour of the code)" },
}
--- Each view's short name, for the code's top bar and the chat's button.
local view_names = { last = "Last turn", ticket = "This ticket", commit = "Since the last commit", flow = "How the code works" }
--- What each range view's old side shows.
local old_side_names = { last = "before the agent's last turn", ticket = "where the branch started", commit = "the last commit" }
local range_starts = { last = "lastTurnFrom", ticket = "ticketFrom", commit = "commitFrom" }
local missing_ranges = { last = "No earlier turn recorded yet", ticket = "No base branch found for this ticket",
  commit = "There is no commit here yet" }

local function notify(message)
  vim.notify(message, vim.log.levels.INFO, { title = "Walk through" })
end

--- The remembered layout, or the defaults (beside the code, shown).
local function read_settings()
  local file = io.open(M.settings_path, "r")
  if not file then
    return {}
  end
  local content = file:read("*a")
  file:close()
  local decoded, settings = pcall(vim.json.decode, content)
  return decoded and type(settings) == "table" and settings or {}
end

local function save_settings(walk)
  vim.fn.mkdir(vim.fs.dirname(M.settings_path), "p")
  local file = io.open(M.settings_path, "w")
  if file then
    file:write(vim.json.encode({ layout = walk.layout, hidden = walk.hidden }))
    file:close()
  end
end

--- A new random conversation id (UUID version 4).
local function new_session_id()
  local bytes = { string.byte(vim.uv.random(16), 1, 16) }
  bytes[7] = bit.bor(bit.band(bytes[7], 0x0f), 0x40)
  bytes[9] = bit.bor(bit.band(bytes[9], 0x3f), 0x80)
  local hex = {}
  for index, byte in ipairs(bytes) do
    table.insert(hex, string.format("%02x", byte))
    if index == 4 or index == 6 or index == 8 or index == 10 then
      table.insert(hex, "-")
    end
  end
  return table.concat(hex)
end

--- What taskdeck says about this walkthrough's folder (`taskdeck walk --info --json`).
local function load_info(options)
  if options.info then
    return options.info
  end
  local command = { vim.env.TASKDECK_WALK_TASKDECK or "taskdeck", "walk", "--info", "--json" }
  if vim.env.TASKDECK_WALK_TASK and vim.env.TASKDECK_WALK_TASK ~= "" then
    vim.list_extend(command, { "--task", vim.env.TASKDECK_WALK_TASK, "--chat", vim.env.TASKDECK_WALK_CHAT or "" })
  end
  local started, process = pcall(vim.system, command, { text = true, cwd = vim.fn.getcwd() })
  if not started then
    return nil, "taskdeck is not installed"
  end
  local result = process:wait()
  if result.code ~= 0 then
    return nil, vim.trim(result.stderr or "")
  end
  local decoded, info = pcall(vim.json.decode, result.stdout or "")
  if not decoded then
    return nil, "taskdeck's answer could not be read"
  end
  return info
end

--- Sends the next waiting turn when the helper is free: one turn runs at a time, so each answer
--- belongs to the turn in walk.running.
local function pump(walk)
  if walk.running or #walk.queue == 0 or not walk.helper or not walk.helper.alive() then
    return
  end
  walk.running = table.remove(walk.queue, 1)
  walk.tour_text = ""
  layout.set_status(walk, walk.running.kind == "tour" and "planning a tour…" or "thinking…", walk.running.card)
  walk.helper.send(walk.running.text)
end

--- Forgets that a dropped or failed explanation was asked for, so its card asks again when shown.
local function forget_asked(walk, turn)
  if turn and turn.kind == "section" then
    layout.card(walk, turn.card).asked[turn.text] = nil
  end
end

--- Asks the helper for the shown card; kind is "section" (explain where the person is),
--- "question" or "tour". A new section explanation replaces one still waiting. The answer goes to
--- the card it was asked from. Returns false when the helper is not running.
local function ask_helper(walk, text, kind)
  if not walk.helper or not walk.helper.alive() then
    if not walk.helper_failed then
      layout.add(walk, "note", "The helper is not running. Press \\a to start it again.")
    end
    walk.helper_failed = true
    return false
  end
  kind = kind or "question"
  if kind == "section" then
    local kept = {}
    for _, turn in ipairs(walk.queue) do
      if turn.kind == "section" then
        forget_asked(walk, turn)
      else
        table.insert(kept, turn)
      end
    end
    walk.queue = kept
  end
  table.insert(walk.queue, { kind = kind, text = text, card = walk.chat.current })
  pump(walk)
  return true
end

--- Asks for the shown card's explanation once: when the person comes back, it is already there.
local function explain(walk, prompt)
  local card = layout.card(walk, walk.chat.current)
  if card.asked[prompt] then
    return
  end
  card.asked[prompt] = true
  if not ask_helper(walk, prompt, "section") then
    card.asked[prompt] = nil
  end
end

--- Marks a line range of a buffer as the place being explained (a bar in the sign column).
local function mark_lines(buffer, first, count)
  if not buffer or not vim.api.nvim_buf_is_valid(buffer) or first < 1 then
    return
  end
  local last_line = vim.api.nvim_buf_line_count(buffer)
  for line = first, math.min(first + math.max(count, 1) - 1, last_line) do
    vim.api.nvim_buf_set_extmark(buffer, section_namespace, line - 1, 0, { sign_text = "▌", sign_hl_group = "TaskdeckWalkSection" })
  end
end

local function clear_marks()
  for _, buffer in ipairs(vim.api.nvim_list_bufs()) do
    if vim.api.nvim_buf_is_valid(buffer) then
      vim.api.nvim_buf_clear_namespace(buffer, section_namespace, 0, -1)
    end
  end
end

--- Puts a window's cursor on line (clamped to its buffer) and centres it.
local function place_cursor(window, line)
  if not window or not vim.api.nvim_win_is_valid(window) then
    return
  end
  local last = vim.api.nvim_buf_line_count(vim.api.nvim_win_get_buf(window))
  vim.api.nvim_win_set_cursor(window, { math.max(1, math.min(line, last)), 0 })
  vim.api.nvim_win_call(window, function() vim.cmd("normal! zz") end)
end

local function set_diff(walk, on)
  for _, window in ipairs({ walk.windows.before, walk.windows.after }) do
    if window and vim.api.nvim_win_is_valid(window) then
      vim.api.nvim_win_call(window, function() vim.cmd(on and "diffthis" or "diffoff") end)
    end
  end
end

--- The view the person is in: a range (last, ticket, commit) or the code tour (flow).
local function current_view(walk)
  return walk.mode == "normal" and "flow" or walk.range_mode
end

--- What is remembered for a view: where the person was in it and whether its old side shows.
local function view_state(walk, view)
  walk.views[view] = walk.views[view] or {}
  return walk.views[view]
end

--- Whether the view shows the old code beside the new: on for the ranges, off for the tour,
--- until \d says otherwise.
local function old_shown(walk, view)
  local remembered = walk.views[view]
  if remembered and remembered.old ~= nil then
    return remembered.old
  end
  return view ~= "flow"
end

--- Remembers where the person is in the current view, so coming back to it resumes there.
local function remember_position(walk)
  local remembered = view_state(walk, current_view(walk))
  if walk.mode == "normal" then
    remembered.stop_index = walk.stop_index
  else
    remembered.index = walk.index
  end
end

--- Closes the old code's window, leaving the code alone on the left.
local function close_old_side(walk)
  set_diff(walk, false)
  if walk.windows.before and vim.api.nvim_win_is_valid(walk.windows.before) then
    vim.api.nvim_win_close(walk.windows.before, true)
  end
  walk.windows.before, walk.buffers.before = nil, nil
end

--- A read-only scratch buffer for text that is not a file on disk.
local function scratch_buffer(name, lines, filetype)
  local buffer = vim.api.nvim_create_buf(false, true)
  vim.bo[buffer].bufhidden = "hide"
  vim.api.nvim_buf_set_lines(buffer, 0, -1, false, lines)
  vim.bo[buffer].modifiable = false
  vim.bo[buffer].filetype = filetype or ""
  pcall(vim.api.nvim_buf_set_name, buffer, name)
  return buffer
end

--- Makes sure the old code's window exists, right of the code: the newest code is on the left.
local function ensure_before_window(walk)
  if walk.windows.before and vim.api.nvim_win_is_valid(walk.windows.before) then
    return
  end
  local return_to = vim.api.nvim_get_current_win()
  vim.api.nvim_set_current_win(walk.windows.after)
  vim.cmd("rightbelow vsplit")
  walk.windows.before = vim.api.nvim_get_current_win()
  if vim.api.nvim_win_is_valid(return_to) then
    vim.api.nvim_set_current_win(return_to)
  end
end

--- The code window's top bar: where the person is and, while the chat is hidden, a button that
--- shows it again.
local function set_code_bar(walk, title)
  walk.code_title = title or walk.code_title or ""
  local bar = " " .. layout.escape_bar(walk.code_title)
  if walk.hidden then
    bar = bar .. "  " .. layout.button(9, "☰ Show chat")
  end
  if walk.windows.after and vim.api.nvim_win_is_valid(walk.windows.after) then
    vim.wo[walk.windows.after].winbar = bar
  end
end

--- Opens a file of the walkthrough's repository in the code window.
local function show_file(walk, path)
  local buffer = vim.fn.bufadd(path:sub(1, 1) == "/" and path or (walk.root .. "/" .. path))
  vim.fn.bufload(buffer)
  vim.bo[buffer].buflisted = true
  vim.api.nvim_win_set_buf(walk.windows.after, buffer)
  walk.buffers.after = buffer
  return buffer
end

--- Shows the current section side by side and, unless quiet, asks the helper to explain it.
local function show_section(walk, quiet)
  walk.position = nil
  local section = walk.sections[walk.index]
  local filetype = vim.filetype.match({ filename = section.path }) or ""
  local view = current_view(walk)
  local with_old = old_shown(walk, view)
  set_diff(walk, false)
  if with_old then
    ensure_before_window(walk)
    local before_lines = section.kind == "added" and { "(a new file)" } or diff.before_lines(walk.root, walk.from, section.path)
    walk.buffers.before = scratch_buffer(string.format("walk://%d/before/%d/%s", walk.id, walk.index, section.path), before_lines, filetype)
    vim.api.nvim_win_set_buf(walk.windows.before, walk.buffers.before)
  else
    close_old_side(walk)
    walk.buffers.before = nil
  end
  if section.kind == "deleted" then
    walk.buffers.after = scratch_buffer(string.format("walk://%d/deleted/%d/%s", walk.id, walk.index, section.path), { "(this file was deleted)" })
    vim.api.nvim_win_set_buf(walk.windows.after, walk.buffers.after)
  else
    show_file(walk, section.path)
  end
  if section.kind == "change" and with_old then
    set_diff(walk, true)
  end
  clear_marks()
  tools.clear()
  mark_lines(walk.buffers.before, section.old_start, section.old_count)
  mark_lines(walk.buffers.after, section.new_start, section.new_count)
  local line = walk.line_mode and (section.new_start + walk.line - 1) or section.new_start
  if with_old then
    place_cursor(walk.windows.before, math.max(section.old_start, 1))
    vim.wo[walk.windows.before].winbar = " " .. old_side_names[view]
  end
  place_cursor(walk.windows.after, math.max(line, 1))
  local title = string.format("Section %d of %d · %s", walk.index, #walk.sections, section.path)
  walk.old_on = with_old
  set_code_bar(walk, view_names[view] .. " · " .. title)
  remember_position(walk)
  layout.show_card(walk, section.key, title)
  if quiet then
    return
  end
  if walk.line_mode then
    explain(walk, string.format("Line %d of this section (%s line %d). Explain it in one sentence.", walk.line, section.path, line))
  elseif section.kind == "added" then
    explain(walk, string.format("Section %d of %d: %s, a new file (%d lines). Explain it.", walk.index, #walk.sections, section.path, section.new_count))
  elseif section.kind == "deleted" then
    explain(walk, string.format("Section %d of %d: %s was deleted (%d lines). Explain what it did.", walk.index, #walk.sections, section.path, section.old_count))
  else
    explain(walk, string.format("Section %d of %d: %s, new lines %d-%d (old %d-%d). Explain it.", walk.index, #walk.sections, section.path,
      section.new_start, section.new_start + math.max(section.new_count, 1) - 1, section.old_start, section.old_start + math.max(section.old_count, 1) - 1))
  end
end

--- Where the code tour's old side compares from: where the branch started, else the last
--- commit; with its name and the moment it stands for. nil when there is neither.
local function tour_base(walk)
  local info = walk.info or {}
  if info.ticketFrom and info.ticketFrom ~= "" then
    return info.ticketFrom, "where the branch started", "the branch started"
  end
  if info.commitFrom and info.commitFrom ~= "" then
    return info.commitFrom, "the last commit", "the last commit"
  end
  return nil, "", ""
end

--- Shows a tour stop's file as it was where the branch started, beside the code, when \d asks
--- for it and the file changed since; returns a note for the code's top bar otherwise.
show_tour_old_side = function(walk, stop)
  set_diff(walk, false)
  if not old_shown(walk, "flow") then
    close_old_side(walk)
    return ""
  end
  local base, base_name, since = tour_base(walk)
  if not base then
    close_old_side(walk)
    return " · nothing to compare with"
  end
  local relative = stop.path:sub(1, #walk.root + 1) == walk.root .. "/" and stop.path:sub(#walk.root + 2) or stop.path
  local full = walk.root .. "/" .. relative
  local old_lines = diff.before_lines(walk.root, base, relative)
  if vim.deep_equal(old_lines, vim.fn.readfile(full)) then
    close_old_side(walk)
    return " · unchanged since " .. since
  end
  ensure_before_window(walk)
  local filetype = vim.filetype.match({ filename = relative }) or ""
  local shown_lines = #old_lines > 0 and old_lines or { "(a new file since " .. since .. ")" }
  walk.buffers.before = scratch_buffer(string.format("walk://%d/tour-before/%d/%s", walk.id, walk.stop_index, relative), shown_lines, filetype)
  vim.api.nvim_win_set_buf(walk.windows.before, walk.buffers.before)
  vim.wo[walk.windows.before].winbar = " " .. base_name
  if #old_lines > 0 then
    set_diff(walk, true)
  end
  place_cursor(walk.windows.before, stop.start_line)
  return ""
end

--- Shows the current stop of a tour and, unless quiet, asks the helper to explain it.
local function show_stop(walk, quiet)
  local stop = walk.stops[walk.stop_index]
  if not stop then
    return
  end
  walk.position = nil
  local buffer = show_file(walk, stop.path)
  local compared = show_tour_old_side(walk, stop)
  clear_marks()
  tools.clear()
  mark_lines(buffer, stop.start_line, stop.end_line - stop.start_line + 1)
  local line = walk.line_mode and (stop.start_line + walk.line - 1) or stop.start_line
  place_cursor(walk.windows.after, line)
  local title = string.format("Stop %d of %d · %s · %s", walk.stop_index, #walk.stops, stop.title,
    vim.fn.fnamemodify(vim.api.nvim_buf_get_name(buffer), ":~:."))
  walk.old_on = old_shown(walk, "flow")
  set_code_bar(walk, view_names.flow .. " · " .. title .. compared)
  remember_position(walk)
  layout.show_card(walk, stop.key, title)
  if quiet then
    return
  end
  if walk.line_mode then
    explain(walk, string.format("Line %d of this stop (%s line %d). Explain it in one sentence.", walk.line, stop.path, line))
  else
    explain(walk, string.format("Stop %d of %d: %s lines %d-%d (%s). Explain it.", walk.stop_index, #walk.stops, stop.path, stop.start_line, stop.end_line, stop.title))
  end
end

--- Saves the walkthrough so it can be opened again where it was.
local function save_walk(walk)
  saved.write(walk.save_file, walk)
end

--- Whether path lines first-last are the step's own code (key names the step): pointing there
--- explains the step, it is not a jump somewhere else.
local function is_own_place(walk, key, path, first, last)
  local step = walk.step_places[key]
  if not step or vim.fn.resolve(step.path) ~= vim.fn.resolve(path) then
    return false
  end
  return first <= step.last + 5 and last >= step.first - 5
end

--- Records a place the helper opened while answering, as a dot under the step the answer belongs
--- to, one row further down each time. Opening a file and then pointing at lines there is one
--- place.
local function record_place(walk, path, first, last, note)
  local turn = walk.running
  if not turn or is_own_place(walk, turn.card, path, first, last) then
    return
  end
  local places = walk.places[turn.card] or {}
  walk.places[turn.card] = places
  local newest = turn.place_index and places[turn.place_index]
  if newest and newest.path == path and (newest.note == nil or (first <= newest.last + 2 and last >= newest.first - 2)) then
    newest.first, newest.last, newest.note = first, last, note or newest.note
  else
    table.insert(places, { path = path, first = first, last = last, note = note })
    turn.place_index = #places
  end
  walk.position = { card = turn.card, place = turn.place_index }
  save_walk(walk)
  layout.render_navigator(walk)
end

--- The steps of the current mode by number, keyed by their cards; 0 is the code tour's start.
local function step_keys(walk)
  local keys = {}
  if walk.mode == "diff" and walk.sections then
    for index, section in ipairs(walk.sections) do
      keys[index] = section.key
    end
  elseif walk.stops and #walk.stops > 0 then
    for index, stop in ipairs(walk.stops) do
      keys[index] = stop.key
    end
  else
    keys[0] = "tour:start"
  end
  return keys
end

--- Shows a place the helper opened earlier: its lines and note in the code window, and the card
--- of the step the question was asked from.
local function show_place(walk, key, place_number)
  local place = (walk.places[key] or {})[place_number]
  if not place then
    return
  end
  for index, step_key in pairs(step_keys(walk)) do
    if step_key == key and index > 0 then
      if walk.mode == "diff" then walk.index = index else walk.stop_index = index end
    end
  end
  walk.leave_diff()
  local buffer = show_file(walk, place.path)
  clear_marks()
  tools.highlight(buffer, walk.windows.after, place.first, place.last, place.note)
  walk.position = { card = key, place = place_number }
  local card = layout.card(walk, key)
  set_code_bar(walk, card.title .. " → " .. vim.fn.fnamemodify(place.path, ":t") .. ":" .. place.first)
  layout.show_card(walk, key)
end

--- What the steps show: the current mode's steps, which have an explanation, where the person
--- is, and under each step the places reached from it.
local function navigator_options(walk)
  local options = { explained = {}, columns = {}, on_place = walk.position ~= nil, most_rows = layout.most_branch_rows }
  if walk.mode == "diff" and walk.sections then
    options.steps, options.step = #walk.sections, walk.index
  elseif walk.stops and #walk.stops > 0 then
    options.steps, options.step = #walk.stops, walk.stop_index
  else
    options.steps, options.empty_text = 0, "Ask what to walk through"
  end
  for index, key in pairs(step_keys(walk)) do
    for _, message in ipairs((walk.chat.cards[key] or {}).messages or {}) do
      options.explained[index] = options.explained[index] or message.who == "helper"
    end
    local places = walk.places[key]
    if places and #places > 0 then
      local labels = {}
      for _, place in ipairs(places) do
        table.insert(labels, vim.fn.fnamemodify(place.path, ":t") .. ":" .. place.first)
      end
      local current = walk.position and walk.position.card == key and walk.position.place or nil
      options.columns[index] = { labels = labels, current = current }
    end
  end
  return options
end

--- Goes where a dot in the steps leads: a step ({step = n}) or a place under one ({column = n,
--- place = n}).
local function go_to(walk, target)
  if target.column then
    show_place(walk, step_keys(walk)[target.column], target.place)
    return
  end
  walk.line = 1
  if walk.mode == "diff" and walk.sections and walk.sections[target.step] then
    walk.index = target.step
    show_section(walk)
  elseif walk.stops and walk.stops[target.step] then
    walk.stop_index = target.step
    show_stop(walk)
  end
end

--- Checks a tour's stops against the files and keys each stop's card by its code, so a stop seen
--- before keeps its explanation.
local function prepare_stops(walk, stops)
  local function full(path)
    return path:sub(1, 1) == "/" and path or (walk.root .. "/" .. path)
  end
  local checked = tour.validate(stops or {}, function(path) return vim.fn.filereadable(full(path)) == 1 end,
    function(path) return #vim.fn.readfile(full(path)) end)
  for _, stop in ipairs(checked) do
    local lines = vim.fn.readfile(full(stop.path))
    stop.key = diff.lines_key("stop:", stop.path, vim.list_slice(lines, stop.start_line, stop.end_line))
    walk.step_places[stop.key] = { path = full(stop.path), first = stop.start_line, last = stop.end_line }
  end
  return checked
end

--- Starts normal mode on a tour's stops, at stop_index when given (a saved tour opened again).
local function enter_normal(walk, stops, stop_index)
  walk.stops = prepare_stops(walk, stops)
  walk.mode, walk.line, walk.line_mode = "normal", 1, false
  walk.stop_index = (stop_index and walk.stops[stop_index]) and stop_index or 1
  show_stop(walk)
end

--- The code tour before it has stops: a card asking what to walk through.
local function show_tour_start(walk)
  walk.mode, walk.line, walk.line_mode = "normal", 1, false
  close_old_side(walk)
  clear_marks()
  set_code_bar(walk, view_names.flow .. " · ask what to walk through")
  layout.show_card(walk, "tour:start", "How the code works")
  layout.add(walk, "note", "What should I walk you through? For example: how the changes on this ticket fit together. Press \\a to ask.")
end

--- Reads the helper's tour answer (a JSON array, possibly with text around it) into stops; falls
--- back to the place the person was when it cannot be read.
local function finish_tour(walk, text)
  text = text or ""
  local json = text:match("%[.*%]")
  local decoded, stops = pcall(vim.json.decode, json or "")
  local function full(path)
    return path:sub(1, 1) == "/" and path or (walk.root .. "/" .. path)
  end
  local function exists(path)
    return vim.fn.filereadable(full(path)) == 1
  end
  local function count(path)
    return #vim.fn.readfile(full(path))
  end
  local checked = decoded and type(stops) == "table" and tour.validate(stops, exists, count) or {}
  if #checked == 0 and not walk.tour_fallback then
    layout.add(walk, "note", "Could not plan a tour for that. Try asking another way.")
    return
  end
  local planned = #checked > 0
  enter_normal(walk, planned and checked or { walk.tour_fallback })
  if planned then
    notify(string.format("A tour of %d stops.", #checked))
  else
    layout.add(walk, "note", "Could not plan a tour; showing this place. Ask what to walk through.")
  end
end

--- Asks the helper for a tour; its answer is read as stops instead of shown.
local function request_tour(walk, request, fallback)
  walk.tour_fallback = fallback
  if not ask_helper(walk, "Plan a tour of how this code works: " .. request .. " Reply with only the JSON array of up to 12 stops.", "tour") then
    finish_tour(walk, "")
  end
end

local function on_text(walk, delta)
  local turn = walk.running
  if turn and turn.discard then
    return
  end
  if turn and turn.kind == "tour" then
    walk.tour_text = walk.tour_text .. delta
    return
  end
  layout.set_status(walk, nil, turn and turn.card)
  layout.stream(walk, delta, turn and turn.card)
end

--- The end of the running turn: shows an error the helper answered with, reads a tour, and sends
--- the next waiting turn.
local function on_done(walk, result)
  local turn = walk.running
  local card = turn and turn.card
  walk.running = nil
  layout.set_status(walk, nil, card)
  if turn and turn.discard then
    pump(walk)
    return
  end
  if turn and turn.stopped then
    layout.add(walk, "note", "stopped", card)
    layout.finish(walk, card)
    pump(walk)
    return
  end
  local failed = type(result) == "table" and (result.is_error == true or (result.subtype ~= nil and result.subtype ~= "success"))
  if failed then
    forget_asked(walk, turn)
    layout.add(walk, "note", "The helper could not answer: " .. tostring(result.result or result.subtype) .. ". Ask again with \\a.", card)
  end
  if turn and turn.kind == "tour" then
    finish_tour(walk, failed and "" or walk.tour_text)
  else
    layout.finish(walk, card)
  end
  if turn and turn.kind == "section" and not failed then
    layout.card(walk, card).done[turn.text] = true
  end
  save_walk(walk)
  pump(walk)
end

--- The helper stopped: what was waiting is dropped, and a tour being planned falls back.
local function on_failed(walk, message)
  local turn = walk.running
  forget_asked(walk, turn)
  for _, waiting in ipairs(walk.queue) do
    forget_asked(walk, waiting)
  end
  walk.running, walk.queue, walk.helper_failed = nil, {}, true
  if walk.session_started and not walk.init_seen then
    walk.session_started, walk.session_id = false, new_session_id()
  end
  layout.set_status(walk, nil, turn and turn.card)
  layout.add(walk, "note", message)
  save_walk(walk)
  if turn and turn.kind == "tour" then
    finish_tour(walk, "")
  end
end

--- Starts the walkthrough's helper, continuing its conversation when one was begun.
local function start_helper(walk)
  local socket = vim.v.servername
  if not socket or socket == "" then
    socket = vim.fn.serverstart()
  end
  local options = vim.tbl_extend("force", {
    claude = vim.env.TASKDECK_WALK_CLAUDE or "claude",
    taskdeck = vim.env.TASKDECK_WALK_TASKDECK or "taskdeck",
    folder = walk.folder,
    socket = socket,
    session_id = walk.session_id,
    resume = walk.session_started,
    work_folder = walk.work_folder,
  }, walk.options.helper or {})
  walk.helper_failed, walk.running, walk.queue, walk.init_seen = false, nil, {}, false
  walk.helper = helper.start(options, {
    text = function(delta) if state.current == walk then on_text(walk, delta) end end,
    tool = function(name)
      if state.current == walk and (name == "Grep" or name == "Glob") then
        layout.set_status(walk, "searching…", walk.running and walk.running.card)
      end
    end,
    done = function(result) if state.current == walk then on_done(walk, result) end end,
    session = function(id)
      if state.current == walk then
        walk.session_started, walk.init_seen = true, true
        walk.session_id = (id and id ~= "") and id or walk.session_id
      end
    end,
    failed = function(message) if state.current == walk then on_failed(walk, message) end end,
  })
end

--- The next section (or stop); in line mode, the next line, moving on at a section's end.
function M.next()
  local walk = state.current
  if not walk then return end
  if walk.mode == "diff" and walk.sections then
    local section = walk.sections[walk.index]
    if walk.line_mode and walk.line < math.max(section.new_count, 1) then
      walk.line = walk.line + 1
    elseif walk.index < #walk.sections then
      walk.index, walk.line = walk.index + 1, 1
    else
      notify("That was the last section.")
      return
    end
    show_section(walk)
  elseif walk.mode == "normal" and walk.stops and #walk.stops > 0 then
    local stop = walk.stops[walk.stop_index]
    if walk.line_mode and walk.line < stop.end_line - stop.start_line + 1 then
      walk.line = walk.line + 1
    elseif walk.stop_index < #walk.stops then
      walk.stop_index, walk.line = walk.stop_index + 1, 1
    else
      notify("That was the last stop.")
      return
    end
    show_stop(walk)
  end
end

--- The previous section (or stop); in line mode, the previous line.
function M.previous()
  local walk = state.current
  if not walk then return end
  if walk.position then
    if walk.mode == "diff" then show_section(walk, true) else show_stop(walk, true) end
    return
  end
  if walk.line_mode and walk.line > 1 then
    walk.line = walk.line - 1
  elseif walk.mode == "diff" and walk.sections and walk.index > 1 then
    walk.index, walk.line = walk.index - 1, 1
  elseif walk.mode == "normal" and walk.stops and walk.stop_index > 1 then
    walk.stop_index, walk.line = walk.stop_index - 1, 1
  else
    notify("That was the first one.")
    return
  end
  if walk.mode == "diff" then show_section(walk) else show_stop(walk) end
end

--- Line by line on or off, starting at the current section's first line.
function M.toggle_lines()
  local walk = state.current
  if not walk then return end
  walk.line_mode, walk.line = not walk.line_mode, 1
  layout.add(walk, "note", walk.line_mode and "line by line" or "section by section")
  if walk.mode == "diff" and walk.sections then
    show_section(walk, true)
  elseif walk.stops and #walk.stops > 0 then
    show_stop(walk, true)
  end
end

--- Diff or normal, keeping the place: a tour starts from the current section; diff returns to
--- the section the tour started from.
function M.toggle_mode()
  local walk = state.current
  if not walk then return end
  if walk.mode == "diff" and walk.stops and #walk.stops > 0 then
    walk.mode, walk.line, walk.line_mode = "normal", 1, false
    show_stop(walk)
  elseif walk.mode == "diff" then
    M.new_tour()
  elseif walk.sections and #walk.sections > 0 then
    walk.mode, walk.line, walk.line_mode = "diff", 1, false
    show_section(walk, true)
  else
    notify("Pick a range to compare.")
    pick(walk.options)
  end
end

--- Plans a new tour of how the code works, starting from where the person is; the old tour's
--- explanations stay saved for stops that come up again.
function M.new_tour()
  local walk = state.current
  if not walk then return end
  local place
  if walk.mode == "diff" and walk.sections and walk.sections[walk.index] then
    local section = walk.sections[walk.index]
    local first = math.max(section.new_start, 1)
    place = { path = section.path, start_line = first, end_line = first + math.max(section.new_count, 1) - 1, title = "here" }
  elseif walk.stops and walk.stops[walk.stop_index] then
    local stop = walk.stops[walk.stop_index]
    place = { path = stop.path, start_line = stop.start_line, end_line = stop.end_line, title = stop.title }
  end
  if not place then
    notify("Ask in the chat what to walk through.")
    return
  end
  request_tour(walk, string.format("start from %s lines %d-%d.", place.path, place.start_line, place.end_line), place)
end

--- Shows or hides the old code beside the new in the current view (\\d), keeping the place.
function M.toggle_old()
  local walk = state.current
  if not walk then return end
  local view = current_view(walk)
  view_state(walk, view).old = not old_shown(walk, view)
  if walk.mode == "diff" and walk.sections then
    show_section(walk, true)
  elseif walk.stops and #walk.stops > 0 then
    show_stop(walk, true)
  else
    notify(old_shown(walk, view) and "The old side shows once there is a tour." or "Old side off.")
  end
  save_walk(walk)
end

--- Reads a range's sections and makes it the walkthrough's range; false (after saying why)
--- when the range is missing or has no changes.
local function load_range(walk, view)
  local from = walk.info[range_starts[view]]
  if not from or from == "" then
    notify(missing_ranges[view])
    return false
  end
  local found, failure = diff.sections(walk.root, from)
  if not found then
    notify("Could not read the changes: " .. tostring(failure))
    return false
  end
  if #found == 0 then
    notify("No changes in this range")
    return false
  end
  diff.add_section_keys(walk.root, from, found)
  for _, section in ipairs(found) do
    if section.kind ~= "deleted" then
      walk.step_places[section.key] = { path = walk.root .. "/" .. section.path, first = section.new_start,
        last = section.new_start + math.max(section.new_count, 1) - 1 }
    end
  end
  walk.range_mode, walk.from, walk.sections = view, from, found
  return true
end

--- Goes to another of the four views in the same walkthrough, where the person left it.
function M.switch_view(view)
  local walk = state.current
  if not walk or view == current_view(walk) then return end
  if view == "flow" then
    if walk.stops and #walk.stops > 0 then
      enter_normal(walk, walk.stops, view_state(walk, "flow").stop_index)
    elseif walk.mode == "diff" and walk.sections and walk.sections[walk.index] then
      M.new_tour()
    else
      show_tour_start(walk)
    end
    return
  end
  if view ~= walk.range_mode and not load_range(walk, view) then
    return
  end
  local index = view_state(walk, view).index
  walk.mode, walk.line, walk.line_mode = "diff", 1, false
  walk.index = (index and walk.sections[index]) and index or 1
  show_section(walk)
end

--- The view menu's lines: the four views, ● for the one the person is in and ✓ for those
--- started, then starting the current view over. views and current describe a walkthrough not
--- yet open (from its save file).
local function menu_items(views, current, with_start_over)
  local items = {}
  for _, choice in ipairs(choices) do
    local mark = choice.mode == current and "●" or ((views and views[choice.mode]) and "✓" or " ")
    table.insert(items, { action = "view", view = choice.mode, label = mark .. " " .. choice.label })
  end
  if with_start_over then
    table.insert(items, { action = "start_over", label = "↺ Start over this view (forget its explanations)" })
  end
  return items
end

--- The view menu's lines for the open walkthrough.
function M.view_menu_items()
  local walk = state.current
  if not walk then return {} end
  return menu_items(walk.views, current_view(walk), true)
end

--- The view menu (\\m): go to another view, or start this one over.
function M.views()
  local walk = state.current
  if not walk then return end
  vim.ui.select(M.view_menu_items(), { prompt = "Walk through", format_item = function(item) return item.label end }, function(item)
    if not item then
      return
    end
    if item.action == "start_over" then
      M.start_over()
    else
      M.switch_view(item.view)
    end
  end)
end

--- Starts the current view over from the code as it is now: taskdeck's ranges are read again
--- (the agent's newest turn, say) and a changes view finds its parts again; their explanations,
--- the places reached from them and where the person was are forgotten (the code tour also
--- forgets its stops), and it begins again.
function M.start_over()
  local walk = state.current
  if not walk then return end
  local view = current_view(walk)
  local forgotten = {}
  if view == "flow" then
    for _, stop in ipairs(walk.stops or {}) do forgotten[stop.key] = true end
    forgotten["tour:start"] = true
  else
    for _, section in ipairs(walk.sections or {}) do forgotten[section.key] = true end
  end
  local fresh_info = load_info(walk.options)
  if fresh_info then
    walk.info = fresh_info
  end
  if view ~= "flow" and load_range(walk, view) then
    for _, section in ipairs(walk.sections) do forgotten[section.key] = true end
  end
  for key in pairs(forgotten) do
    local card = walk.chat.cards[key]
    if card then
      card.messages, card.asked, card.done, card.status = {}, {}, {}, nil
    end
    walk.places[key] = nil
  end
  walk.queue = vim.tbl_filter(function(turn) return not forgotten[turn.card] end, walk.queue)
  if walk.running and forgotten[walk.running.card] and walk.helper and walk.helper.alive() then
    walk.running.discard = true
    walk.helper.interrupt()
  end
  local old = walk.views[view] and walk.views[view].old
  walk.views[view] = old ~= nil and { old = old } or nil
  walk.line, walk.line_mode = 1, false
  if view == "flow" then
    walk.stops, walk.saved_tour, walk.stop_index = {}, nil, 1
    show_tour_start(walk)
  else
    walk.index = 1
    show_section(walk)
  end
  save_walk(walk)
  notify("Started " .. view_names[view] .. " over.")
end

--- The chat beside the code, or floating at the right edge.
function M.toggle_float()
  local walk = state.current
  if not walk then return end
  walk.layout, walk.hidden = walk.layout == "float" and "side" or "float", false
  layout.show(walk)
  set_code_bar(walk)
  save_settings(walk)
end

--- Hides the chat, or shows it again; the conversation and the helper carry on.
function M.toggle_hidden()
  local walk = state.current
  if not walk then return end
  walk.hidden = not walk.hidden
  layout.show(walk)
  set_code_bar(walk)
  save_settings(walk)
end

--- Explains the shown part again from scratch: its card and the places reached from it are
--- cleared, and an answer still being written for it is dropped.
function M.redo()
  local walk = state.current
  if not walk then return end
  local key = walk.chat.current
  if not key or key == "tour:start" then
    notify("Nothing to explain again here.")
    return
  end
  local card = layout.card(walk, key)
  card.messages, card.asked, card.done, card.status = {}, {}, {}, nil
  walk.places[key] = nil
  walk.queue = vim.tbl_filter(function(turn) return turn.card ~= key end, walk.queue)
  if walk.running and walk.running.card == key and walk.helper and walk.helper.alive() then
    walk.running.discard = true
    walk.helper.interrupt()
  end
  if walk.mode == "diff" and walk.sections then show_section(walk) else show_stop(walk) end
  save_walk(walk)
end

--- Stops the helper's answer where it is; the conversation carries on.
function M.stop_answer()
  local walk = state.current
  if not walk then return end
  if not walk.running or not walk.helper or not walk.helper.alive() then
    notify("The helper is not answering.")
    return
  end
  walk.running.stopped = true
  walk.helper.interrupt()
  layout.set_status(walk, "stopping…", walk.running.card)
end

--- Goes where the dot at line and byte of the steps leads, then puts the cursor back in the code.
function M.navigator_click(line, column)
  local walk = state.current
  if not walk then return end
  for _, entry in ipairs(walk.chat.navigator_targets or {}) do
    if entry.line == line and column >= entry.first and column <= entry.last then
      go_to(walk, entry.target)
      break
    end
  end
  if vim.api.nvim_win_is_valid(walk.windows.after) then
    vim.api.nvim_set_current_win(walk.windows.after)
  end
end

--- Back to where the person was before the helper (or a jump) took them somewhere else.
function M.back()
  local walk = state.current
  if not walk then return end
  local place = table.remove(walk.back_stack)
  if not place then
    notify("Nowhere to go back to.")
    return
  end
  if place.mode == "diff" and walk.sections then
    walk.mode, walk.index = "diff", place.index
    show_section(walk, true)
  elseif place.mode == "normal" and walk.stops and #walk.stops > 0 then
    walk.mode, walk.stop_index = "normal", place.stop_index
    show_stop(walk, true)
  end
end

--- Focuses the chat's input (showing the chat first), or starts a helper that stopped.
function M.ask()
  local walk = state.current
  if not walk then return end
  if walk.helper_failed then
    layout.add(walk, "note", "starting the helper again…")
    start_helper(walk)
  end
  if walk.hidden then
    walk.hidden = false
    layout.show(walk)
  end
  vim.api.nvim_set_current_win(walk.chat.windows.input)
  vim.cmd("startinsert!")
end

--- Sends what is typed in the chat's input, naming where the person is.
local function send_input(walk)
  local text = vim.trim(table.concat(vim.api.nvim_buf_get_lines(walk.chat.input, 0, -1, false), " "))
  vim.api.nvim_buf_set_lines(walk.chat.input, 0, -1, false, { "" })
  M.ask_question(text)
end

--- Asks the helper a question about the shown part of the code; the question and its answer
--- stay on that part's card.
function M.ask_question(text)
  local walk = state.current
  if not walk or text == "" then
    return
  end
  layout.add(walk, "you", text)
  save_walk(walk)
  if walk.mode == "normal" and (not walk.stops or #walk.stops == 0) then
    request_tour(walk, text, nil)
    return
  end
  local place
  if walk.mode == "diff" and walk.sections then
    local section = walk.sections[walk.index]
    place = string.format("Now at section %d of %d: %s, new lines %d-%d.", walk.index, #walk.sections, section.path,
      section.new_start, section.new_start + math.max(section.new_count, 1) - 1)
  elseif walk.stops and walk.stops[walk.stop_index] then
    local stop = walk.stops[walk.stop_index]
    place = string.format("Now at stop %d of %d: %s lines %d-%d.", walk.stop_index, #walk.stops, stop.path, stop.start_line, stop.end_line)
  end
  ask_helper(walk, (place and (place .. "\n") or "") .. text)
end

local walk_keys = {
  ["<Tab>"] = M.next,
  ["<S-Tab>"] = M.previous,
  ["\\l"] = M.toggle_lines,
  ["\\a"] = M.ask,
  ["\\b"] = M.back,
  ["\\s"] = M.stop_answer,
  ["\\r"] = M.redo,
  ["\\t"] = M.new_tour,
  ["\\m"] = M.views,
  ["\\d"] = M.toggle_old,
  ["\\f"] = M.toggle_float,
  ["\\h"] = M.toggle_hidden,
  ["\\q"] = function() M.close() end,
}

--- Turns the walkthrough's keys on, saving whatever they did before.
local function set_keys(walk)
  if walk.saved_keys then
    return
  end
  walk.saved_keys = {}
  for key, action in pairs(walk_keys) do
    walk.saved_keys[key] = vim.fn.maparg(key, "n", false, true)
    vim.keymap.set("n", key, action, { desc = "taskdeck walk" })
  end
end

--- Gives the keys back what they did before the walkthrough.
local function restore_keys(walk)
  if not walk.saved_keys then
    return
  end
  for key, saved in pairs(walk.saved_keys) do
    pcall(vim.keymap.del, "n", key)
    if type(saved) == "table" and not vim.tbl_isempty(saved) then
      pcall(vim.fn.mapset, "n", false, saved)
    end
  end
  walk.saved_keys = nil
end

--- Opens the walkthrough tab: the code windows, the chat, the keys and the helper.
local function start_view(walk, mode)
  local settings = read_settings()
  walk.layout = settings.layout == "float" and "float" or "side"
  walk.hidden = settings.hidden == true
  vim.cmd("tabnew")
  vim.bo.bufhidden = "wipe"
  if walk.launched_alone then
    vim.cmd("silent! tabonly")
  end
  walk.tabpage = vim.api.nvim_get_current_tabpage()
  walk.windows = { after = vim.api.nvim_get_current_win() }
  walk.buffers = {}
  layout.create(walk)
  layout.restore_cards(walk, walk.saved_cards)
  state.current = walk
  walk.remember_place = function()
    return { mode = walk.mode, index = walk.index, stop_index = walk.stop_index }
  end
  walk.leave_diff = function() close_old_side(walk) end
  walk.navigator_options = function() return navigator_options(walk) end
  walk.is_own_place = function(path, first, last) return is_own_place(walk, walk.chat.current, path, first, last) end
  walk.record_place = function(path, first, last, note) record_place(walk, path, first, last, note) end
  walk.navigate_at = M.navigator_click
  if mode == "diff" and old_shown(walk, walk.range_mode) then
    ensure_before_window(walk)
  end
  layout.show(walk)
  local chat_input = walk.chat.input
  vim.keymap.set({ "i", "n" }, "<CR>", function() send_input(walk) end, { buffer = chat_input })
  vim.keymap.set("i", "<Esc>", function()
    vim.cmd("stopinsert")
    if vim.api.nvim_win_is_valid(walk.windows.after) then
      vim.api.nvim_set_current_win(walk.windows.after)
    end
  end, { buffer = chat_input })
  walk.group = vim.api.nvim_create_augroup("TaskdeckWalk" .. walk.id, { clear = true })
  vim.api.nvim_create_autocmd("TabEnter", { group = walk.group, callback = function()
    if vim.api.nvim_get_current_tabpage() == walk.tabpage then set_keys(walk) end
  end })
  vim.api.nvim_create_autocmd("TabLeave", { group = walk.group, callback = function()
    if vim.api.nvim_get_current_tabpage() == walk.tabpage then restore_keys(walk) end
  end })
  set_keys(walk)
  start_helper(walk)
  if mode == "diff" then
    local index = (walk.views[walk.range_mode] or {}).index
    walk.mode, walk.line, walk.line_mode = "diff", 1, false
    walk.index = (index and walk.sections[index]) and index or 1
    show_section(walk)
  else
    walk.stops, walk.stop_index = {}, 1
    show_tour_start(walk)
  end
end

--- Offers the four views, ✓ marking those started before (views, from the save file).
pick = function(options, views)
  vim.ui.select(menu_items(views, nil, false), { prompt = "Walk through", format_item = function(item) return item.label end }, function(item)
    if item then
      M.open(item.view, options)
    end
  end)
end

--- Opens a walkthrough: mode is last, ticket, commit or flow; anything else shows the picker.
--- options.info and options.helper stand in for taskdeck and the helper's settings (tests).
function M.open(mode, options)
  options = options or {}
  mode = vim.trim(mode or "")
  if state.current then
    close_view(state.current)
  end
  local info, problem = load_info(options)
  if not info then
    notify("Could not start the walkthrough: " .. tostring(problem))
    return
  end
  local root = diff.root(info.folder)
  local save_file = info.saveFile or (vim.fn.stdpath("state") .. "/taskdeck-walk/saved/" .. vim.fn.sha256(root):sub(1, 16) .. ".json")
  local saved_walk = saved.read(save_file)
  local saved_views = saved_walk and type(saved_walk.views) == "table" and saved_walk.views or {}
  if not vim.tbl_contains({ "last", "ticket", "commit", "flow" }, mode) then
    pick(options, saved_views)
    return
  end
  walk_counter = walk_counter + 1
  local walk = { id = walk_counter, info = info, folder = root, root = root, back_stack = {},
    options = options, session_id = new_session_id(), queue = {}, tour_text = "", places = {}, step_places = {}, range_mode = mode,
    launched_alone = vim.env.TASKDECK_WALK_LAUNCHED == "1", save_file = save_file, views = vim.deepcopy(saved_views) }
  if saved_walk then
    walk.session_id, walk.session_started = saved_walk.session_id or walk.session_id, saved_walk.session_started == true
    walk.work_folder, walk.places, walk.saved_cards = saved_walk.work_folder, saved_walk.places or {}, saved_walk.cards
    walk.saved_tour = saved_walk.tour
  end
  walk.work_folder = walk.work_folder or (vim.fn.stdpath("state") .. "/taskdeck-walk/" .. walk.session_id)
  if mode == "flow" then
    start_view(walk, "normal")
    if walk.saved_tour and #walk.saved_tour > 0 then
      enter_normal(walk, walk.saved_tour, (walk.views.flow or {}).stop_index)
    end
    return
  end
  if not load_range(walk, mode) then
    pick(options, saved_views)
    return
  end
  walk.stops, walk.stop_index = prepare_stops(walk, walk.saved_tour), 1
  start_view(walk, "diff")
end

--- Closes the walkthrough: stops the helper, takes its keys and highlights away, and closes its
--- tab. Files are left as they are. When taskdeck opened Neovim only for this, Neovim quits. A
--- walkthrough that never finished opening is closed as far as it got.
close_view = function(walk)
  if walk.chat then
    save_walk(walk)
  end
  if state.current == walk then
    state.current = nil
  end
  if walk.helper then
    walk.helper.stop()
  end
  if walk.layout then
    save_settings(walk)
  end
  restore_keys(walk)
  if walk.group then
    pcall(vim.api.nvim_del_augroup_by_id, walk.group)
  end
  tools.clear()
  clear_marks()
  if walk.windows then
    set_diff(walk, false)
  end
  if walk.chat then
    layout.close_windows(walk)
  end
  if walk.tabpage and vim.api.nvim_tabpage_is_valid(walk.tabpage) and #vim.api.nvim_list_tabpages() > 1 then
    vim.api.nvim_set_current_tabpage(walk.tabpage)
    vim.cmd("tabclose")
  end
  for _, buffer in ipairs(walk.chat and { walk.chat.conversation, walk.chat.input } or {}) do
    pcall(vim.api.nvim_buf_delete, buffer, { force = true })
  end
end

--- Closes the open walkthrough (\\q): when taskdeck opened Neovim only for it, Neovim quits too.
function M.close()
  local walk = state.current
  if not walk then
    return
  end
  close_view(walk)
  if walk.launched_alone then
    M.quit_neovim()
  end
end

--- Quits a Neovim that taskdeck opened only for a walkthrough, asking about unsaved files.
function M.quit_neovim()
  vim.cmd("confirm qall")
end

--- Clicks on the chat's button bar: previous, next, float or side, diff or normal, hide.
_G.taskdeck_walk_click = function(button)
  local actions = { M.previous, M.next, M.toggle_float, M.views, M.toggle_hidden, M.toggle_lines, M.back, M.stop_answer,
    M.toggle_hidden, M.redo, M.toggle_old }
  local action = actions[button]
  if action then
    vim.schedule(action)
  end
end

vim.api.nvim_set_hl(0, "TaskdeckWalkSection", { default = true, link = "DiagnosticInfo" })

return M
