import type { OrcaWorkerApi } from 'orca/worker'
import { spawn } from 'node:child_process'
import { homedir } from 'node:os'
import { RpcClient } from './rpcclient.ts'
import type { BoardView } from './protocol.ts'

/** The engine methods a panel may call through the worker. */
export const engineMethods = new Set([
  'board.get', 'task.get', 'task.open', 'chat.open', 'chat.new', 'chat.retire', 'chat.restore', 'chat.toggleNeed',
  'chat.move', 'walk.open', 'task.new', 'task.update', 'task.park', 'task.done', 'task.edit', 'task.toggleNeed', 'handoff',
  'assistant.open', 'assistant.clear', 'hint.refresh'
])

/** How long a panel's call may run: slow actions (a handoff writing its brief, a new task's worktree) take a minute or more, and Orca stops waiting for a panel at 120 seconds. */
export const panelCallTimeoutMilliseconds = 110000

/** The key Orca gives this plugin when it is loaded from a development folder. */
const developmentPluginKey = 'local.taskdeck'
const defaultProgram = '~/.local/bin/taskdeck'
const refreshWaitMilliseconds = 500
const workspaceEvents = ['agent.status.changed', 'workspace.changed', 'workspace.created', 'workspace.removed'] as const

let engine: RpcClient | null = null

/** Expands a leading ~ to the home folder. */
export function expandHome(path: string, home: string): string {
  if (path === '~') {
    return home
  }
  return path.startsWith('~/') ? home + path.slice(1) : path
}

/** The engine's environment: the worker's own, with the folders programs are usually installed in ahead of its PATH, since Orca does not start the worker from a login shell. */
export function engineEnvironment(base: Record<string, string | undefined>, home: string): Record<string, string> {
  const environment: Record<string, string> = {}
  for (const [name, value] of Object.entries(base)) {
    if (value !== undefined) {
      environment[name] = value
    }
  }
  const folders = [`${home}/.local/bin`, '/opt/homebrew/bin', '/usr/local/bin', ...(base.PATH ?? '').split(':')]
  environment.PATH = [...new Set(folders.filter((folder) => folder !== ''))].join(':')
  return environment
}

/** What the status bar item says for this many tasks needing the person. */
export function needsYouLabel(count: number): { text: string; tone: 'warning' | 'neutral' } {
  if (count > 0) {
    return { text: `${count.toLocaleString('en-US')} need you`, tone: 'warning' }
  }
  return { text: 'taskdeck', tone: 'neutral' }
}

/** An error the panel receives with a host error code. */
function refusal(message: string): Error & { code: string } {
  return Object.assign(new Error(message), { code: 'invalid_params' })
}

/**
 * Runs `taskdeck rpc --surface orca` for as long as the plugin runs: answers the panel's calls
 * through it, passes each new board to the panels and the status bar, shows its alerts as Orca
 * notifications, and asks it to refresh when Orca reports agent or workspace changes.
 */
export default async function activate(orca: OrcaWorkerApi): Promise<void> {
  const home = process.env.HOME || homedir()
  const setting = await orca.settings.get('taskdeckPath').catch(() => undefined)
  const program = expandHome(typeof setting === 'string' && setting.trim() !== '' ? setting.trim() : defaultProgram, home)
  const client = new RpcClient({ command: program, args: ['rpc', '--surface', 'orca'], environment: engineEnvironment(process.env, home) })
  engine = client
  let lastBoard: BoardView | null = null
  let refreshTimer: ReturnType<typeof setTimeout> | null = null
  let refreshAgain = false

  const askForRefresh = (): void => {
    if (refreshTimer) {
      refreshAgain = true
      return
    }
    client.call('hint.refresh').catch(() => {})
    refreshTimer = setTimeout(() => {
      refreshTimer = null
      if (refreshAgain) {
        refreshAgain = false
        askForRefresh()
      }
    }, refreshWaitMilliseconds)
  }

  client.onStatus((status) => {
    orca.panels.post('engine.status', status)
    if (status.state === 'failed') {
      orca.log(status.message)
    }
  })
  client.onNotification((method, params) => {
    if (method === 'board.changed') {
      lastBoard = params as BoardView
      orca.panels.post('board.changed', lastBoard)
      orca.host.call('statusBar.update', { id: 'needs-you', ...needsYouLabel(lastBoard.needsYou) }).catch((error: Error) => orca.log(error.message))
    } else if (method === 'notify' && orca.host.has('notifications.show')) {
      const { title, body } = params as { title: string; body: string }
      orca.host.call('notifications.show', { title, body }).catch((error: Error) => orca.log(error.message))
    }
  })

  orca.panels.handle('taskdeck.call', (input) => {
    if (!input || !engineMethods.has(input.method)) {
      throw refusal(`taskdeck has no ${input?.method ?? 'such'} action`)
    }
    return client.call(input.method, input.params ?? {}, panelCallTimeoutMilliseconds)
  })
  orca.panels.handle('taskdeck.status', () => ({ status: client.status, board: lastBoard }))
  for (const event of workspaceEvents) {
    orca.events.on(event, askForRefresh)
  }
  orca.commands.register('taskdeck.open', () => {
    const orcaProgram = process.env.ORCA_CLI_COMMAND || 'orca'
    const opener = spawn(orcaProgram, ['plugin', 'open', developmentPluginKey, '--panel', 'home'], { stdio: 'ignore', detached: true })
    opener.on('error', (error: Error) => orca.log(`could not open the panel: ${error.message}`))
    opener.unref()
    return { opened: true }
  })
  client.start()
}

/** Stops the engine before the worker stops. */
export async function deactivate(): Promise<void> {
  const stopping = engine
  engine = null
  await stopping?.stop()
}
