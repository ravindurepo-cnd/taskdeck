-- Saved walkthroughs: each part's card (keyed by what its code says), the places reached from it,
-- where the person was in each view, and the helper's conversation, so a walkthrough opened again
-- shows what was explained before.
local M = {}

--- The saved walkthrough at path, or nil when there is none or it cannot be read.
function M.read(path)
  if not path or vim.fn.filereadable(path) == 0 then
    return nil
  end
  local decoded, data = pcall(vim.json.decode, table.concat(vim.fn.readfile(path), "\n"))
  if not decoded or type(data) ~= "table" or data.version ~= 1 then
    return nil
  end
  return data
end

--- How many parts (sections and tour stops) have an explanation.
local function explained_count(cards)
  local count = 0
  for key, card in pairs(cards) do
    if key:match("^section:") or key:match("^stop:") then
      for _, message in ipairs(card.messages) do
        if message.who == "helper" then
          count = count + 1
          break
        end
      end
    end
  end
  return count
end

--- Writes the walkthrough's cards (without what is in progress), places, code tour and
--- conversation to path, with how many parts are explained and when, for taskdeck's home screen.
function M.write(path, walk)
  if not path or not walk.chat then
    return
  end
  local cards = {}
  for key, card in pairs(walk.chat.cards) do
    local messages = {}
    for _, message in ipairs(card.messages) do
      table.insert(messages, { who = message.who, text = message.text, finished = message.finished })
    end
    cards[key] = { title = card.title, messages = messages, done = card.done or {} }
  end
  local tour = {}
  for _, stop in ipairs(walk.stops or {}) do
    table.insert(tour, { path = stop.path, start_line = stop.start_line, end_line = stop.end_line, title = stop.title })
  end
  local data = { version = 1, session_id = walk.session_id, session_started = walk.session_started == true, tour = tour,
    work_folder = walk.work_folder, cards = cards, places = walk.places or {}, views = walk.views or {},
    explained = explained_count(walk.chat.cards),
    updated = os.date("!%Y-%m-%dT%H:%M:%SZ") }
  vim.fn.mkdir(vim.fs.dirname(path), "p")
  pcall(vim.fn.writefile, { vim.json.encode(data) }, path)
end

return M
