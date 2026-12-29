-- Sections of a walkthrough's diff: each changed part of a file, nearby changes merged.
local M = {}

local test_patterns = { "_test%.", "%.test%.", "/tests?/", "^tests?/" }

--- Whether a path belongs to tests, which a walkthrough shows after the code they test.
local function is_test_file(path)
  for _, pattern in ipairs(test_patterns) do
    if path:find(pattern) then
      return true
    end
  end
  return false
end

--- Reads one "@@ -a,b +c,d @@" line; a missing count is one line.
local function read_hunk(line)
  local old_start, old_count, new_start, new_count = line:match("^@@ %-(%d+),?(%d*) %+(%d+),?(%d*) @@")
  if not old_start then
    return nil
  end
  return {
    old_start = tonumber(old_start),
    old_count = old_count == "" and 1 or tonumber(old_count),
    new_start = tonumber(new_start),
    new_count = new_count == "" and 1 or tonumber(new_count),
  }
end

--- Joins hunks of one file into sections when the gap between them is under merge_distance lines.
local function merge_hunks(path, hunks, merge_distance)
  local merged = {}
  for _, hunk in ipairs(hunks) do
    local previous = merged[#merged]
    if previous and hunk.new_start - (previous.new_start + previous.new_count) < merge_distance then
      previous.new_count = hunk.new_start + hunk.new_count - previous.new_start
      previous.old_count = hunk.old_start + hunk.old_count - previous.old_start
    else
      table.insert(merged, { path = path, kind = "change", old_start = hunk.old_start, old_count = hunk.old_count,
        new_start = hunk.new_start, new_count = hunk.new_count })
    end
  end
  return merged
end

--- The sections of a `git diff -U0` text, files in diff order with test files last. Added and
--- deleted files are one section each.
function M.from_diff(diff_text, merge_distance)
  local files = {}
  local current
  for line in (diff_text .. "\n"):gmatch("(.-)\n") do
    if line:match("^diff %-%-git ") then
      current = { path = line:match(" b/(.*)$"), kind = "change", hunks = {} }
      table.insert(files, current)
    elseif current then
      if line:match("^new file mode") then
        current.kind = "added"
      elseif line:match("^deleted file mode") then
        current.kind = "deleted"
      elseif line:match("^%+%+%+ b/") then
        current.path = line:sub(7)
      elseif line:match("^%-%-%- a/") and current.kind == "deleted" then
        current.path = line:sub(7)
      else
        local hunk = read_hunk(line)
        if hunk then
          table.insert(current.hunks, hunk)
        end
      end
    end
  end
  local code, tests = {}, {}
  for _, file in ipairs(files) do
    local found
    if file.kind == "added" then
      local hunk = file.hunks[1] or { new_count = 0 }
      found = { { path = file.path, kind = "added", old_start = 0, old_count = 0, new_start = 1, new_count = hunk.new_count } }
    elseif file.kind == "deleted" then
      local hunk = file.hunks[1] or { old_count = 0 }
      found = { { path = file.path, kind = "deleted", old_start = 1, old_count = hunk.old_count, new_start = 0, new_count = 0 } }
    else
      found = merge_hunks(file.path, file.hunks, merge_distance)
    end
    vim.list_extend(is_test_file(file.path) and tests or code, found)
  end
  return vim.list_extend(code, tests)
end

return M
