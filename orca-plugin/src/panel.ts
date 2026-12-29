import { panelStyles } from './styles.ts'
import { renderHome, initialState, selectedRow, savedKeys, type PanelState } from './view.ts'
import { keepSelection, moveSelection, rowKey, rowsOf, selectByNumber } from './model.ts'
import { actionForKey, type Action } from './keys.ts'
import { requestFor, type DialogKind } from './dialogs.ts'
import { routeKey, shouldLoadCard } from './panelrules.ts'
import type { BoardView, CardView, EngineStatus } from './protocol.ts'

/** The part of Orca's frame API the panel uses. */
interface FrameApi {
  plugin: {
    request(name: string, input?: unknown, options?: { timeoutMs?: number }): Promise<unknown>
    on(event: string, handler: (payload: unknown) => void): { dispose(): void }
  }
}

const orcaFrame = (window as unknown as { orca: FrameApi }).orca
const actionTimeoutMilliseconds = 120000
const cardWaitMilliseconds = 150
const messageMilliseconds = 4000
const doubleClickMilliseconds = 400

let state: PanelState = initialState(window.localStorage)
let cardTimer: ReturnType<typeof setTimeout> | null = null
let messageTimer: ReturnType<typeof setTimeout> | null = null
let lastClick = { key: '', at: 0 }
let cardFailedFor = ''
let scrolledTo = ''
let dialogJustOpened = false
const root = document.getElementById('root') ?? document.body

/** The selector that finds the same control again after the panel is redrawn. */
function selectorOf(element: Element | null): string {
  if (!(element instanceof HTMLElement) || !root.contains(element)) {
    return ''
  }
  const data = element.dataset
  if (data.field) {
    return `[data-field="${data.field}"]`
  }
  if (data.choice) {
    return `[data-choice="${data.choice}"][data-value="${CSS.escape(data.value ?? '')}"]`
  }
  if (data.dialog) {
    return `[data-dialog="${data.dialog}"]`
  }
  if (data.action) {
    return `[data-action="${CSS.escape(data.action)}"]`
  }
  return element.id === 'filter' ? '#filter' : ''
}

/** Draws the state, keeping focus, the caret and a text box's scroll where the person left them; the list scrolls only when the selection moves. */
function render(): void {
  const active = document.activeElement
  const selector = selectorOf(active)
  const text = active instanceof HTMLInputElement || active instanceof HTMLTextAreaElement ? active : null
  const caret = text ? [text.selectionStart ?? 0, text.selectionEnd ?? 0] : null
  const textScroll = text ? text.scrollTop : 0
  root.innerHTML = renderHome(state)
  let target = selector ? root.querySelector<HTMLElement>(selector) : null
  let caretAtEnd = false
  if (!target && state.dialog && dialogJustOpened) {
    target = root.querySelector<HTMLElement>('[data-field]')
    caretAtEnd = true
  }
  if (!target && state.filtering) {
    target = root.querySelector<HTMLElement>('#filter')
    caretAtEnd = true
  }
  dialogJustOpened = false
  target?.focus()
  if (target instanceof HTMLInputElement || target instanceof HTMLTextAreaElement) {
    const [start, end] = caretAtEnd || !caret ? [target.value.length, target.value.length] : caret
    target.setSelectionRange(start, end)
    target.scrollTop = textScroll
  }
  if (state.selectedKey !== scrolledTo) {
    root.querySelector('.row.selected')?.scrollIntoView({ block: 'nearest' })
    scrolledTo = state.selectedKey
  }
}

function taskOf(key: string): string {
  return key.split('/')[0]
}

function update(changes: Partial<PanelState>): void {
  const previousTask = taskOf(state.selectedKey)
  state = { ...state, ...changes }
  window.localStorage.setItem(savedKeys.selectedKey, state.selectedKey)
  window.localStorage.setItem(savedKeys.showRetired, String(state.showRetired))
  render()
  const taskId = taskOf(state.selectedKey)
  if (shouldLoadCard({ taskId, previousTaskId: previousTask, hasCard: state.card?.taskId === taskId,
    running: state.status.state === 'running', failedTaskId: cardFailedFor })) {
    loadCardSoon()
  }
}

function showMessage(text: string, isError: boolean): void {
  if (messageTimer) {
    clearTimeout(messageTimer)
  }
  update({ message: { text, isError } })
  messageTimer = setTimeout(() => update({ message: null }), messageMilliseconds)
}

function call(method: string, params: Record<string, unknown>): Promise<unknown> {
  return orcaFrame.plugin.request('taskdeck.call', { method, params }, { timeoutMs: actionTimeoutMilliseconds })
}

async function runAction(method: string, params: Record<string, unknown>): Promise<void> {
  try {
    const result = await call(method, params) as { message?: string } | null
    if (result?.message) {
      showMessage(result.message, false)
    }
    if (method !== 'hint.refresh') {
      call('hint.refresh', {}).catch(() => {})
    }
  } catch (error) {
    showMessage((error as Error).message, true)
  }
}

function loadCardSoon(): void {
  if (cardTimer) {
    clearTimeout(cardTimer)
  }
  cardTimer = setTimeout(async () => {
    const taskId = state.selectedKey.split('/')[0]
    if (!taskId) {
      return
    }
    try {
      const card = await call('task.get', { task: taskId }) as CardView
      cardFailedFor = ''
      if (taskOf(state.selectedKey) === taskId) {
        update({ card })
      }
    } catch (error) {
      cardFailedFor = taskId
      showMessage((error as Error).message, true)
    }
  }, cardWaitMilliseconds)
}

