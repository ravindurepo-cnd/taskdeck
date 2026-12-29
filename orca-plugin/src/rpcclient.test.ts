import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import { test } from 'node:test'
import { RpcClient } from './rpcclient.ts'
import type { EngineStatus } from './protocol.ts'

const fakeTaskdeck = fileURLToPath(new URL('../test/fake-taskdeck.mjs', import.meta.url))

function fakeClient(restartDelaysMilliseconds: number[] = [10]): RpcClient {
  return new RpcClient({ command: process.execPath, args: [fakeTaskdeck], environment: { PATH: process.env.PATH ?? '' }, restartDelaysMilliseconds })
}

function nextStatus(client: RpcClient, state: EngineStatus['state']): Promise<EngineStatus> {
  return new Promise((resolve) => {
    const stop = client.onStatus((status) => {
      if (status.state === state) {
        stop()
        resolve(status)
      }
    })
  })
}

test('answers a call by its id', async () => {
  const client = fakeClient()
  client.start()
  const [first, second] = await Promise.all([client.call('echo', { word: 'one' }), client.call('echo', { word: 'two' })])
  assert.deepEqual(first, { word: 'one' })
  assert.deepEqual(second, { word: 'two' })
  await client.stop()
})

test('passes pushed notifications to the handler', async () => {
  const client = fakeClient()
  const pushed = new Promise<[string, unknown]>((resolve) => {
    client.onNotification((method, params) => resolve([method, params]))
  })
  client.start()
  const [method, params] = await pushed
  assert.equal(method, 'board.changed')
  assert.equal((params as { needsYou: number }).needsYou, 1)
  await client.stop()
})

test("rejects a call the engine refuses with the engine's message", async () => {
  const client = fakeClient()
  client.start()
  await assert.rejects(client.call('nope'), { message: 'unknown method nope' })
  await client.stop()
})

test('rejects pending calls when the engine exits, then restarts it', async () => {
  const client = fakeClient([10])
  client.start()
  await client.call('echo')
  const restarting = nextStatus(client, 'restarting')
  const pending = client.call('hang')
  client.call('crash').catch(() => {})
  await assert.rejects(pending, (error: Error) => error.message.startsWith('taskdeck stopped'))
  const status = await restarting
  assert.ok(status.message.startsWith('taskdeck stopped'), status.message)
  await nextStatus(client, 'running')
  assert.deepEqual(await client.call('echo', { back: true }), { back: true })
  await client.stop()
})

test('survives writing to an engine that is dying', async () => {
  const client = fakeClient([10])
  client.start()
  await client.call('echo')
  const restarting = nextStatus(client, 'restarting')
  client.call('crash').catch(() => {})
  const writes = Array.from({ length: 200 }, () => client.call('echo', { filler: 'x'.repeat(4096) }).catch(() => 'rejected'))
  await Promise.all(writes)
  await restarting
  await nextStatus(client, 'running')
  assert.deepEqual(await client.call('echo', { alive: true }), { alive: true })
  await client.stop()
})

test('reports a missing program and does not restart it', async () => {
  const client = new RpcClient({ command: '/nowhere/taskdeck', args: ['rpc'], environment: {}, restartDelaysMilliseconds: [10] })
  const failed = nextStatus(client, 'failed')
  client.start()
  const status = await failed
  assert.equal(status.message, "taskdeck was not found at /nowhere/taskdeck; set the taskdeck program in Orca's plugin settings")
  await assert.rejects(client.call('echo'), { message: status.message })
  await client.stop()
})
