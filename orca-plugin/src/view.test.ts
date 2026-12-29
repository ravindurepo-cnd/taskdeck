import assert from 'node:assert/strict'
import { test } from 'node:test'
import { escapeHtml, initialState, renderHome, type PanelState } from './view.ts'
import { sampleBoard } from './fixtures.ts'
import type { CardView } from './protocol.ts'

const card: CardView = {
  taskId: 't1', title: 'Delivery day', kind: 'code', ticket: 'PSUP-2380', why: 'Your move · 2 of 3 chats need you',
  summary: 'Some syncs save no delivery days.', status: 'Asks which DPs', next: 'Release the hold', due: '', priority: 2,
  recent: ['12/29/26 09:12 pushed the fix'],
  chats: [
    { id: 'c1', name: 'main', state: 'idle', status: 'Planning the split', directory: '/w/a', main: true, retired: false, needsYou: false, surface: 'orca' },
    { id: 'c2', name: 'api fix', state: 'blocked', status: 'Run the one-off', directory: '/w/b', main: false, retired: false, needsYou: true, surface: 'tmux' },
    { id: 'c3', name: 'old main', state: 'idle', status: '', directory: '/w/a', main: false, retired: true, needsYou: false, surface: 'tmux' }
  ]
}

function state(changes: Partial<PanelState> = {}): PanelState {
  return { ...initialState({ getItem: () => null }), board: sampleBoard, status: { state: 'running', message: '' }, selectedKey: 't1', card, ...changes }
}

test("shows chat rows under their task with the engine's numbers", () => {
  const html = renderHome(state())
  assert.match(html, /data-key="t1\/c2"[^>]*>[\s\S]*?<span class="number">2<\/span>[\s\S]*?└ api fix/)
  assert.ok(html.indexOf('data-key="t1"') < html.indexOf('data-key="t1/c2"'))
  assert.match(html, /NEEDS YOU NOW · 1/)
  assert.match(html, /1 need you/)
})

test('the card says where each chat runs', () => {
  const html = renderHome(state())
  assert.match(html, /main[\s\S]*?in Orca/)
  assert.match(html, /api fix[\s\S]*?in terminal/)
})

test('retired chats appear only when shown', () => {
  assert.ok(!renderHome(state()).includes('old main'))
  assert.ok(renderHome(state()).includes('+ 1 retired · v to show'))
  assert.ok(renderHome(state({ showRetired: true })).includes('old main'))
})

test('shows the engine problem', () => {
  const html = renderHome(state({ status: { state: 'failed', message: "taskdeck was not found at /x; set the taskdeck program in Orca's plugin settings" } }))
  assert.match(html, /class="banner[^"]*"[^>]*>taskdeck was not found at \/x; set the taskdeck program in Orca&#39;s plugin settings/)
})

test('escapes text', () => {
  const board = structuredClone(sampleBoard)
  board.sections[0].rows[0].title = '<b>x</b>'
  const html = renderHome(state({ board }))
  assert.ok(html.includes('&lt;b&gt;x&lt;/b&gt;'))
  assert.ok(!html.includes('<b>x</b>'))
  assert.equal(escapeHtml(`a&b"c'`), 'a&amp;b&quot;c&#39;')
})

test('New task and Ask are always on screen', () => {
  const html = renderHome(state({ board: { needsYou: 0, problems: null, sections: [] }, selectedKey: '', card: null }))
  assert.match(html, /data-action="a"[^>]*>\+ New task</)
  assert.match(html, /data-action="c"[^>]*>✦ Ask</)
})

test('restores the selected row after a reload', () => {
  const saved: Record<string, string> = { 'taskdeck.selectedKey': 't1/c2', 'taskdeck.showRetired': 'true' }
  const restored = initialState({ getItem: (key: string) => saved[key] ?? null })
  assert.equal(restored.selectedKey, 't1/c2')
  assert.equal(restored.showRetired, true)
})

test('a dialog shows its fields and what is missing', () => {
  const html = renderHome(state({ dialog: { kind: 'newChat', values: { name: '' }, error: 'Give the new chat a name', focus: 'name' } }))
  assert.match(html, /New chat/)
  assert.match(html, /data-field="name"/)
  assert.match(html, /data-field="brief"/)
  assert.match(html, /Give the new chat a name/)
})
