import type { OrcaWorkerApi } from 'orca/worker'
import { homedir } from 'node:os'
import { RpcClient } from './rpcclient.ts'
import type { BoardView, OpenedTab } from './protocol.ts'

const defaultProgram = '~/.local/bin/taskdeck'
const refreshWaitMilliseconds = 500
const workspaceEvents = ['agent.status.changed', 'workspace.changed', 'workspace.created', 'workspace.removed'] as const

/** Added to every alert: an Orca alert cannot be clicked through to taskdeck, so it names the shortcut. */
export const alertHint = ' · ⌘⇧H for taskdeck'

/** How long a shortcut waits for taskdeck to find or open a tab. */
export const shortcutTimeoutMilliseconds = 30000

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

/**
 * Runs `taskdeck rpc --surface orca` for as long as the plugin runs: keeps the status bar's count,
 * shows taskdeck's alerts, asks for a refresh when Orca reports agent or workspace changes, and
 * answers the two shortcuts by asking taskdeck for a tab (the home, or the focused worktree's
 * walkthrough) and focusing it, so its keys work at once.
 */
export default async function activate(orca: OrcaWorkerApi): Promise<void> {
  const home = process.env.HOME || homedir()
  const setting = await orca.settings.get('taskdeckPath').catch(() => undefined)
  const program = expandHome(typeof setting === 'string' && setting.trim() !== '' ? setting.trim() : defaultProgram, home)
  const client = new RpcClient({ command: program, args: ['rpc', '--surface', 'orca'], environment: engineEnvironment(process.env, home) })
  engine = client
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

  const tell = async (body: string): Promise<void> => {
    orca.log(body)
    await orca.host.call('notifications.show', { title: 'taskdeck', body }).catch(() => {})
  }

  const focus = async (opened: OpenedTab): Promise<void> => {
    if (!opened.terminal) {
      await tell(opened.message || 'taskdeck found no tab to show')
      return
    }
    await orca.host.call('terminal.focus', { terminalId: opened.terminal })
  }

  client.onStatus((status) => {
    if (status.state === 'failed') {
      orca.log(status.message)
    }
  })
  client.onNotification((method, params) => {
    if (method === 'board.changed') {
      const board = params as BoardView
      orca.host.call('statusBar.update', { id: 'needs-you', ...needsYouLabel(board.needsYou) }).catch((error: Error) => orca.log(error.message))
    } else if (method === 'notify' && orca.host.has('notifications.show')) {
      const { title, body } = params as { title: string; body: string }
      orca.host.call('notifications.show', { title, body: body + alertHint }).catch((error: Error) => orca.log(error.message))
    }
  })
  for (const event of workspaceEvents) {
    orca.events.on(event, askForRefresh)
  }
  orca.commands.register('taskdeck.home', async () => {
    try {
      await focus((await client.call('home.open', {}, shortcutTimeoutMilliseconds)) as OpenedTab)
    } catch (error) {
      await tell((error as Error).message)
    }
  })
  orca.commands.register('taskdeck.walk', async () => {
    try {
      const context = await orca.host.call('workspace.readContext', {})
      if (!context?.workspaceId) {
        await tell('Open a worktree first; then ⌘⇧W walks through its chat')
        return
      }
      const listing = await orca.host.call('workspace.list', {})
      const workspace = listing.workspaces.find((candidate) => candidate.id === context.workspaceId)
      if (!workspace) {
        await tell('Orca did not say where this worktree is; try again in a moment')
        return
      }
      await focus((await client.call('walk.here', { path: workspace.path }, shortcutTimeoutMilliseconds)) as OpenedTab)
    } catch (error) {
      await tell((error as Error).message)
    }
  })
  client.start()
}

/** Stops the engine before the worker stops. */
export async function deactivate(): Promise<void> {
  const stopping = engine
  engine = null
  await stopping?.stop()
}
