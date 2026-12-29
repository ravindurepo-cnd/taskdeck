import { chmodSync, mkdtempSync, readFileSync, writeFileSync, existsSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { afterEach, assert, mockHost, mountWorker, test } from 'orca/testing'
import * as main from './worker.ts'
import { engineEnvironment } from './worker.ts'

const fakeTaskdeck = fileURLToPath(new URL('../test/fake-taskdeck.mjs', import.meta.url))

/** An executable that runs the stand-in taskdeck, and the file it logs each method to. */
function fakeProgram(): { program: string; log: string } {
  const folder = mkdtempSync(join(tmpdir(), 'taskdeck-worker-'))
  const program = join(folder, 'taskdeck')
  writeFileSync(program, `#!/bin/sh\nexec "${process.execPath}" "${fakeTaskdeck}" "$@"\n`)
  chmodSync(program, 0o755)
  return { program, log: join(folder, 'methods.log') }
}

async function waitFor(condition: () => boolean, what: string): Promise<void> {
  const deadline = Date.now() + 5000
  while (!condition()) {
    if (Date.now() > deadline) {
      throw new Error('timed out waiting for ' + what)
    }
    await new Promise((resolve) => setTimeout(resolve, 20))
  }
}

function loggedMethods(log: string): string[] {
  return existsSync(log) ? readFileSync(log, 'utf8').trim().split('\n').filter(Boolean) : []
}

let mounted: { deactivate(): Promise<void> } | null = null

afterEach(async () => {
  await mounted?.deactivate()
  mounted = null
})

async function mountWithFake(environment: Record<string, string> = {}) {
  const { program, log } = fakeProgram()
  process.env.FAKE_TASKDECK_LOG = log
  delete process.env.FAKE_TASKDECK_NOTIFY
  Object.assign(process.env, environment)
  const worker = await mountWorker(main, { host: mockHost({ settings: { taskdeckPath: program } }) })
  mounted = worker
  return { worker, log }
}

test('gives the engine a full PATH', () => {
  assert.equal(engineEnvironment({ PATH: '/usr/bin' }, '/Users/me').PATH, '/Users/me/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin')
  assert.equal(engineEnvironment({ PATH: '/usr/local/bin:/usr/bin' }, '/Users/me').PATH, '/Users/me/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin')
})

test('status bar shows the count', async () => {
  const { worker } = await mountWithFake()
  await waitFor(() => worker.host.callsOf('statusBar.update').length > 0, 'statusBar.update')
  assert.deepEqual(worker.host.callsOf('statusBar.update').at(-1), { id: 'needs-you', text: '1 need you', tone: 'warning' })
  assert.deepEqual(worker.refusals, [])
})

test('the status bar item and the home shortcut run the home command', () => {
  const manifest = JSON.parse(readFileSync(new URL('../orca-plugin.json', import.meta.url), 'utf8'))
  assert.equal(manifest.contributes.statusBarItems[0].command, 'taskdeck.home')
  assert.deepEqual(manifest.contributes.keybindings, [
    { command: 'taskdeck.home', key: 'Mod+Shift+H' },
    { command: 'taskdeck.walk', key: 'Mod+Shift+W', when: 'workspace' }
  ])
  assert.equal(manifest.contributes.panels, undefined)
})

test("asks for a refresh when an agent's status changes, at most twice for a burst", async () => {
  const { worker, log } = await mountWithFake()
  await waitFor(() => worker.host.callsOf('statusBar.update').length > 0, 'the engine')
  const payload = { workspaceId: null, paneKey: 'tab-1:pane-1', state: 'blocked' as const, receivedAt: Date.now() }
  await worker.emit('agent.status.changed', payload)
  await worker.emit('agent.status.changed', payload)
  await worker.emit('workspace.changed', { context: null })
  await waitFor(() => loggedMethods(log).filter((method) => method === 'hint.refresh').length >= 2, 'two refreshes')
  await new Promise((resolve) => setTimeout(resolve, 700))
  assert.equal(loggedMethods(log).filter((method) => method === 'hint.refresh').length, 2)
})

test('alerts name the shortcut', async () => {
  const { worker } = await mountWithFake({ FAKE_TASKDECK_NOTIFY: '1' })
  await waitFor(() => worker.host.callsOf('notifications.show').length > 0, 'notifications.show')
  assert.deepEqual(worker.host.callsOf('notifications.show'), [{ title: 'Track 860: your move', body: 'Release the hold · ⌘⇧H for taskdeck' }])
})

test('home command focuses the home tab', async () => {
  const { worker, log } = await mountWithFake()
  worker.host.respond('terminal.focus', { focused: true })
  await worker.command('taskdeck.home')
  assert.deepEqual(worker.host.callsOf('terminal.focus'), [{ terminalId: 'term_home' }])
  assert.ok(loggedMethods(log).includes('home.open'))
  assert.deepEqual(worker.refusals, [])
})

test('walk command focuses the walkthrough of the focused worktree', async () => {
  const { worker, log } = await mountWithFake()
  worker.host.respond('workspace.readContext', { workspaceId: 'w1', branch: 'track', displayName: 'Track 860', terminals: [] })
  worker.host.respond('workspace.list', {
    workspaces: [{ id: 'w1', kind: 'worktree', name: 'Track 860', path: '/w/track', branch: 'track', hostId: 'local' }],
    truncated: false
  })
  worker.host.respond('terminal.focus', { focused: true })
  await worker.command('taskdeck.walk')
  assert.ok(loggedMethods(log).includes('walk.here /w/track'), loggedMethods(log).join(', '))
  assert.deepEqual(worker.host.callsOf('terminal.focus'), [{ terminalId: 'term_walk' }])
  assert.deepEqual(worker.refusals, [])
})

test('walk command outside a worktree says what to do', async () => {
  const { worker, log } = await mountWithFake()
  worker.host.respond('workspace.readContext', null)
  await worker.command('taskdeck.walk')
  assert.ok(!loggedMethods(log).some((method) => method.startsWith('walk.here')))
  assert.deepEqual(worker.host.callsOf('notifications.show').at(-1), { title: 'taskdeck', body: 'Open a worktree first; then ⌘⇧W walks through its chat' })
})

test('a missing taskdeck says where to set it', async () => {
  const worker = await mountWorker(main, { host: mockHost({ settings: { taskdeckPath: '/nowhere/taskdeck' } }) })
  mounted = worker
  await worker.command('taskdeck.home')
  assert.deepEqual(worker.host.callsOf('notifications.show').at(-1), {
    title: 'taskdeck',
    body: "taskdeck was not found at /nowhere/taskdeck; set the taskdeck program in Orca's plugin settings"
  })
})
