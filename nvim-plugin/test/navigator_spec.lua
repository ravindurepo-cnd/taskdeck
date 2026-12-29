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
  ["a branch row starts under the step it came from"] = function()
    local built = navigator.build({ steps = 5, step = 3, on_place = true, explained = {}, width = 60,
      branches = { { parent = 3, places = { "b.go:3", "c.go:9" }, current = 2 } } })
    assert(built.lines[1] == " ○─○─◎─○─○  3 of 5", built.lines[1])
    assert(built.lines[2] == "     ╰─●─◉  c.go:9", built.lines[2])
    local second = target_at(built, { branch = 1, place = 2 })
    assert(second.line == 2 and built.lines[2]:sub(second.first, second.last) == "◉", vim.inspect(second))
    assert(target_at(built, { branch = 1, place = 1 }), "the first place has no target")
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
