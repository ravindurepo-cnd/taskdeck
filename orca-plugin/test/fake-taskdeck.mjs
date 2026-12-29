import { appendFileSync } from 'node:fs'
import { createInterface } from 'node:readline'

const board = {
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
      rows: [{ kind: 'task', number: 3, taskId: 't2', taskKind: 'email', title: 'Reply to Priya', hint: '', reason: 'updated 5m ago', group: 'IN PROGRESS' }]
    }
  ]
}

function remember(method) {
  if (process.env.FAKE_TASKDECK_LOG) {
    appendFileSync(process.env.FAKE_TASKDECK_LOG, method + '\n')
  }
}

function write(message) {
  process.stdout.write(JSON.stringify(message) + '\n')
}

write({ method: 'board.changed', params: board })
if (process.env.FAKE_TASKDECK_NOTIFY) {
  write({ method: 'notify', params: { title: 'Track 860: your move', body: 'Release the hold' } })
}
const lines = createInterface({ input: process.stdin })
lines.on('line', (line) => {
  const request = JSON.parse(line)
  remember(request.method + (request.params && request.params.path ? ' ' + request.params.path : ''))
  switch (request.method) {
    case 'home.open':
      write({ id: request.id, result: { terminal: 'term_home' } })
      break
    case 'walk.here':
      write({ id: request.id, result: { message: 'walking through Track 860', terminal: 'term_walk' } })
      break
    case 'board.get':
      write({ id: request.id, result: board })
      break
    case 'echo':
      write({ id: request.id, result: request.params ?? {} })
      break
    case 'hang':
      break
    case 'crash':
      process.stderr.write('panic: something broke\n')
      process.exit(3)
      break
    case 'notify-me':
      write({ method: 'notify', params: { title: 'Track 860: your move', body: 'Release the hold' } })
      write({ id: request.id, result: {} })
      break
    case 'hint.refresh':
      write({ id: request.id, result: {} })
      break
    default:
      write({ id: request.id, error: { message: 'unknown method ' + request.method } })
  }
})
lines.on('close', () => process.exit(0))
