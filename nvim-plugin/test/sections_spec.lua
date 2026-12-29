local sections = require("taskdeck-walk.sections")

local two_hunks_close = [[
diff --git a/app/move.go b/app/move.go
index 1111111..2222222 100644
--- a/app/move.go
+++ b/app/move.go
@@ -10,2 +10,3 @@ func Move() {
@@ -15 +16,2 @@ func Move() {
@@ -80,0 +82,4 @@ func Other() {
]]

local mixed = [[
diff --git a/app/move_test.go b/app/move_test.go
--- a/app/move_test.go
+++ b/app/move_test.go
@@ -1 +1 @@
diff --git a/README.md b/README.md
new file mode 100644
--- /dev/null
+++ b/README.md
@@ -0,0 +1,12 @@
diff --git a/old.txt b/old.txt
deleted file mode 100644
--- a/old.txt
+++ /dev/null
@@ -1,5 +0,0 @@
diff --git a/app/core.go b/app/core.go
--- a/app/core.go
+++ b/app/core.go
@@ -3 +3 @@
]]

local odd_paths = table.concat({
  "diff --git a/plain file.go b/plain file.go",
  "--- a/plain file.go\t",
  "+++ b/plain file.go\t",
  "@@ -1 +1 @@",
  'diff --git "a/it\\"s.go" "b/it\\"s.go"',
  '--- "a/it\\"s.go"',
  '+++ "b/it\\"s.go"',
  "@@ -2 +2 @@",
  'diff --git "a/caf\\303\\251.go" "b/caf\\303\\251.go"',
  "new file mode 100644",
  "--- /dev/null",
  '+++ "b/caf\\303\\251.go"',
  "@@ -0,0 +1,2 @@",
}, "\n")

return {
  ["paths with spaces quotes and accents are read right"] = function()
    local paths = vim.tbl_map(function(section) return section.path end, sections.from_diff(odd_paths, 8))
    assert(vim.deep_equal(paths, { "plain file.go", 'it"s.go', "café.go" }), vim.inspect(paths))
  end,
  ["merges nearby hunks"] = function()
    local found = sections.from_diff(two_hunks_close, 8)
    assert(#found == 2, "want 2 sections, got " .. #found)
    local first = found[1]
    assert(first.path == "app/move.go" and first.kind == "change", vim.inspect(first))
    assert(first.new_start == 10 and first.new_count == 8, "new range " .. first.new_start .. "+" .. first.new_count)
    assert(first.old_start == 10 and first.old_count == 6, "old range " .. first.old_start .. "+" .. first.old_count)
  end,
  ["keeps far hunks apart"] = function()
    local found = sections.from_diff(two_hunks_close, 8)
    assert(found[2].new_start == 82 and found[2].new_count == 4 and found[2].old_count == 0, vim.inspect(found[2]))
  end,
  ["puts test files last"] = function()
    local paths = vim.tbl_map(function(section) return section.path end, sections.from_diff(mixed, 8))
    assert(vim.deep_equal(paths, { "README.md", "old.txt", "app/core.go", "app/move_test.go" }), vim.inspect(paths))
  end,
  ["added and deleted files are one section each"] = function()
    local found = sections.from_diff(mixed, 8)
    assert(found[1].kind == "added" and found[1].new_start == 1 and found[1].new_count == 12, vim.inspect(found[1]))
    assert(found[2].kind == "deleted" and found[2].old_start == 1 and found[2].old_count == 5, vim.inspect(found[2]))
  end,
}
