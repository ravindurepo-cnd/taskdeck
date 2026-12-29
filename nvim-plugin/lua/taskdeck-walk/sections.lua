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

--- Undoes git's C-style quoting of a path ("a/it\"s.go", octal bytes for other characters).
local function unquote(text)
  if text:sub(1, 1) ~= '"' or text:sub(-1) ~= '"' then
    return text
  end
  local escapes = { n = "\n", t = "\t", ['"'] = '"', ["\\"] = "\\", a = "\a", b = "\b", f = "\f", r = "\r", v = "\v" }
  local inner, output, index = text:sub(2, -2), {}, 1
  while index <= #inner do
    local character = inner:sub(index, index)
    if character == "\\" then
      local octal = inner:match("^%d%d%d", index + 1)
      if octal then
        table.insert(output, string.char(tonumber(octal, 8)))
        index = index + 4
      else
        local escaped = inner:sub(index + 1, index + 1)
        table.insert(output, escapes[escaped] or escaped)
        index = index + 2
      end
    else
      table.insert(output, character)
      index = index + 1
    end
  end
  return table.concat(output)
end

--- The path on a "--- a/x" or "+++ b/x" line, without git's trailing tab or quoting; nil for
--- /dev/null.
local function marker_path(line)
  local value = line:sub(5):gsub("\t$", "")
  if value == "/dev/null" then
    return nil
  end
  return (unquote(value):gsub("^[ab]/", ""))
end

--- The path in a "diff --git a/x b/x" line: the second half when unquoted (both halves are the
--- same file), the second quoted name otherwise.
local function header_path(line)
  local rest = line:sub(12)
  if rest:find('"', 1, true) then
    local second = rest:match('^"[^"\\]*[^"]-" (.+)$') or rest:match('^%S+ (.+)$')
    if second then
      local quoted = second:match('^".*"$')
      return (unquote(quoted or second):gsub("^b/", ""))
    end
    return nil
  end
  local length = (#rest - 5) / 2
  if length >= 1 and length == math.floor(length) then
    return rest:sub(length + 6)
  end
  return nil
end

--- The sections of a `git diff -U0` text (made with a/ and b/ prefixes), files in diff order
--- with test files last. Added and deleted files are one section each.
function M.from_diff(diff_text, merge_distance)
  local files = {}
  local current
  for line in (diff_text .. "\n"):gmatch("(.-)\n") do
    if line:match("^diff %-%-git ") then
      current = { path = header_path(line), kind = "change", hunks = {} }
      table.insert(files, current)
    elseif current then
      if line:match("^new file mode") then
        current.kind = "added"
      elseif line:match("^deleted file mode") then
        current.kind = "deleted"
      elseif line:match("^%+%+%+ ") then
        current.path = marker_path(line) or current.path
      elseif line:match("^%-%-%- ") then
        if current.kind == "deleted" then
          current.path = marker_path(line) or current.path
        end
      else
        local hunk = read_hunk(line)
        if hunk then
          table.insert(current.hunks, hunk)
        end
      end
    end
  end
  local code, tests = {}, {}
  for _, file in ipairs(vim.tbl_filter(function(file) return file.path ~= nil end, files)) do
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
