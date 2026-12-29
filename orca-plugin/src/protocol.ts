/** What taskdeck's engine pushes as `board.changed`: only the count matters to the worker. */
export interface BoardView {
  needsYou: number
}

/** The engine's state, as the worker's client sees it. */
export interface EngineStatus {
  state: 'starting' | 'running' | 'restarting' | 'failed'
  message: string
}

/** What `home.open` and `walk.here` answer: the terminal to focus, and words for the person. */
export interface OpenedTab {
  terminal?: string
  message?: string
}
