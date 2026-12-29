import type { BoardView, CardView, ChatView, EngineStatus, RowView } from './protocol.ts'
import { fieldsOf, titleOf, type DialogKind } from './dialogs.ts'
import { rowKey, rowsOf } from './model.ts'

/** An open dialog: what it asks for, what the person typed, what is missing, and the field that has focus. */
export interface DialogState {
  kind: DialogKind
  values: Record<string, string>
  error: string
  focus: string
}

/** Everything the panel draws. */
export interface PanelState {
  board: BoardView | null
  status: EngineStatus
  selectedKey: string
  filter: string
  filtering: boolean
  showRetired: boolean
  card: CardView | null
  dialog: DialogState | null
  message: { text: string; isError: boolean } | null
}

/** Where the panel keeps the selected row and the retired-chats toggle between reloads. */
export const savedKeys = { selectedKey: 'taskdeck.selectedKey', showRetired: 'taskdeck.showRetired' }

/** The panel's first state, with the selection and toggle it saved before Orca closed it. */
export function initialState(storage: { getItem(key: string): string | null }): PanelState {
  return {
    board: null,
    status: { state: 'starting', message: 'Starting taskdeck…' },
    selectedKey: storage.getItem(savedKeys.selectedKey) ?? '',
    filter: '',
    filtering: false,
    showRetired: storage.getItem(savedKeys.showRetired) === 'true',
    card: null,
    dialog: null,
    message: null
  }
}

/** Text made safe to place in HTML. */
export function escapeHtml(text: string): string {
  return text.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;').replace(/'/g, '&#39;')
}

/** The selected row, when it is visible. */
export function selectedRow(state: PanelState): RowView | undefined {
  return state.board ? rowsOf(state.board, state.filter).find((row) => rowKey(row) === state.selectedKey) : undefined
}

/** The whole panel as HTML: counts, a banner when taskdeck is not running, the list, the selected task's card, an open dialog and the footer. */
export function renderHome(state: PanelState): string {
  const row = selectedRow(state)
  return [
    '<div class="deck">',
    renderCounts(state.board),
    state.status.state === 'running' ? '' : `<div class="banner ${state.status.state}">${escapeHtml(state.status.message)}</div>`,
    ...(state.board?.problems ?? []).map((problem) => `<div class="banner problem">${escapeHtml(problem)}</div>`),
    state.filtering || state.filter ? `<div class="filter">/ <input id="filter" value="${escapeHtml(state.filter)}" placeholder="type to filter"></div>` : '',
    renderList(state),
    renderCard(state, row),
    state.dialog ? renderDialog(state.dialog, row) : '',
    renderFooter(state, row),
    '</div>'
  ].join('')
}

function renderCounts(board: BoardView | null): string {
  const countOf = (title: string): number => board?.sections.find((section) => section.title === title)?.count ?? 0
  const needsYou = board?.needsYou ?? 0
  return `<header class="counts"><b>taskdeck</b>` +
    `<span class="${needsYou > 0 ? 'attention' : ''}">${needsYou.toLocaleString('en-US')} need you</span>` +
    `<span>${countOf('IN PROGRESS').toLocaleString('en-US')} in progress</span>` +
    `<span>${countOf('PARKED').toLocaleString('en-US')} parked</span>` +
    `<span class="actions"><button data-action="a">+ New task</button><button data-action="c">✦ Ask</button></span></header>`
}

function renderList(state: PanelState): string {
  if (!state.board) {
    return '<main class="list"><p class="muted">Loading your tasks…</p></main>'
  }
  const visible = new Set(rowsOf(state.board, state.filter).map(rowKey))
  const sections = state.board.sections.map((section) => {
    const rows = section.rows.filter((row) => visible.has(rowKey(row)))
    if (rows.length === 0) {
      return ''
    }
    return `<h2>${escapeHtml(section.title)} · ${section.count.toLocaleString('en-US')}</h2>` +
      rows.map((row) => renderRow(row, rowKey(row) === state.selectedKey)).join('')
  }).join('')
  return `<main class="list">${sections || '<p class="muted">Nothing here. Press a to add a task.</p>'}</main>`
}

function renderRow(row: RowView, selected: boolean): string {
  const classes = ['row', row.kind === 'chat' ? 'chat' : '', selected ? 'selected' : ''].filter(Boolean).join(' ')
  const kind = row.kind === 'task' ? escapeHtml(row.taskKind.toUpperCase()) : ''
  const title = row.kind === 'chat' ? `└ ${escapeHtml(row.title)}` : escapeHtml(row.title)
  return `<div class="${classes}" data-key="${escapeHtml(rowKey(row))}">` +
    `<span class="number">${row.number > 0 ? row.number : ''}</span><span class="kind">${kind}</span>` +
    `<span class="title">${title}</span><span class="hint">${escapeHtml(row.hint)}</span>` +
    `<span class="reason">${escapeHtml(row.reason)}</span></div>`
}

