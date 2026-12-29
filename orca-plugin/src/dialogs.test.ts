import assert from 'node:assert/strict'
import { test } from 'node:test'
import { fieldsOf, requestFor } from './dialogs.ts'
import { chatRow, codeTaskRow } from './fixtures.ts'

test('update needs words or a quick choice', () => {
  assert.deepEqual(requestFor('update', { words: '  ' }, codeTaskRow), { error: 'Say what happened, or pick one' })
  assert.deepEqual(requestFor('update', { words: 'shipped it' }, codeTaskRow), { method: 'task.update', params: { task: 't1', words: 'shipped it' } })
})

test('a quick choice becomes words', () => {
  assert.deepEqual(requestFor('update', { words: '', quick: 'wait60' }, codeTaskRow), { method: 'task.update', params: { task: 't1', words: 'check back in 1 hour' } })
  assert.ok(fieldsOf('update').some((field) => field.key === 'quick' && field.kind === 'choice'))
})

test('new chat needs a name and a brief', () => {
  assert.deepEqual(requestFor('newChat', { name: '', brief: 'Goal: x' }, codeTaskRow), { error: 'Give the new chat a name' })
  assert.deepEqual(requestFor('newChat', { name: 'api fix', brief: '' }, codeTaskRow), { error: "Write a short brief: goal, what's done, the next action" })
  assert.deepEqual(requestFor('newChat', { name: 'api fix', brief: 'Goal: x', where: 'same' }, codeTaskRow),
    { method: 'chat.new', params: { task: 't1', name: 'api fix', sameWorktree: true, brief: 'Goal: x' } })
})

test('new task takes its kind, other by default as in the terminal home', () => {
  assert.deepEqual(requestFor('newTask', { title: '' }, undefined), { error: 'Give the task a title' })
  assert.deepEqual(requestFor('newTask', { title: 'Reply to Priya' }, undefined),
    { method: 'task.new', params: { title: 'Reply to Priya', kind: 'other', ticket: '' } })
  assert.deepEqual(requestFor('newTask', { title: 'Backfill', kind: 'code', ticket: 'PSUP-3200' }, undefined),
    { method: 'task.new', params: { title: 'Backfill', kind: 'code', ticket: 'PSUP-3200', repo: '', base: '', brief: '' } })
  assert.ok(fieldsOf('newTask').some((field) => field.key === 'kind' && field.kind === 'choice'))
})

test('handoff from a task row hands off the main chat', () => {
  assert.deepEqual(requestFor('handoff', { brief: '' }, codeTaskRow), { method: 'handoff', params: { task: 't1', brief: '' } })
  assert.deepEqual(requestFor('handoff', { brief: 'Goal: y' }, chatRow), { method: 'handoff', params: { task: 't1', chat: 'c2', brief: 'Goal: y' } })
})

test('the other dialogs name their action', () => {
  assert.deepEqual(requestFor('park', { note: 'after lunch' }, codeTaskRow), { method: 'task.park', params: { task: 't1', note: 'after lunch' } })
  assert.deepEqual(requestFor('done', {}, codeTaskRow), { method: 'task.done', params: { task: 't1' } })
  assert.deepEqual(requestFor('retire', {}, chatRow), { method: 'chat.retire', params: { task: 't1', chat: 'c2' } })
  assert.deepEqual(requestFor('edit', { title: 'New title', next: '', due: '', priority: '1' }, codeTaskRow),
    { method: 'task.edit', params: { task: 't1', title: 'New title', priority: 1 } })
})
