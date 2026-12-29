import { chmodSync, mkdtempSync, readFileSync, writeFileSync, existsSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { afterEach, assert, mockHost, mountWorker, test } from 'orca/testing'
import * as main from './worker.ts'
import { engineEnvironment, panelCallTimeoutMilliseconds } from './worker.ts'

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

test('panel calls wait long enough for slow actions, within what Orca allows', () => {
  assert.ok(panelCallTimeoutMilliseconds > 60000 && panelCallTimeoutMilliseconds < 120000, String(panelCallTimeoutMilliseconds))
})

test('gives the engine a full PATH', () => {
  assert.equal(engineEnvironment({ PATH: '/usr/bin' }, '/Users/me').PATH, '/Users/me/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin')
  assert.equal(engineEnvironment({ PATH: '/usr/local/bin:/usr/bin' }, '/Users/me').PATH, '/Users/me/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin')
})

test('relays a panel call to the engine', async () => {
  const { worker } = await mountWithFake()
  const board = (await worker.request('taskdeck.call', { method: 'board.get' })) as { needsYou: number }
  assert.equal(board.needsYou, 1)
  assert.deepEqual(worker.refusals, [])
})

test('refuses a method the engine does not offer', async () => {
  const { worker } = await mountWithFake()
  await assert.rejects(worker.request('taskdeck.call', { method: 'rm -rf' }), (error: Error & { code?: string }) => error.code === 'invalid_params')
})

test('posts a changed board and updates the status bar', async () => {
  const { worker } = await mountWithFake()
  await waitFor(() => worker.posts.some((post) => post.event === 'board.changed'), 'board.changed')
  await waitFor(() => worker.host.callsOf('statusBar.update').length > 0, 'statusBar.update')
  assert.deepEqual(worker.host.callsOf('statusBar.update').at(-1), { id: 'needs-you', text: '1 need you', tone: 'warning' })
  assert.deepEqual(worker.refusals, [])
})

test("asks for a refresh when an agent's status changes, at most twice for a burst", async () => {
  const { worker, log } = await mountWithFake()
  await worker.request('taskdeck.call', { method: 'board.get' })
  const payload = { workspaceId: null, paneKey: 'tab-1:pane-1', state: 'blocked' as const, receivedAt: Date.now() }
  await worker.emit('agent.status.changed', payload)
  await worker.emit('agent.status.changed', payload)
  await worker.emit('workspace.changed', { context: null })
  await waitFor(() => loggedMethods(log).filter((method) => method === 'hint.refresh').length >= 2, 'two refreshes')
  await new Promise((resolve) => setTimeout(resolve, 700))
  assert.equal(loggedMethods(log).filter((method) => method === 'hint.refresh').length, 2)
})

test("shows the engine's alerts through Orca", async () => {
  const { worker } = await mountWithFake({ FAKE_TASKDECK_NOTIFY: '1' })
  await waitFor(() => worker.host.callsOf('notifications.show').length > 0, 'notifications.show')
  assert.deepEqual(worker.host.callsOf('notifications.show'), [{ title: 'Track 860: your move', body: 'Release the hold' }])
  assert.deepEqual(worker.refusals, [])
})

test('answers the last board to a reopened panel', async () => {
  const { worker } = await mountWithFake()
  await waitFor(() => worker.posts.some((post) => post.event === 'board.changed'), 'board.changed')
  const answer = (await worker.request('taskdeck.status', {})) as { status: { state: string }; board: { needsYou: number } | null }
  assert.equal(answer.status.state, 'running')
  assert.equal(answer.board?.needsYou, 1)
})

test('reports a missing taskdeck program', async () => {
  const worker = await mountWorker(main, { host: mockHost({ settings: { taskdeckPath: '/nowhere/taskdeck' } }) })
  mounted = worker
  let status = { state: '', message: '' }
  const deadline = Date.now() + 5000
  while (status.state !== 'failed' && Date.now() < deadline) {
    status = ((await worker.request('taskdeck.status', {})) as { status: { state: string; message: string } }).status
    await new Promise((resolve) => setTimeout(resolve, 20))
  }
  assert.equal(status.state, 'failed')
  assert.equal(status.message, "taskdeck was not found at /nowhere/taskdeck; set the taskdeck program in Orca's plugin settings")
})
