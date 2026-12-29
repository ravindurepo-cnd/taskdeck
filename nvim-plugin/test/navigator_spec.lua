local navigator = require("taskdeck-walk.navigator")

local function target_at(built, wanted)
  for _, entry in ipairs(built.targets) do
    if vim.deep_equal(entry.target, wanted) then
      return entry
    end
  end
end

return {
  ["the steps row shows a dot per step, where you are, and the count"] = function()
    local built = navigator.build({ steps = 5, step = 3, explained = { [1] = true, [2] = true, [3] = true }, branches = {}, width = 60 })
    assert(built.lines[1] == " ●─●─◉─○─○  3 of 5", built.lines[1])
    assert(#built.targets == 5, #built.targets)
    local third = target_at(built, { step = 3 })
    assert(third.line == 1 and built.lines[1]:sub(third.first, third.last) == "◉", vim.inspect(third))
  end,
  ["a place goes right below its step and the next one further down"] = function()
    local built = navigator.build({ steps = 5, step = 5, on_place = true, explained = {}, width = 60,
      columns = { [5] = { labels = { "b.go:3", "c.go:9" }, current = 2 } } })
    assert(built.lines[1] == " ○─○─○─○─◎  5 of 5", built.lines[1])
    assert(built.lines[2] == "         ●  b.go:3", built.lines[2])
    assert(built.lines[3] == "         ◉  c.go:9", built.lines[3])
    local second = target_at(built, { column = 5, place = 2 })
    assert(second.line == 3 and built.lines[3]:sub(second.first, second.last) == "◉", vim.inspect(second))
    assert(target_at(built, { column = 5, place = 1 }).line == 2, "the first place is not on the second row")
  end,
  ["places from different steps share rows"] = function()
    local built = navigator.build({ steps = 5, step = 4, explained = {}, width = 60,
      columns = { [2] = { labels = { "x.go:1" } }, [4] = { labels = { "y.go:2", "z.go:3" } } } })
    assert(built.lines[2] == "   ●   ●  y.go:2", built.lines[2])
    assert(built.lines[3] == "       ●  z.go:3", built.lines[3])
    assert(#built.lines == 3, vim.inspect(built.lines))
    assert(target_at(built, { column = 2, place = 1 }).line == 2)
  end,
  ["many steps show a window around where you are"] = function()
    local built = navigator.build({ steps = 60, step = 30, explained = {}, branches = {}, width = 30 })
    local line = built.lines[1]
    assert(vim.fn.strdisplaywidth(line) <= 30, line)
    assert(line:find("…", 1, true) and line:find("30 of 60", 1, true), line)
    local current = target_at(built, { step = 30 })
    assert(current and line:sub(current.first, current.last) == "◉", line)
  end,
  ["with no steps the row says what to do"] = function()
    local built = navigator.build({ steps = 0, branches = {}, width = 40, empty_text = "Ask what to walk through" })
    assert(built.lines[1] == " Ask what to walk through" and #built.targets == 0, vim.inspect(built))
  end,
}
