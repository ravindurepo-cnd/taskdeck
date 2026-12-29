local tour = require("taskdeck-walk.tour")

local files = { ["a.go"] = 50, ["b.go"] = 10 }
local function exists(path) return files[path] ~= nil end
local function count(path) return files[path] or 0 end

return {
  ["tour drops missing files and lines out of range"] = function()
    local stops = tour.validate({
      { path = "a.go", start_line = 3, end_line = 9, title = "entry" },
      { path = "missing.go", start_line = 1, end_line = 2, title = "gone" },
      { file = "b.go", start = 8, ["end"] = 40, title = "clamped" },
      { path = "b.go", start_line = 30, title = "past the end" },
    }, exists, count)
    assert(#stops == 2, vim.inspect(stops))
    assert(stops[1].path == "a.go" and stops[1].start_line == 3 and stops[1].end_line == 9 and stops[1].title == "entry")
    assert(stops[2].path == "b.go" and stops[2].start_line == 8 and stops[2].end_line == 10, vim.inspect(stops[2]))
  end,
  ["tour keeps at most 12 stops"] = function()
    local many = {}
    for line = 1, 20 do
      table.insert(many, { path = "a.go", start_line = line, end_line = line, title = "stop " .. line })
    end
    assert(#tour.validate(many, exists, count) == 12)
  end,
}
