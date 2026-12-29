vim.api.nvim_create_user_command("TaskdeckWalk", function(command) require("taskdeck-walk").open(command.args) end, { nargs = "?" })
