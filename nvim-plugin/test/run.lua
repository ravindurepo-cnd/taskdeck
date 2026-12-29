-- Runs every test/*_spec.lua with `nvim --clean -l nvim-plugin/test/run.lua [filter]`. Each spec
-- returns a table of test names to functions; a test fails when it raises an error.
local script_folder = vim.fs.dirname(vim.fn.fnamemodify(debug.getinfo(1, "S").source:sub(2), ":p"))
local plugin_folder = vim.fs.dirname(script_folder)
vim.opt.rtp:prepend(plugin_folder)
package.path = plugin_folder .. "/lua/?.lua;" .. plugin_folder .. "/lua/?/init.lua;" .. package.path
_G.test_folder = script_folder

local filter = _G.arg and _G.arg[1] or nil
local passed, failed = 0, 0
for _, spec_path in ipairs(vim.fn.glob(script_folder .. "/*_spec.lua", false, true)) do
  local loaded, spec = pcall(dofile, spec_path)
  if not loaded then
    failed = failed + 1
    print("✖ " .. vim.fs.basename(spec_path) .. ": " .. tostring(spec))
  else
    local names = vim.tbl_keys(spec)
    table.sort(names)
    for _, name in ipairs(names) do
      if not filter or name:find(filter, 1, true) or spec_path:find(filter, 1, true) then
        local ok, problem = xpcall(spec[name], debug.traceback)
        if ok then
          passed = passed + 1
          print("✔ " .. name)
        else
          failed = failed + 1
          print("✖ " .. name .. "\n" .. tostring(problem))
        end
      end
    end
  end
end
print(string.format("%d passed, %d failed", passed, failed))
os.exit(failed > 0 and 1 or 0)
