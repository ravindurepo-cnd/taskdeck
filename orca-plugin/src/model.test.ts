import assert from 'node:assert/strict'
import { test } from 'node:test'
import { keepSelection, moveSelection, rowKey, rowsOf, selectByNumber } from './model.ts'
import { sampleBoard } from './fixtures.ts'

test("rowsOf keeps the engine's numbers and order", () => {
  assert.deepEqual(rowsOf(sampleBoard, '').map((row) => [row.number, rowKey(row)]), [[1, 't1'], [2, 't1/c2'], [3, 't2']])
})

test("a filter keeps a chat row's task row", () => {
  assert.deepEqual(rowsOf(sampleBoard, 'ONE-OFF').map(rowKey), ['t1', 't1/c2'])
  assert.deepEqual(rowsOf(sampleBoard, 'priya').map(rowKey), ['t2'])
})

test('selection stays on the same row after a refresh', () => {
  assert.equal(keepSelection('t1/c2', rowsOf(sampleBoard, '')), 't1/c2')
})

test('selection falls back to the task when its chat row goes', () => {
  const withoutChat = rowsOf(sampleBoard, '').filter((row) => row.kind === 'task')
  assert.equal(keepSelection('t1/c2', withoutChat), 't1')
  assert.equal(keepSelection('gone', withoutChat), 't1')
  assert.equal(keepSelection('t1', []), '')
})

test('moving wraps at both ends', () => {
  const rows = rowsOf(sampleBoard, '')
  assert.equal(moveSelection('t2', rows, 1), 't1')
  assert.equal(moveSelection('t1', rows, -1), 't2')
  assert.equal(moveSelection('t1', rows, 1), 't1/c2')
})

test('a number past the visible rows selects nothing', () => {
  const rows = rowsOf(sampleBoard, '')
  assert.equal(selectByNumber(rows, 2), 't1/c2')
  assert.equal(selectByNumber(rows, 7), null)
})