function showBoard(board: BoardView): void {
  cardFailedFor = ''
  update({ board, selectedKey: keepSelection(state.selectedKey, rowsOf(board, state.filter)) })
  if (state.status.state === 'running') {
    loadCardSoon()
  }
}

function openDialog(kind: DialogKind): void {
  const values: Record<string, string> = {}
  if (kind === 'edit' && state.card) {
    values.title = state.card.title
    values.next = state.card.next
    values.priority = String(state.card.priority || 2)
  }
  if (kind === 'newChat') {
    values.where = 'own'
  }
  if (kind === 'newTask') {
    values.kind = 'other'
  }
  dialogJustOpened = true
  update({ dialog: { kind, values, error: '', focus: '' } })
}

function submitDialog(): void {
  const dialog = state.dialog
  if (!dialog) {
    return
  }
  const request = requestFor(dialog.kind, dialog.values, selectedRow(state))
  if ('error' in request) {
    update({ dialog: { ...dialog, error: request.error } })
    return
  }
  update({ dialog: null, message: { text: 'working…', isError: false } })
  void runAction(request.method, request.params)
}

function perform(action: Action): void {
  const rows = state.board ? rowsOf(state.board, state.filter) : []
  switch (action.kind) {
    case 'move':
      update({ selectedKey: moveSelection(state.selectedKey, rows, action.step) })
      return
    case 'number': {
      const key = selectByNumber(rows, action.number)
      if (key) {
        update({ selectedKey: key })
      }
      return
    }
    case 'call':
      showMessage('working…', false)
      void runAction(action.method, action.params)
      return
    case 'dialog':
      openDialog(action.dialog)
      return
    case 'filter':
      update({ filtering: true })
      return
    case 'toggleRetired':
      update({ showRetired: !state.showRetired })
      return
  }
}

function handleKey(event: KeyboardEvent): void {
  const target = event.target instanceof HTMLElement ? event.target : null
  const route = routeKey({ key: event.key, targetTag: target?.tagName ?? 'BODY', inDialog: state.dialog !== null,
    modified: event.metaKey || event.ctrlKey || event.altKey })
  switch (route) {
    case 'cancel':
      event.preventDefault()
      update({ dialog: null })
      return
    case 'submit':
      event.preventDefault()
      submitDialog()
      return
    case 'keep-filter':
      event.preventDefault()
      target?.blur()
      update({ filtering: false })
      return
    case 'clear-filter':
      event.preventDefault()
      target?.blur()
      update({ filtering: false, filter: '' })
      return
    case 'action':
      break
    default:
      return
  }
  if (event.key === 'Escape') {
    update({ filter: '', message: null })
    return
  }
  const action = actionForKey(event.key, selectedRow(state))
  if (action.kind !== 'none') {
    event.preventDefault()
    perform(action)
  }
}

function handleFocus(event: FocusEvent): void {
  if (event.target instanceof HTMLElement && event.target.id === 'filter' && !state.filtering) {
    update({ filtering: true })
  }
}

function handleInput(event: Event): void {
  const target = event.target as HTMLInputElement | HTMLTextAreaElement
  if (target.id === 'filter') {
    state = { ...state, filter: target.value }
    const rows = state.board ? rowsOf(state.board, state.filter) : []
    update({ selectedKey: keepSelection(state.selectedKey, rows) })
    return
  }
  const key = target.dataset.field
  if (key && state.dialog) {
    state = { ...state, dialog: { ...state.dialog, values: { ...state.dialog.values, [key]: target.value }, focus: key } }
  }
}

function handleClick(event: MouseEvent): void {
  const target = (event.target as HTMLElement).closest<HTMLElement>('[data-key], [data-action], [data-choice], [data-dialog]')
  if (!target) {
    return
  }
  if (target.dataset.dialog) {
    if (target.dataset.dialog === 'cancel') {
      update({ dialog: null })
    } else {
      submitDialog()
    }
    return
  }
  if (target.dataset.choice && state.dialog) {
    const values = { ...state.dialog.values, [target.dataset.choice]: target.dataset.value ?? '' }
    update({ dialog: { ...state.dialog, values, focus: target.dataset.choice } })
    return
  }
  if (target.dataset.action) {
    perform(actionForKey(target.dataset.action, selectedRow(state)))
    return
  }
  const key = target.dataset.key ?? ''
  const now = Date.now()
  const again = key === state.selectedKey || (key === lastClick.key && now - lastClick.at < doubleClickMilliseconds)
  lastClick = { key, at: now }
  update({ selectedKey: key })
  if (again) {
    perform(actionForKey('Enter', selectedRow(state)))
  }
}

async function start(): Promise<void> {
  const style = document.createElement('style')
  style.textContent = panelStyles
  document.head.appendChild(style)
  render()
  document.addEventListener('keydown', handleKey)
  document.addEventListener('input', handleInput)
  document.addEventListener('click', handleClick)
  document.addEventListener('focusin', handleFocus)
  orcaFrame.plugin.on('board.changed', (board) => showBoard(board as BoardView))
  orcaFrame.plugin.on('engine.status', (status) => update({ status: status as EngineStatus }))
  try {
    const saved = await orcaFrame.plugin.request('taskdeck.status', {}) as { status: EngineStatus; board: BoardView | null }
    update({ status: saved.status })
    if (saved.board) {
      showBoard(saved.board)
    }
    showBoard(await call('board.get', {}) as BoardView)
  } catch (error) {
    showMessage((error as Error).message, true)
  }
}

void start()
