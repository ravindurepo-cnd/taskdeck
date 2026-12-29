import type { BoardView, RowView } from './protocol.ts'

/** Names a row: the task id, or "<task id>/<chat id>" for a chat row. */
export function rowKey(row: RowView): string {
  return row.chatId ? `${row.taskId}/${row.chatId}` : row.taskId
}

/** The board's rows top to bottom; a filter keeps rows whose title or hint contains it (any case), and the task row of every chat row it keeps. */
export function rowsOf(board: BoardView, filter: string): RowView[] {
  const rows = board.sections.flatMap((section) => section.rows)
  const wanted = filter.trim().toLowerCase()
  if (wanted === '') {
    return rows
  }
  const matches = (row: RowView): boolean => `${row.title}\n${row.hint}`.toLowerCase().includes(wanted)
  const tasksWithMatchingChats = new Set(rows.filter((row) => row.kind === 'chat' && matches(row)).map((row) => row.taskId))
  return rows.filter((row) => matches(row) || (row.kind === 'task' && tasksWithMatchingChats.has(row.taskId)))
}

/** The selection after the rows change: the same row, else its task's row, else the first row, else nothing. */
export function keepSelection(previousKey: string, rows: RowView[]): string {
  if (rows.some((row) => rowKey(row) === previousKey)) {
    return previousKey
  }
  const taskId = previousKey.split('/')[0]
  if (rows.some((row) => row.kind === 'task' && row.taskId === taskId)) {
    return taskId
  }
  return rows.length > 0 ? rowKey(rows[0]) : ''
}

/** The row one step up or down from the selected one, wrapping at both ends. */
export function moveSelection(key: string, rows: RowView[], step: 1 | -1): string {
  if (rows.length === 0) {
    return ''
  }
  const index = rows.findIndex((row) => rowKey(row) === key)
  const next = index < 0 ? 0 : (index + step + rows.length) % rows.length
  return rowKey(rows[next])
}

/** The row showing this number, or null when no visible row has it. */
export function selectByNumber(rows: RowView[], number: number): string | null {
  const row = rows.find((candidate) => candidate.number === number)
  return row ? rowKey(row) : null
}
