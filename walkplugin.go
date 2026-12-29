package main

import "embed"

// walkPluginFiles is the Neovim walkthrough plugin, written out by `taskdeck walk` before it
// opens Neovim.
//
//go:embed nvim-plugin/lua nvim-plugin/plugin
var walkPluginFiles embed.FS
