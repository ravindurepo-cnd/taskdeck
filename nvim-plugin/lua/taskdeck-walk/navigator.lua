-- The steps at the top of the chat: a row with a dot per step, and under each step a column of
-- dots for the places the helper jumped to from there, one row further down for each.
local M = {}

--- Builds a line piece by piece, tracking byte ranges (for clicks and colours) and display
--- columns (for lining branch rows up under their step).
local function new_line()
  local line = { text = "", column = 0, highlights = {}, targets = {} }
  function line.add(piece, group, target)
    local first = #line.text + 1
    line.text = line.text .. piece
    if group then
      table.insert(line.highlights, { first - 1, #line.text, group })
    end
    if target then
      table.insert(line.targets, { first = first, last = #line.text, target = target })
    end
    line.column = line.column + vim.fn.strdisplaywidth(piece)
  end
  return line
end

--- The first and last step shown when not all fit in width: a window around step.
local function visible_steps(steps, step, width, label)
  local room = width - 1 - vim.fn.strdisplaywidth(label) - 2
  local most = math.max(1, math.floor((room + 1) / 2))
  if steps <= most then
    return 1, steps
  end
  local first = math.max(1, step - math.floor(most / 2))
  local last = math.min(steps, first + most - 1)
  return math.max(1, last - most + 1), last
end

--- The rows for options {steps, step, on_place, explained (set of steps), columns ([step] =
--- {labels, current}), width, empty_text, most_rows}. Returns lines, highlights ({line from 0,
--- first byte from 0, end byte, group}) and targets ({line, first byte, last byte, target}), where
--- a target is {step = n} or {column = n, place = n}. With no steps, column 0 sits at the left.
function M.build(options)
  local result = { lines = {}, highlights = {}, targets = {} }
  local function finish(line)
    table.insert(result.lines, line.text)
    local number = #result.lines
    for _, highlight in ipairs(line.highlights) do
      table.insert(result.highlights, { number - 1, highlight[1], highlight[2], highlight[3] })
    end
    for _, entry in ipairs(line.targets) do
      table.insert(result.targets, { line = number, first = entry.first, last = entry.last, target = entry.target })
    end
  end
  local positions, order = {}, {}
  local steps_row = new_line()
  steps_row.add(" ")
  local step = options.step or 0
  if (options.steps or 0) == 0 then
    steps_row.add(options.empty_text or "", "TaskdeckWalkCount")
    positions[0], order = 1, { 0 }
  else
    step = math.max(1, math.min(step, options.steps))
    local label = string.format("  %d of %d", step, options.steps)
    local first, last = visible_steps(options.steps, step, options.width or 60, label)
    if first > 1 then
      steps_row.add("…", "TaskdeckWalkLine")
    end
    for index = first, last do
      positions[index] = steps_row.column
      table.insert(order, index)
      local dot, group = "○", "TaskdeckWalkTodo"
      if index == step then
        dot, group = options.on_place and "◎" or "◉", "TaskdeckWalkCurrent"
      elseif (options.explained or {})[index] then
        dot, group = "●", "TaskdeckWalkDone"
      end
      steps_row.add(dot, group, { step = index })
      if index < last then
        steps_row.add("─", "TaskdeckWalkLine")
      end
    end
    if last < options.steps then
      steps_row.add("…", "TaskdeckWalkLine")
    end
    steps_row.add(label, "TaskdeckWalkCount")
  end
  finish(steps_row)
  local most_rows = options.most_rows or 6
  local columns = options.columns or {}
  local depth = 0
  for _, index in ipairs(order) do
    depth = math.max(depth, math.min(#((columns[index] or {}).labels or {}), most_rows))
  end
  for row_number = 1, depth do
    local row = new_line()
    local label
    for _, index in ipairs(order) do
      local column = columns[index]
      local labels = column and column.labels or {}
      local skipped = math.max(0, #labels - most_rows)
      local place = skipped + row_number
      if labels[place] then
        row.add(string.rep(" ", math.max(0, positions[index] - row.column)))
        local current = column.current == place
        row.add(current and "◉" or "●", current and "TaskdeckWalkCurrent" or "TaskdeckWalkBranch", { column = index, place = place })
        if index == step then
          label = labels[place]
        end
      end
    end
    if label then
      row.add("  " .. label, "TaskdeckWalkCount")
    end
    finish(row)
  end
  return result
end

return M
