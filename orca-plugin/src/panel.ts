import { panelStyles } from './styles.ts'
import { renderHome, initialState, selectedRow, savedKeys, type PanelState } from './view.ts'
import { keepSelection, moveSelection, rowKey, rowsOf, selectByNumber } from './model.ts'
import { actionForKey, type Action } from './keys.ts'
import { requestFor, type DialogKind } from './dialogs.ts'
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
const root = document.getElementById('root') ?? document.body

/** Draws the state and puts the caret back where the person was typing. */
function render(): void {
  root.innerHTML = renderHome(state)
  if (state.dialog) {
    const field = root.querySelector<HTMLInputElement | HTMLTextAreaElement>(`[data-field="${state.dialog.focus}"]`) ??
      root.querySelector<HTMLInputElement | HTMLTextAreaElement>('[data-field]')
    field?.focus()
    field?.setSelectionRange(field.value.length, field.value.length)
  } else if (state.filtering) {
    const filter = root.querySelector<HTMLInputElement>('#filter')
    filter?.focus()
    filter?.setSelectionRange(filter.value.length, filter.value.length)
  }
  root.querySelector('.row.selected')?.scrollIntoView({ block: 'nearest' })
}

function update(changes: Partial<PanelState>): void {
  const previousTask = state.selectedKey.split('/')[0]
  state = { ...state, ...changes }
  window.localStorage.setItem(savedKeys.selectedKey, state.selectedKey)
  window.localStorage.setItem(savedKeys.showRetired, String(state.showRetired))
  render()
  if (state.selectedKey.split('/')[0] !== previousTask || !state.card) {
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
      if (state.selectedKey.split('/')[0] === taskId) {
        update({ card })
      }
    } catch (error) {
      showMessage((error as Error).message, true)
    }
  }, cardWaitMilliseconds)
}

function showBoard(board: BoardView): void {
  update({ board, selectedKey: keepSelection(state.selectedKey, rowsOf(board, state.filter)) })
  loadCardSoon()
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
  if (event.metaKey || event.ctrlKey || event.altKey) {
    if (state.dialog && event.key === 'Enter') {
      event.preventDefault()
      submitDialog()
    }
    return
  }
  if (state.dialog) {
    if (event.key === 'Escape') {
      event.preventDefault()
      update({ dialog: null })
    } else if (event.key === 'Enter' && !(event.target instanceof HTMLTextAreaElement)) {
      event.preventDefault()
      submitDialog()
    }
    return
  }
  if (state.filtering) {
    if (event.key === 'Escape') {
      event.preventDefault()
      update({ filtering: false, filter: '' })
    } else if (event.key === 'Enter') {
      event.preventDefault()
      update({ filtering: false })
    }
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
    update({ status: { state: 'failed', message: (error as Error).message } })
  }
}

void start()
