import type { RowView } from './protocol.ts'
import type { DialogKind } from './dialogs.ts'

/** What a key press asks the panel to do. */
export type Action =
  | { kind: 'move'; step: 1 | -1 }
  | { kind: 'number'; number: number }
  | { kind: 'call'; method: string; params: Record<string, unknown> }
  | { kind: 'dialog'; dialog: DialogKind }
  | { kind: 'filter' }
  | { kind: 'toggleRetired' }
  | { kind: 'none' }

const dialogKeys: Record<string, DialogKind> = { u: 'update', e: 'edit', p: 'park', d: 'done', s: 'newChat', h: 'handoff' }

/** The action for a key on the selected row: the same keys as the terminal home, where Enter, m, n and x act on a chat row's chat and the rest on its task. */
export function actionForKey(key: string, row: RowView | undefined): Action {
  switch (key) {
    case 'j':
    case 'ArrowDown':
      return { kind: 'move', step: 1 }
    case 'k':
    case 'ArrowUp':
      return { kind: 'move', step: -1 }
    case 'a':
      return { kind: 'dialog', dialog: 'newTask' }
    case 'c':
      return { kind: 'call', method: 'assistant.open', params: {} }
    case 'r':
      return { kind: 'call', method: 'hint.refresh', params: {} }
    case '/':
      return { kind: 'filter' }
    case 'v':
      return { kind: 'toggleRetired' }
  }
  if (/^[1-9]$/.test(key)) {
    return { kind: 'number', number: Number(key) }
  }
  if (!row) {
    return { kind: 'none' }
  }
  const task = { task: row.taskId }
  const chat = row.chatId ? { task: row.taskId, chat: row.chatId } : null
  switch (key) {
    case 'Enter':
      if (chat) {
        return { kind: 'call', method: 'chat.open', params: chat }
      }
      return row.taskKind === 'code' ? { kind: 'call', method: 'task.open', params: task } : { kind: 'dialog', dialog: 'update' }
    case 'm':
      return { kind: 'call', method: 'chat.move', params: chat ?? task }
    case 'w':
      return { kind: 'call', method: 'walk.open', params: chat ?? task }
    case 'n':
      return chat ? { kind: 'call', method: 'chat.toggleNeed', params: chat } : { kind: 'call', method: 'task.toggleNeed', params: task }
    case 'x':
      return chat ? { kind: 'dialog', dialog: 'retire' } : { kind: 'none' }
  }
  const dialog = dialogKeys[key]
  return dialog ? { kind: 'dialog', dialog } : { kind: 'none' }
}
