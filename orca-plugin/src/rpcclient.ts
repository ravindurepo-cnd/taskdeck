import { spawn, type ChildProcess } from 'node:child_process'
import type { EngineStatus } from './protocol.ts'

/** How to start the engine: the program, its arguments and environment, and the waits between restarts (the last one repeats). */
export interface RpcClientOptions {
  command: string
  args: string[]
  environment: Record<string, string>
  restartDelaysMilliseconds?: number[]
}

/** A call waiting for its answer. */
interface PendingCall {
  resolve: (value: unknown) => void
  reject: (error: Error) => void
  timer: ReturnType<typeof setTimeout>
}

type NotificationHandler = (method: string, params: unknown) => void
type StatusHandler = (status: EngineStatus) => void

const defaultRestartDelays = [1000, 2000, 4000, 8000, 16000, 30000]
const steadyRunMilliseconds = 60000
const stopWaitMilliseconds = 2000

/**
 * Runs `taskdeck rpc` and talks to it in JSON lines: calls answered by id, notifications it
 * pushes, and a restart after it exits, waiting longer each time until a run lasts a minute. A
 * program that cannot be found is reported once and not restarted. A write to an engine that is
 * exiting is dropped; its calls fail when it closes.
 */
export class RpcClient {
  options: RpcClientOptions
  child: ChildProcess | null = null
  pending = new Map<number, PendingCall>()
  nextId = 1
  buffer = ''
  lastError = ''
  status: EngineStatus = { state: 'starting', message: 'Starting taskdeck…' }
  notificationHandlers = new Set<NotificationHandler>()
  statusHandlers = new Set<StatusHandler>()
  restartAttempt = 0
  restartTimer: ReturnType<typeof setTimeout> | null = null
  startedAt = 0
  stopped = false

  constructor(options: RpcClientOptions) {
    this.options = options
  }

  start(): void {
    this.stopped = false
    this.launch()
  }

  call(method: string, params: Record<string, unknown> = {}, timeoutMilliseconds = 30000): Promise<unknown> {
    const child = this.child
    if (!child || !child.stdin) {
      return Promise.reject(new Error(this.status.message || 'taskdeck is not running'))
    }
    const id = this.nextId++
    return new Promise((resolve, reject) => {
      const timer = setTimeout(() => {
        this.pending.delete(id)
        reject(new Error(`taskdeck took too long to answer ${method}`))
      }, timeoutMilliseconds)
      this.pending.set(id, { resolve, reject, timer })
      child.stdin?.write(JSON.stringify({ id, method, params }) + '\n')
    })
  }

  onNotification(handler: NotificationHandler): () => void {
    this.notificationHandlers.add(handler)
    return () => this.notificationHandlers.delete(handler)
  }

  onStatus(handler: StatusHandler): () => void {
    this.statusHandlers.add(handler)
    return () => this.statusHandlers.delete(handler)
  }

  stop(): Promise<void> {
    this.stopped = true
    if (this.restartTimer) {
      clearTimeout(this.restartTimer)
      this.restartTimer = null
    }
    const child = this.child
    if (!child) {
      return Promise.resolve()
    }
    return new Promise((resolve) => {
      const killer = setTimeout(() => child.kill(), stopWaitMilliseconds)
      child.once('close', () => {
        clearTimeout(killer)
        resolve()
      })
      child.stdin?.end()
    })
  }

  launch(): void {
    this.buffer = ''
    this.lastError = ''
    const child = spawn(this.options.command, this.options.args, { env: this.options.environment, stdio: ['pipe', 'pipe', 'pipe'] })
    this.child = child
    child.on('spawn', () => {
      this.startedAt = Date.now()
      this.setStatus({ state: 'running', message: '' })
    })
    child.on('error', (error: Error & { code?: string }) => {
      if (child !== this.child) {
        return
      }
      const message = error.code === 'ENOENT'
        ? `taskdeck was not found at ${this.options.command}; set the taskdeck program in Orca's plugin settings`
        : `taskdeck could not start: ${error.message}`
      this.child = null
      this.rejectAll(message)
      this.setStatus({ state: 'failed', message })
    })
    child.stdin?.on('error', () => {})
    child.stdout?.setEncoding('utf8')
    child.stdout?.on('data', (chunk: string) => this.read(chunk))
    child.stderr?.setEncoding('utf8')
    child.stderr?.on('data', (chunk: string) => {
      const lines = chunk.trim().split('\n').filter((line) => line.trim() !== '')
      this.lastError = lines[lines.length - 1] ?? this.lastError
    })
    child.on('close', (code: number | null) => this.closed(child, code))
  }

  closed(child: ChildProcess, code: number | null): void {
    if (child !== this.child) {
      return
    }
    this.child = null
    const detail = code !== 0 && this.lastError ? `: ${this.lastError}` : ''
    this.rejectAll(`taskdeck stopped${detail}`)
    if (this.stopped) {
      return
    }
    if (Date.now() - this.startedAt >= steadyRunMilliseconds) {
      this.restartAttempt = 0
    }
    const delays = this.options.restartDelaysMilliseconds ?? defaultRestartDelays
    const delay = delays[Math.min(this.restartAttempt, delays.length - 1)]
    this.restartAttempt++
    this.setStatus({ state: 'restarting', message: `taskdeck stopped${detail}; starting it again…` })
    this.restartTimer = setTimeout(() => {
      this.restartTimer = null
      if (!this.stopped) {
        this.launch()
      }
    }, delay)
  }

  read(chunk: string): void {
    this.buffer += chunk
    let newline = this.buffer.indexOf('\n')
    while (newline >= 0) {
      const line = this.buffer.slice(0, newline).trim()
      this.buffer = this.buffer.slice(newline + 1)
      if (line !== '') {
        this.receive(line)
      }
      newline = this.buffer.indexOf('\n')
    }
  }

  receive(line: string): void {
    let message: { id?: number | null; result?: unknown; error?: { message?: string }; method?: string; params?: unknown }
    try {
      message = JSON.parse(line)
    } catch {
      return
    }
    if (typeof message.id === 'number') {
      const waiting = this.pending.get(message.id)
      if (!waiting) {
        return
      }
      this.pending.delete(message.id)
      clearTimeout(waiting.timer)
      if (message.error) {
        waiting.reject(new Error(message.error.message ?? 'taskdeck refused the request'))
      } else {
        waiting.resolve(message.result)
      }
      return
    }
    if (typeof message.method === 'string') {
      for (const handler of [...this.notificationHandlers]) {
        handler(message.method, message.params)
      }
    }
  }

  rejectAll(message: string): void {
    for (const [id, waiting] of this.pending) {
      clearTimeout(waiting.timer)
      waiting.reject(new Error(message))
      this.pending.delete(id)
    }
  }

  setStatus(status: EngineStatus): void {
    this.status = status
    for (const handler of [...this.statusHandlers]) {
      handler(status)
    }
  }
}
