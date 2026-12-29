-- The steps row and branch rows at the top of the chat: a dot per step, and under a step a row
-- of dots for the places the helper jumped to from there, like branches in a git graph.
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

--- The rows for options {steps, step, on_place, explained (set of steps), branches ({parent,
--- places (labels), current}), width, empty_text}. Returns lines, highlights ({line from 0, first
--- byte from 0, end byte, group}) and targets ({line, first byte, last byte, target}), where a
--- target is {step = n} or {branch = n, place = n}.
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
  local steps_row = new_line()
  steps_row.add(" ")
  if (options.steps or 0) == 0 then
    steps_row.add(options.empty_text or "", "TaskdeckWalkCount")
    finish(steps_row)
    return result
  end
  local step = math.max(1, math.min(options.step or 1, options.steps))
  local label = string.format("  %d of %d", step, options.steps)
  local first, last = visible_steps(options.steps, step, options.width or 60, label)
  local columns = {}
  if first > 1 then
    steps_row.add("…", "TaskdeckWalkLine")
  end
  for index = first, last do
    columns[index] = steps_row.column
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
  finish(steps_row)
  for branch_number, branch in ipairs(options.branches or {}) do
    local row = new_line()
    row.add(string.rep(" ", columns[branch.parent] or 1))
    row.add("╰", "TaskdeckWalkLine")
    for place_number in ipairs(branch.places) do
      row.add("─", "TaskdeckWalkLine")
      local current = branch.current == place_number
      row.add(current and "◉" or "●", current and "TaskdeckWalkCurrent" or "TaskdeckWalkBranch",
        { branch = branch.number or branch_number, place = place_number })
    end
    row.add("  " .. (branch.places[branch.current or #branch.places] or ""), "TaskdeckWalkCount")
    finish(row)
  end
  return result
end

return M
