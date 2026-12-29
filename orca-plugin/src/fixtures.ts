import type { BoardView, RowView } from './protocol.ts'

/** A code task with a chat row, and an email task: the board the panel tests use. */
export const sampleBoard: BoardView = {
  needsYou: 1,
  problems: null,
  sections: [
    {
      title: 'NEEDS YOU NOW',
      count: 1,
      rows: [
        { kind: 'task', number: 1, taskId: 't1', taskKind: 'code', title: 'Delivery day', hint: 'Release the hold', reason: '2 of 3 chats need you', group: 'NEEDS YOU NOW' },
        { kind: 'chat', number: 2, taskId: 't1', chatId: 'c2', taskKind: 'code', title: 'api fix', hint: 'Run the one-off', reason: 'your move', group: 'NEEDS YOU NOW' }
      ]
    },
    {
      title: 'IN PROGRESS',
      count: 1,
      rows: [{ kind: 'task', number: 3, taskId: 't2', taskKind: 'email', title: 'Reply to Priya', hint: 'Send the numbers', reason: 'updated 5m ago', group: 'IN PROGRESS' }]
    }
  ]
}

export const codeTaskRow: RowView = sampleBoard.sections[0].rows[0]
export const chatRow: RowView = sampleBoard.sections[0].rows[1]
export const emailTaskRow: RowView = sampleBoard.sections[1].rows[0]
