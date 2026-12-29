import assert from 'node:assert/strict'
import { test } from 'node:test'
import { actionForKey } from './keys.ts'
import { chatRow, codeTaskRow, emailTaskRow } from './fixtures.ts'

test('j, k and the arrows move', () => {
  assert.deepEqual(actionForKey('j', codeTaskRow), { kind: 'move', step: 1 })
  assert.deepEqual(actionForKey('ArrowDown', chatRow), { kind: 'move', step: 1 })
  assert.deepEqual(actionForKey('k', codeTaskRow), { kind: 'move', step: -1 })
  assert.deepEqual(actionForKey('ArrowUp', undefined), { kind: 'move', step: -1 })
})

test('1 to 9 pick a row', () => {
  assert.deepEqual(actionForKey('4', codeTaskRow), { kind: 'number', number: 4 })
  assert.deepEqual(actionForKey('0', codeTaskRow), { kind: 'none' })
})

test('Enter opens a chat row, a code task, or updates another task', () => {
  assert.deepEqual(actionForKey('Enter', chatRow), { kind: 'call', method: 'chat.open', params: { task: 't1', chat: 'c2' } })
  assert.deepEqual(actionForKey('Enter', codeTaskRow), { kind: 'call', method: 'task.open', params: { task: 't1' } })
  assert.deepEqual(actionForKey('Enter', emailTaskRow), { kind: 'dialog', dialog: 'update' })
})

test('m moves a chat here, or the main chat from a task row', () => {
  assert.deepEqual(actionForKey('m', chatRow), { kind: 'call', method: 'chat.move', params: { task: 't1', chat: 'c2' } })
  assert.deepEqual(actionForKey('m', codeTaskRow), { kind: 'call', method: 'chat.move', params: { task: 't1' } })
  assert.deepEqual(actionForKey('w', chatRow), { kind: 'call', method: 'walk.open', params: { task: 't1', chat: 'c2' } })
  assert.deepEqual(actionForKey('w', codeTaskRow), { kind: 'call', method: 'walk.open', params: { task: 't1' } })
})

test('n marks a chat or a task as needing you, or not', () => {
  assert.deepEqual(actionForKey('n', chatRow), { kind: 'call', method: 'chat.toggleNeed', params: { task: 't1', chat: 'c2' } })
  assert.deepEqual(actionForKey('n', codeTaskRow), { kind: 'call', method: 'task.toggleNeed', params: { task: 't1' } })
})

test('x retires a chat row and does nothing on a task row', () => {
  assert.deepEqual(actionForKey('x', chatRow), { kind: 'dialog', dialog: 'retire' })
  assert.deepEqual(actionForKey('x', codeTaskRow), { kind: 'none' })
})

test('h hands off a chat', () => {
  assert.deepEqual(actionForKey('h', chatRow), { kind: 'dialog', dialog: 'handoff' })
  assert.deepEqual(actionForKey('h', codeTaskRow), { kind: 'dialog', dialog: 'handoff' })
})

test('letters open their dialogs', () => {
  const dialogs: Record<string, string> = { u: 'update', e: 'edit', p: 'park', d: 'done', s: 'newChat', a: 'newTask' }
  for (const [key, dialog] of Object.entries(dialogs)) {
    assert.deepEqual(actionForKey(key, codeTaskRow), { kind: 'dialog', dialog })
  }
})

test('c asks, r refreshes, / filters, v shows retired chats', () => {
  assert.deepEqual(actionForKey('c', codeTaskRow), { kind: 'call', method: 'assistant.open', params: {} })
  assert.deepEqual(actionForKey('r', undefined), { kind: 'call', method: 'hint.refresh', params: {} })
  assert.deepEqual(actionForKey('/', codeTaskRow), { kind: 'filter' })
  assert.deepEqual(actionForKey('v', codeTaskRow), { kind: 'toggleRetired' })
})

test('actions on a task need a selected row', () => {
  assert.deepEqual(actionForKey('Enter', undefined), { kind: 'none' })
  assert.deepEqual(actionForKey('u', undefined), { kind: 'none' })
  assert.deepEqual(actionForKey('a', undefined), { kind: 'dialog', dialog: 'newTask' })
})
