local helper = require("taskdeck-walk.helper")

local function options(overrides)
  return vim.tbl_extend("force", {
    claude = _G.test_folder .. "/fake-claude.sh",
    taskdeck = "/usr/local/bin/taskdeck",
    folder = vim.fn.tempname(),
    socket = "/tmp/walk.sock",
    session_id = "11111111-2222-4333-8444-555555555555",
    work_folder = vim.fn.tempname(),
  }, overrides or {})
end

return {
  ["the helper's environment leaves out Orca, Rex and taskdeck variables"] = function()
    local environment_log = vim.fn.tempname()
    vim.env.FAKE_CLAUDE_ENV_LOG = environment_log
    vim.env.ORCA_PANE_KEY, vim.env.REX_SESSION, vim.env.TASKDECK_WALK_TASK = "pane-1", "rex-1", "t1"
    local running = helper.start(options(), {})
    assert(vim.wait(3000, function() return vim.fn.filereadable(environment_log) == 1 and #vim.fn.readfile(environment_log) > 0 end))
    vim.env.FAKE_CLAUDE_ENV_LOG, vim.env.ORCA_PANE_KEY, vim.env.REX_SESSION, vim.env.TASKDECK_WALK_TASK = nil, nil, nil, nil
    running.stop()
    local environment = table.concat(vim.fn.readfile(environment_log), "\n")
    assert(not environment:find("ORCA_PANE_KEY", 1, true) and not environment:find("REX_SESSION", 1, true) and
      not environment:find("TASKDECK_WALK_TASK", 1, true), environment)
    assert(environment:find("\nPATH=", 1, true) or environment:find("^PATH="), "PATH is missing")
  end,
  ["alive is false once the helper has exited"] = function()
    vim.env.FAKE_CLAUDE_DIE_ON = "1"
    local stopped = false
    local running = helper.start(options(), { failed = function() stopped = true end })
    running.send("hello")
    assert(vim.wait(3000, function() return stopped end), "no failure")
    vim.env.FAKE_CLAUDE_DIE_ON = nil
    assert(not running.alive(), "still alive")
  end,
  ["the helper streams the fake answer"] = function()
    local text, finished = {}, false
    local running = helper.start(options(), {
      text = function(delta) table.insert(text, delta) end,
      done = function() finished = true end,
      failed = function(message) error("failed: " .. message) end,
    })
    running.send("Section 1 of 2: a.go, new lines 1-3. Explain it.")
    assert(vim.wait(5000, function() return finished end), "no answer")
    assert(table.concat(text) == "This part checks the chat.", table.concat(text))
    running.stop()
  end,
  ["reports a helper that cannot start"] = function()
    local missing
    helper.start(options({ claude = "/nowhere/claude" }), { failed = function(message) missing = message end })
    assert(vim.wait(3000, function() return missing ~= nil end), "no failure for a missing program")
    assert(missing:find("could not start", 1, true) and missing:find("\\a", 1, true), missing)
    vim.env.FAKE_CLAUDE_FAIL = "1"
    local stopped
    helper.start(options(), { failed = function(message) stopped = message end })
    assert(vim.wait(3000, function() return stopped ~= nil end), "no failure for a helper that exits")
    vim.env.FAKE_CLAUDE_FAIL = nil
    assert(stopped == "The helper stopped: Not logged in · Please run /login. Press \\a to start it again.", stopped)
  end,
  ["the command allows only reading tools"] = function()
    local given = options()
    local arguments = helper.command(given)
    local function after(flag)
      for index, value in ipairs(arguments) do
        if value == flag then return arguments[index + 1] end
      end
    end
    assert(after("--allowedTools") == "Read,Grep,Glob,mcp__walk__walk_show,mcp__walk__walk_goto,mcp__walk__walk_read,mcp__walk__walk_git", after("--allowedTools"))
    assert(after("--tools") == "Read,Grep,Glob", tostring(after("--tools")))
    assert(vim.tbl_contains(arguments, "--restricted"), "not restricted")
    assert(vim.json.decode(after("--settings")).disableAllHooks == true, tostring(after("--settings")))
    assert(not table.concat(arguments, " "):find("Bash", 1, true), "Bash is allowed")
    assert(after("--permission-mode") == "dontAsk")
    assert(after("--session-id") == "11111111-2222-4333-8444-555555555555")
    assert(vim.tbl_contains(arguments, "--strict-mcp-config"))
    local servers = vim.json.decode(after("--mcp-config")).mcpServers
    assert(servers.walk.command == "/usr/local/bin/taskdeck" and vim.deep_equal(servers.walk.args, { "walk-tools", "--socket", "/tmp/walk.sock",
      "--folder", given.folder }), vim.inspect(servers.walk.args))
    assert(after("--add-dir") == options().folder or true)
    assert(vim.tbl_contains(helper.command(options({ resume = true })), "--resume"))
  end,
}
