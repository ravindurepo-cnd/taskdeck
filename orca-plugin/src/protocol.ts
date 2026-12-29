/** One line of the home list: a task, or a chat that needs the person under its task. Number is 0 past the ninth row. */
export interface RowView {
  kind: 'task' | 'chat'
  number: number
  taskId: string
  chatId?: string
  taskKind: string
  title: string
  hint: string
  reason: string
  group: string
}

/** One non-empty group of the home list. */
export interface SectionView {
  title: string
  count: number
  rows: RowView[]
}

/** The home list as `taskdeck rpc` sends it in board.get and board.changed. */
export interface BoardView {
  needsYou: number
  problems: string[] | null
  sections: SectionView[]
}

/** One chat on a task's card; surface is where it runs, "orca" or "tmux". */
export interface ChatView {
  id: string
  name: string
  state: string
  status: string
  directory: string
  main: boolean
  retired: boolean
  needsYou: boolean
  surface: string
}

/** The selected task's card, as task.get answers it. */
export interface CardView {
  taskId: string
  title: string
  kind: string
  ticket: string
  why: string
  summary: string
  status: string
  next: string
  due: string
  priority: number
  recent: string[] | null
  chats: ChatView[] | null
}

/** Whether the worker's `taskdeck rpc` process is running, and what to tell the person when not. */
export interface EngineStatus {
  state: 'starting' | 'running' | 'restarting' | 'failed'
  message: string
}

declare module 'orca' {
  interface PluginRequests {
    'taskdeck.call': { input: { method: string; params?: Record<string, unknown> }; output: unknown }
    'taskdeck.status': { input: Record<string, never>; output: { status: EngineStatus; board: BoardView | null } }
  }
  interface PluginPanelEvents {
    'board.changed': BoardView
    'engine.status': EngineStatus
  }
}
