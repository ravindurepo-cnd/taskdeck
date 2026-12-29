-- Git for the walkthrough: the sections of a range and the "before" side of a file.
local sections = require("taskdeck-walk.sections")

local M = {}

--- Hunks closer than this many lines are one section.
M.merge_distance = 8

--- Runs git in folder and returns its output, or nil and the error.
function M.git(folder, arguments)
  local result = vim.system(vim.list_extend({ "git", "-C", folder }, arguments), { text = true }):wait()
  if result.code ~= 0 then
    return nil, vim.trim(result.stderr or "")
  end
  return result.stdout or ""
end

--- The repository's top folder, which git's paths are relative to.
function M.root(folder)
  local output = M.git(folder, { "rev-parse", "--show-toplevel" })
  return output and vim.trim(output) or folder
end

--- The sections from commit `from` to the files as they are now, untracked files included as
--- new files.
function M.sections(root, from)
  local diff_text, problem = M.git(root, { "diff", "-U0", "--no-color", "--no-ext-diff", from })
  if not diff_text then
    return nil, problem
  end
  local found = sections.from_diff(diff_text, M.merge_distance)
  local untracked = M.git(root, { "ls-files", "--others", "--exclude-standard" }) or ""
  for path in untracked:gmatch("[^\n]+") do
    local lines = vim.fn.filereadable(root .. "/" .. path) == 1 and #vim.fn.readfile(root .. "/" .. path) or 0
    table.insert(found, { path = path, kind = "added", old_start = 0, old_count = 0, new_start = 1, new_count = lines })
  end
  return found
end

--- The file's lines at commit `from`; empty when it did not exist there.
function M.before_lines(root, from, path)
  local output = M.git(root, { "show", from .. ":" .. path })
  if not output then
    return {}
  end
  local lines = vim.split(output, "\n", { plain = true })
  if lines[#lines] == "" then
    table.remove(lines)
  end
  return lines
end

return M