function renderCard(state: PanelState, row: RowView | undefined): string {
  const card = state.card
  if (!row || !card || card.taskId !== row.taskId) {
    return row ? '<section class="card"><p class="muted">Loading…</p></section>' : ''
  }
  const field = (label: string, value: string): string => value ? `<div class="field"><span>${label}</span><span>${escapeHtml(value)}</span></div>` : ''
  const chats = card.chats ?? []
  const shown = chats.filter((chat) => state.showRetired || !chat.retired)
  const retired = chats.length - shown.length
  const chatList = chats.length > 1 || retired > 0
    ? `<h3>Chats</h3><ul class="chats">${shown.map(renderChat).join('')}</ul>` +
      (retired > 0 ? `<p class="muted">+ ${retired.toLocaleString('en-US')} retired · v to show</p>` : '')
    : ''
  return `<section class="card"><h3 class="title">${escapeHtml(card.title)}</h3>` +
    `<p class="why">${escapeHtml(card.why)}</p>` +
    field('Status', card.status) + field('Next', card.next) + field('Due', card.due) + field('Ticket', card.ticket) +
    chatList +
    (card.summary ? `<h3>Summary</h3><p>${escapeHtml(card.summary)}</p>` : '') +
    ((card.recent ?? []).length > 0 ? `<h3>Recent</h3><ul class="recent">${(card.recent ?? []).map((line) => `<li>${escapeHtml(line)}</li>`).join('')}</ul>` : '') +
    renderButtons(row) + '</section>'
}

function renderChat(chat: ChatView): string {
  const dot = chat.needsYou ? '●' : chat.state === 'working' ? '◐' : '○'
  const tone = chat.needsYou ? 'attention' : chat.state === 'working' ? 'working' : 'muted'
  const name = escapeHtml(chat.name) + (chat.main ? ' (main)' : '') + (chat.retired ? ' (retired)' : '')
  return `<li><span class="${tone}">${dot}</span> ${name} <span class="place">${chat.surface === 'orca' ? 'in Orca' : 'in terminal'}</span>` +
    `<span class="muted"> ${escapeHtml(chat.status)}</span></li>`
}

function renderButtons(row: RowView): string {
  const buttons: [string, string][] = row.kind === 'chat'
    ? [['Enter', 'Open chat'], ['m', 'Move here'], ['w', 'Walk through'], ['n', 'Done with it'], ['h', 'Hand off'], ['x', 'Retire'],
      ['s', 'New chat']]
    : [['Enter', row.taskKind === 'code' ? 'Open chat' : 'Update'], ['u', 'Update'], ['n', 'Needs me'], ['s', 'New chat'], ['h', 'Hand off'],
      ['e', 'Details'], ['p', 'Park'], ['d', 'Done'], ['m', 'Move here'], ...(row.taskKind === 'code' ? [['w', 'Walk through']] as [string, string][] : [])]
  return `<div class="buttons">${buttons.map(([key, label], index) =>
    `<button class="${index === 0 ? 'primary' : ''}" data-action="${key}">${escapeHtml(label)}</button>`).join('')}</div>`
}

function renderDialog(dialog: DialogState, row: RowView | undefined): string {
  const fields = fieldsOf(dialog.kind).map((field) => {
    const value = dialog.values[field.key] ?? ''
    const label = `<label>${escapeHtml(field.label)}</label>`
    if (field.kind === 'choice') {
      return `<div class="input">${label}<div class="choices">${(field.options ?? []).map((option) =>
        `<button class="${value === option.value ? 'chosen' : ''}" data-choice="${field.key}" data-value="${escapeHtml(option.value)}">${escapeHtml(option.label)}</button>`).join('')}</div></div>`
    }
    const placeholder = escapeHtml(field.placeholder ?? '')
    return field.kind === 'multiline'
      ? `<div class="input">${label}<textarea data-field="${field.key}" rows="5" placeholder="${placeholder}">${escapeHtml(value)}</textarea></div>`
      : `<div class="input">${label}<input data-field="${field.key}" value="${escapeHtml(value)}" placeholder="${placeholder}"></div>`
  }).join('')
  const subject = row ? `<p class="muted">${escapeHtml(row.title)}</p>` : ''
  const submitLabel = dialog.kind === 'done' ? 'Archive' : dialog.kind === 'retire' ? 'Retire' : 'Save'
  return `<div class="overlay"><div class="dialog"><h3>${escapeHtml(titleOf(dialog.kind))}</h3>${subject}${fields}` +
    (dialog.error ? `<p class="error">${escapeHtml(dialog.error)}</p>` : '') +
    `<div class="buttons"><button data-dialog="cancel">Cancel</button><button class="primary" data-dialog="submit">${submitLabel}</button></div></div></div>`
}

function renderFooter(state: PanelState, row: RowView | undefined): string {
  if (state.message) {
    return `<footer class="${state.message.isError ? 'error' : 'success'}">${escapeHtml(state.message.text)}</footer>`
  }
  const hints = state.dialog
    ? 'tab next field · ⏎ save · esc cancel'
    : state.filtering
      ? 'type to filter · ⏎ keep · esc clear'
      : row?.kind === 'chat'
        ? '↑↓ move · 1-9 pick · ⏎ open chat · m move here · n done with it · x retire · h hand off · s new chat · / search'
        : '↑↓ move · 1-9 pick · ⏎ open · u update · e details · p park · d done · n needs me · s new chat · h hand off · m move here · a new · c ask · / search · r refresh'
  return `<footer>${hints}</footer>`
}
