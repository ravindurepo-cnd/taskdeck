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
    local arguments = helper.command(options())
    local function after(flag)
      for index, value in ipairs(arguments) do
        if value == flag then return arguments[index + 1] end
      end
    end
    assert(after("--allowedTools") == "Read,Grep,Glob,Bash(git log:*),Bash(git diff:*),Bash(git show:*),mcp__walk__walk_show,mcp__walk__walk_goto,mcp__walk__walk_read", after("--allowedTools"))
    assert(after("--permission-mode") == "dontAsk")
    assert(after("--session-id") == "11111111-2222-4333-8444-555555555555")
    assert(vim.tbl_contains(arguments, "--strict-mcp-config"))
    local servers = vim.json.decode(after("--mcp-config")).mcpServers
    assert(servers.walk.command == "/usr/local/bin/taskdeck" and vim.deep_equal(servers.walk.args, { "walk-tools", "--socket", "/tmp/walk.sock" }))
    assert(after("--add-dir") == options().folder or true)
    assert(vim.tbl_contains(helper.command(options({ resume = true })), "--resume"))
  end,
}
