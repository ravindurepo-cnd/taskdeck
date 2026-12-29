-- The walkthrough's helper: one `claude -p` stream-json conversation that can only read, search
-- and point (through `taskdeck walk-tools`).
local stream = require("taskdeck-walk.stream")
local instructions = require("taskdeck-walk.instructions")

local M = {}

--- The only built-in tools the helper gets; everything that runs commands or writes is absent.
M.built_in_tools = "Read,Grep,Glob"

M.allowed_tools = table.concat({ "Read", "Grep", "Glob", "mcp__walk__walk_show", "mcp__walk__walk_goto",
  "mcp__walk__walk_read", "mcp__walk__walk_git" }, ",")

--- Settings that turn off every hook, so the person's hooks (Orca, Rex and others) never see the
--- helper as one of their agents.
M.settings = vim.json.encode({ disableAllHooks = true })

--- Environment variables the helper does not inherit: they would tie it to the terminal's
--- Orca pane, Rex session or taskdeck chat.
local left_out_prefixes = { "ORCA_", "REX", "HERDR", "TASKDECK_" }

local restart_hint = "Press \\a to start it again."

--- The helper's command line for options {claude, taskdeck, folder, socket, session_id, resume}.
function M.command(options)
  local mcp_config = vim.json.encode({ mcpServers = { walk = { command = options.taskdeck,
    args = { "walk-tools", "--socket", options.socket, "--folder", options.folder } } } })
  return {
    options.claude, "-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
    "--include-partial-messages", options.resume and "--resume" or "--session-id", options.session_id,
    "--restricted", "--tools", M.built_in_tools, "--settings", M.settings,
    "--strict-mcp-config", "--mcp-config", mcp_config, "--allowedTools", M.allowed_tools,
    "--permission-mode", "dontAsk", "--append-system-prompt", instructions.text .. "\nThe code is in " .. options.folder ..
      ". Read and search there; give the walk tools paths relative to it, or full paths.", "--add-dir", options.folder,
  }
end

--- This Neovim's environment without the variables in left_out_prefixes.
function M.environment()
  local environment = {}
  for name, value in pairs(vim.fn.environ()) do
    local left_out = name == "CLAUDECODE"
    for _, prefix in ipairs(left_out_prefixes) do
      left_out = left_out or name:sub(1, #prefix) == prefix
    end
    if not left_out then
      environment[name] = value
    end
  end
  return environment
end

--- Starts the helper in its own folder (options.work_folder) and returns {send, stop, alive,
--- interrupt}; interrupt ends the answer being written, keeping the conversation.
--- handlers: text(delta), tool(name, input), done(result), session(id), failed(message); each
--- runs on the main loop.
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
    session = function(id) on_main("session", id) end,
  })
  local stopping, alive, last_error, interrupts = false, true, "", 0
  vim.fn.mkdir(options.work_folder, "p")
  local started, process = pcall(vim.system, M.command(options), {
    cwd = options.work_folder,
    env = M.environment(),
    clear_env = true,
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
    alive = false
    if not stopping then
      local reason = last_error ~= "" and (": " .. last_error) or (result.code ~= 0 and (" (exit " .. result.code .. ")") or "")
      on_main("failed", "The helper stopped" .. reason .. ". " .. restart_hint)
    end
  end)
  if not started then
    on_main("failed", "The helper could not start: " .. tostring(process):gsub("^.-:%d+: ", "") .. ". " .. restart_hint)
    return { send = function() end, stop = function() end, alive = function() return false end, interrupt = function() end }
  end
  return {
    send = function(text)
      if alive then
        pcall(process.write, process, vim.json.encode({ type = "user", message = { role = "user", content = text } }) .. "\n")
      end
    end,
    stop = function()
      stopping, alive = true, false
      pcall(process.write, process, nil)
      vim.defer_fn(function() pcall(process.kill, process, "sigterm") end, 1000)
    end,
    alive = function() return alive and not stopping end,
    interrupt = function()
      if alive then
        interrupts = interrupts + 1
        pcall(process.write, process, vim.json.encode({ type = "control_request", request_id = "stop-" .. interrupts,
          request = { subtype = "interrupt" } }) .. "\n")
      end
    end,
  }
end

return M
