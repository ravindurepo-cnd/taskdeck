import type { RowView } from './protocol.ts'

export type DialogKind = 'update' | 'edit' | 'park' | 'done' | 'newChat' | 'newTask' | 'handoff' | 'retire'

/** One input of a dialog. */
export interface Field {
  key: string
  label: string
  kind: 'text' | 'multiline' | 'choice'
  options?: { value: string; label: string }[]
  placeholder?: string
}

/** A dialog's engine call, or what is missing. */
export type DialogRequest = { method: string; params: Record<string, unknown> } | { error: string }

/** Update's quick choices and the plain words each stands for. */
export const quickChoices: { value: string; label: string; words: string }[] = [
  { value: 'mine', label: 'Mine', words: "it's my move" },
  { value: 'wait15', label: 'Wait 15m', words: 'check back in 15 minutes' },
  { value: 'wait60', label: 'Wait 1h', words: 'check back in 1 hour' },
  { value: 'tomorrow', label: 'Tomorrow', words: 'check back tomorrow' }
]

const briefPlaceholder = "goal, what's done, the next action, key files"

/** The dialog's title. */
export function titleOf(kind: DialogKind): string {
  return { update: 'Update', edit: 'Details', park: 'Park', done: 'Archive this task?', newChat: 'New chat', newTask: 'New task',
    handoff: 'Hand off', retire: 'Retire this chat?' }[kind]
}

/** The inputs a dialog asks for, in order. */
export function fieldsOf(kind: DialogKind): Field[] {
  switch (kind) {
    case 'update':
      return [
        { key: 'words', label: 'What happened?', kind: 'text', placeholder: 'e.g. released the hold, waiting on CI, check in 15 min' },
        { key: 'quick', label: 'Or just pick', kind: 'choice', options: quickChoices.map(({ value, label }) => ({ value, label })) }
      ]
    case 'edit':
      return [
        { key: 'title', label: 'Title', kind: 'text' },
        { key: 'next', label: 'Next action', kind: 'text' },
        { key: 'due', label: 'Due', kind: 'text', placeholder: 'thu 09:00 · +2h · 12/30/26 09:00 · none' },
        { key: 'priority', label: 'Priority', kind: 'choice', options: [{ value: '1', label: 'High' }, { value: '2', label: 'Normal' }, { value: '3', label: 'Low' }] }
      ]
    case 'park':
      return [{ key: 'note', label: 'Note', kind: 'text', placeholder: "what's the state? (optional)" }]
    case 'newChat':
      return [
        { key: 'name', label: 'Name', kind: 'text', placeholder: 'e.g. api fix' },
        { key: 'where', label: 'Works in', kind: 'choice', options: [{ value: 'own', label: 'Its own worktree' }, { value: 'same', label: 'This folder' }] },
        { key: 'brief', label: 'Brief', kind: 'multiline', placeholder: briefPlaceholder }
      ]
    case 'newTask':
      return [
        { key: 'title', label: 'Title', kind: 'text' },
        { key: 'kind', label: 'Kind', kind: 'choice', options: [{ value: 'code', label: 'Code' }, { value: 'review', label: 'Review' }, { value: 'email', label: 'Email' }, { value: 'other', label: 'Other' }] },
        { key: 'ticket', label: 'Ticket', kind: 'text', placeholder: 'e.g. PSUP-3200 (optional)' },
        { key: 'repo', label: 'Repo folder (code)', kind: 'text', placeholder: 'leave empty for your last repo' },
        { key: 'base', label: 'Start from branch (code)', kind: 'text', placeholder: "leave empty for the repo's default" },
        { key: 'brief', label: 'Brief (code)', kind: 'multiline', placeholder: briefPlaceholder }
      ]
    case 'handoff':
      return [{ key: 'brief', label: 'Brief', kind: 'multiline', placeholder: 'leave empty and taskdeck writes it from the chat' }]
    default:
      return []
  }
}

/** The engine call a filled-in dialog makes for the selected row, or the first thing missing. */
export function requestFor(kind: DialogKind, values: Record<string, string>, row: RowView | undefined): DialogRequest {
  const value = (key: string): string => (values[key] ?? '').trim()
  const task = row?.taskId ?? ''
  switch (kind) {
    case 'update': {
      const words = value('words') || quickChoices.find((choice) => choice.value === value('quick'))?.words || ''
      return words ? { method: 'task.update', params: { task, words } } : { error: 'Say what happened, or pick one' }
    }
    case 'edit': {
      const params: Record<string, unknown> = { task }
      for (const key of ['title', 'next', 'due']) {
        if (value(key) !== '') {
          params[key] = value(key)
        }
      }
      if (value('priority') !== '') {
        params.priority = Number(value('priority'))
      }
      return { method: 'task.edit', params }
    }
    case 'park':
      return { method: 'task.park', params: { task, note: value('note') } }
    case 'done':
      return { method: 'task.done', params: { task } }
    case 'newChat':
      if (value('name') === '') {
        return { error: 'Give the new chat a name' }
      }
      if (value('brief') === '') {
        return { error: "Write a short brief: goal, what's done, the next action" }
      }
      return { method: 'chat.new', params: { task, name: value('name'), sameWorktree: value('where') === 'same', brief: value('brief') } }
    case 'newTask':
      if (value('title') === '') {
        return { error: 'Give the task a title' }
      }
      if (value('kind') !== 'code') {
        return { method: 'task.new', params: { title: value('title'), kind: value('kind') || 'other', ticket: value('ticket') } }
      }
      return { method: 'task.new', params: { title: value('title'), kind: 'code', ticket: value('ticket'), repo: value('repo'), base: value('base'), brief: value('brief') } }
    case 'handoff':
      return row?.chatId
        ? { method: 'handoff', params: { task, chat: row.chatId, brief: value('brief') } }
        : { method: 'handoff', params: { task, brief: value('brief') } }
    case 'retire':
      return { method: 'chat.retire', params: { task, chat: row?.chatId ?? '' } }
  }
}
