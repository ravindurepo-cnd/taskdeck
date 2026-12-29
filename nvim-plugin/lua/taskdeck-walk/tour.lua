-- Normal-mode tours planned by the helper, checked before the walkthrough steps through them.
local M = {}

local most_stops = 12

--- Keeps the stops whose file exists and whose first line is in the file, with the last line
--- clamped to the file; at most 12. Accepts path or file, start_line or start, end_line or end.
function M.validate(stops, file_exists, line_count)
  local kept = {}
  for _, stop in ipairs(stops or {}) do
    local path = stop.path or stop.file
    local first = tonumber(stop.start_line or stop.start)
    local last = tonumber(stop.end_line or stop["end"]) or first
    if type(path) == "string" and first and file_exists(path) then
      local lines = line_count(path)
      if first >= 1 and first <= lines then
        table.insert(kept, { path = path, start_line = first, end_line = math.max(first, math.min(last, lines)),
          title = tostring(stop.title or "") })
      end
    end
    if #kept == most_stops then
      break
    end
  end
  return kept
end

return M
