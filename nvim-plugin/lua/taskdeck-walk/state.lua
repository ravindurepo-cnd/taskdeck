-- The open walkthrough, shared by the view, the helper and the helper's tools.
local M = {}

--- The highlights the helper and the view draw.
M.namespace = vim.api.nvim_create_namespace("taskdeck_walk")

--- The open walkthrough: folder, buffers and windows for "before" and "after", the back stack
--- of places left by jumps, and whatever else the view keeps; nil when none is open.
M.current = nil

return M
