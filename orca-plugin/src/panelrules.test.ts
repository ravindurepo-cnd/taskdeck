import assert from 'node:assert/strict'
import { test } from 'node:test'
import { routeKey, shouldLoadCard } from './panelrules.ts'

const plain = { key: 'm', targetTag: 'BODY', inDialog: false, modified: false }

test('keys act on the list when nothing takes text', () => {
  assert.equal(routeKey(plain), 'action')
  assert.equal(routeKey({ ...plain, modified: true }), 'ignore')
})

test('typing in the filter box never fires actions', () => {
  assert.equal(routeKey({ ...plain, targetTag: 'INPUT' }), 'type')
  assert.equal(routeKey({ ...plain, key: 'Enter', targetTag: 'INPUT' }), 'keep-filter')
  assert.equal(routeKey({ ...plain, key: 'Escape', targetTag: 'INPUT' }), 'clear-filter')
})

test('in a dialog, Enter on a button presses that button', () => {
  assert.equal(routeKey({ key: 'Enter', targetTag: 'BUTTON', inDialog: true, modified: false }), 'press-button')
  assert.equal(routeKey({ key: 'Enter', targetTag: 'INPUT', inDialog: true, modified: false }), 'submit')
  assert.equal(routeKey({ key: 'Enter', targetTag: 'TEXTAREA', inDialog: true, modified: false }), 'type')
  assert.equal(routeKey({ key: 'Enter', targetTag: 'TEXTAREA', inDialog: true, modified: true }), 'submit')
  assert.equal(routeKey({ key: 'Escape', targetTag: 'BUTTON', inDialog: true, modified: false }), 'cancel')
  assert.equal(routeKey({ key: 'm', targetTag: 'INPUT', inDialog: true, modified: false }), 'type')
})

test('the card loads when the task changes, and is not retried after it failed', () => {
  assert.equal(shouldLoadCard({ taskId: 't1', previousTaskId: '', hasCard: false, running: true, failedTaskId: '' }), true)
  assert.equal(shouldLoadCard({ taskId: 't1', previousTaskId: 't1', hasCard: true, running: true, failedTaskId: '' }), false)
  assert.equal(shouldLoadCard({ taskId: 't1', previousTaskId: 't1', hasCard: false, running: true, failedTaskId: 't1' }), false)
  assert.equal(shouldLoadCard({ taskId: 't1', previousTaskId: 't1', hasCard: false, running: true, failedTaskId: '' }), true)
  assert.equal(shouldLoadCard({ taskId: 't2', previousTaskId: 't1', hasCard: true, running: false, failedTaskId: '' }), false)
  assert.equal(shouldLoadCard({ taskId: '', previousTaskId: 't1', hasCard: false, running: true, failedTaskId: '' }), false)
})
