-- The walkthrough's helper: one `claude -p` stream-json conversation that can only read, search
-- and point (through `taskdeck walk-tools`).
local stream = require("taskdeck-walk.stream")
local instructions = require("taskdeck-walk.instructions")

local M = {}

M.allowed_tools = table.concat({ "Read", "Grep", "Glob", "Bash(git log:*)", "Bash(git diff:*)", "Bash(git show:*)",
  "mcp__walk__walk_show", "mcp__walk__walk_goto", "mcp__walk__walk_read" }, ",")

local restart_hint = "Press \\a to start it again."

--- The helper's command line for options {claude, taskdeck, folder, socket, session_id, resume}.
function M.command(options)
  local mcp_config = vim.json.encode({ mcpServers = { walk = { command = options.taskdeck,
    args = { "walk-tools", "--socket", options.socket } } } })
  return {
    options.claude, "-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
    "--include-partial-messages", options.resume and "--resume" or "--session-id", options.session_id,
    "--strict-mcp-config", "--mcp-config", mcp_config, "--allowedTools", M.allowed_tools,
    "--permission-mode", "dontAsk", "--append-system-prompt", instructions.text .. "\nThe code is in " .. options.folder ..
      ". Read and search there; give the walk tools paths relative to it, or full paths.", "--add-dir", options.folder,
  }
end

--- Starts the helper in its own folder (options.work_folder) and returns {send, stop, alive}.
--- handlers: text(delta), tool(name, input), done(result), failed(message); each runs on the
--- main loop.
function M.start(options, handlers)
  local function on_main(name, ...)
    local callback = handlers[name]
    if callback then
      local arguments = { ... }
      vim.schedule(function() callback(unpack(arguments)) end)
    end
  end
  local reader = stream.new({
    text = function(delta) on_main("text", delta) end,
    tool = function(name, input) on_main("tool", name, input) end,
    done = function(result) on_main("done", result) end,
  })
  local stopping, last_error, process = false, "", nil
  vim.fn.mkdir(options.work_folder, "p")
  local started, problem = pcall(vim.system, M.command(options), {
    cwd = options.work_folder,
    stdin = true,
    stdout = function(_, data)
      if data then reader.feed(data) end
    end,
    stderr = function(_, data)
      for line in (data or ""):gmatch("[^\n]+") do
        if vim.trim(line) ~= "" then last_error = vim.trim(line) end
      end
    end,
  }, function(result)
    if not stopping then
      local reason = last_error ~= "" and (": " .. last_error) or (result.code ~= 0 and (" (exit " .. result.code .. ")") or "")
      on_main("failed", "The helper stopped" .. reason .. ". " .. restart_hint)
    end
  end)
  if not started then
    on_main("failed", "The helper could not start: " .. tostring(problem):gsub("^.-:%d+: ", "") .. ". " .. restart_hint)
    return { send = function() end, stop = function() end, alive = function() return false end }
  end
  process = problem
  local alive = true
  return {
    send = function(text)
      if alive then
        process:write(vim.json.encode({ type = "user", message = { role = "user", content = text } }) .. "\n")
      end
    end,
    stop = function()
      stopping, alive = true, false
      pcall(process.write, process, nil)
      vim.defer_fn(function() pcall(process.kill, process, "sigterm") end, 1000)
    end,
    alive = function() return alive and not stopping end,
  }
end

return M
