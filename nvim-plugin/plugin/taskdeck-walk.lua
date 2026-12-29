-- :TaskdeckWalk [last|ticket|commit|flow] opens a walkthrough of this folder's changes; with no
-- mode it asks which. During startup it waits until Neovim has finished starting.
vim.api.nvim_create_user_command("TaskdeckWalk", function(command)
  local function open()
    require("taskdeck-walk").open(command.args)
  end
  if vim.v.vim_did_enter == 1 then
    open()
  else
    vim.api.nvim_create_autocmd("VimEnter", { once = true, callback = function() vim.schedule(open) end })
  end
end, {
  nargs = "?",
  complete = function() return { "last", "ticket", "commit", "flow" } end,
  desc = "Walk through code changes with a helper",
})
