-- Git for the walkthrough: the sections of a range and the "before" side of a file.
local sections = require("taskdeck-walk.sections")

local M = {}

--- Hunks closer than this many lines are one section.
M.merge_distance = 8

--- Runs git in folder (with extra environment when given) and returns its output, or nil and
--- the error.
function M.git(folder, arguments, environment)
  local result = vim.system(vim.list_extend({ "git", "-C", folder }, arguments), { text = true, env = environment }):wait()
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

--- A tree of the folder as it is now, untracked files included and ignored ones left out, made
--- through a copy of the index so the person's index is not touched.
function M.current_tree(root)
  local index = vim.fn.tempname()
  local real_index = vim.trim(M.git(root, { "rev-parse", "--git-path", "index" }) or "")
  if real_index ~= "" and real_index:sub(1, 1) ~= "/" then
    real_index = root .. "/" .. real_index
  end
  local environment = { GIT_INDEX_FILE = index }
  if real_index == "" or not vim.uv.fs_copyfile(real_index, index) then
    M.git(root, { "read-tree", "HEAD" }, environment)
  end
  local added, problem = M.git(root, { "add", "-A", "--", ":/" }, environment)
  local tree = added and M.git(root, { "write-tree" }, environment)
  os.remove(index)
  if not tree then
    return nil, problem or "could not read the folder"
  end
  return vim.trim(tree)
end

--- The sections from commit `from` to the folder as it is now, new and untracked files included.
function M.sections(root, from)
  local now, problem = M.current_tree(root)
  if not now then
    return nil, problem
  end
  local diff_text, failure = M.git(root, { "-c", "core.quotePath=false", "diff", "-U0", "--no-color", "--no-ext-diff",
    "--no-textconv", "--src-prefix=a/", "--dst-prefix=b/", from, now })
  if not diff_text then
    return nil, failure
  end
  return sections.from_diff(diff_text, M.merge_distance)
end

--- A key for a part of the code made from its path and lines: the same code gets the same key,
--- so its saved explanation is used again, and changed code gets a new one.
function M.lines_key(prefix, path, lines)
  return prefix .. vim.fn.sha256(path .. "\0" .. table.concat(lines, "\n")):sub(1, 16)
end

--- Lines first to last of a list.
local function slice(lines, first, last)
  local part = {}
  for index = first, last do
    table.insert(part, lines[index] or "")
  end
  return part
end

--- Gives each section a key from its old and new lines (section.key).
function M.add_section_keys(root, from, found)
  local before_files, after_files = {}, {}
  for _, section in ipairs(found) do
    before_files[section.path] = before_files[section.path] or M.before_lines(root, from, section.path)
    local full = root .. "/" .. section.path
    after_files[section.path] = after_files[section.path] or (vim.fn.filereadable(full) == 1 and vim.fn.readfile(full) or {})
    local old = slice(before_files[section.path], section.old_start, section.old_start + section.old_count - 1)
    local new = slice(after_files[section.path], section.new_start, section.new_start + section.new_count - 1)
    section.key = M.lines_key("section:", section.path, vim.list_extend(vim.list_extend(old, { "\0" }), new))
  end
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
