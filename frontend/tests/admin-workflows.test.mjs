import assert from 'node:assert/strict'
import { after, test } from 'node:test'
import { createServer } from 'vite'

globalThis.localStorage = { getItem: () => 'en' }
globalThis.alert = () => {}
globalThis.confirm = () => true

const server = await createServer({
  configFile: false,
  optimizeDeps: { noDiscovery: true },
  server: { hmr: false, middlewareMode: true, watch: null },
})
after(() => server.close())
const store = await server.ssrLoadModule('/src/store.js')
store.token.value = 'test-session'

const stubFetch = (ctx, handler) => ctx.mock.method(globalThis, 'fetch', handler)
const json = (body, status = 200) => Response.json(body, { status })

test('list refresh keeps users and nodes on upstream failure and recovers', async (ctx) => {
  let fail = false
  let empty = false
  stubFetch(ctx, async (path) => {
    if (fail) return path === 'api/users' ? json({ error: 'database unavailable' }, 500) : new Response('<html>', { status: 502 })
    if (empty) return json(null)
    return json(path === 'api/users' ? [{ ID: 'user-id' }] : [{ IP: '192.0.2.1' }])
  })
  const load = () => Promise.all([store.fetchUsers(), store.fetchNodes()])
  await load()
  fail = true
  await load()
  assert.equal(store.users.value[0].ID, 'user-id')
  assert.equal(store.nodes.value[0].IP, '192.0.2.1')
  assert.equal(store.usersError.value, 'database unavailable')
  assert.equal(store.nodesError.value, 'HTTP error 502')
  fail = false
  empty = true
  await load()
  assert.deepEqual(store.users.value, [])
  assert.deepEqual(store.nodes.value, [])
  assert.equal(store.usersError.value, '')
  assert.equal(store.nodesError.value, '')
})

test('setting an Xray target updates only the selected node', async (ctx) => {
  const calls = []
  stubFetch(ctx, async (path, options) => {
    calls.push({ path, method: options.method, body: options.body })
    if (path === 'api/nodes') return json([{ IP: '192.0.2.1', EffectiveXrayVersion: '26.9.9' }])
    return json({ version: '26.9.9' })
  })
  await store.saveNodeXrayTarget({ IP: '192.0.2.1' }, '26.9.9')
  assert.deepEqual(calls, [
    { path: 'api/nodes/192.0.2.1/xray-target', method: 'PUT', body: '{"version":"26.9.9"}' },
    { path: 'api/nodes', method: undefined, body: undefined },
  ])
  assert.equal(store.nodes.value[0].EffectiveXrayVersion, '26.9.9')
})

test('user edit preserves exact quota and expiry unless those fields change', async (ctx) => {
  const patched = []
  stubFetch(ctx, async (path, options) => {
    if (options.method === 'PATCH') patched.push(JSON.parse(options.body))
    return json([])
  })
  const user = { ID: '1', Name: 'old', IPLimit: 5, TrafficQuota: 1048576, ExpiresAt: '2026-12-03T08:15:00Z' }
  store.openUserModal(user)
  store.userModal.value.form.name = 'new'
  await store.saveUser()
  assert.equal(patched[0].name, 'new')
  assert.equal(patched[0].traffic_quota, 1048576)
  assert.equal(patched[0].expires_at, '2026-12-03T08:15:00Z')

  store.openUserModal(user)
  store.userModal.value.form.quotaGB = 0
  store.userModal.value.form.expires = '2026-12-09'
  await store.saveUser()
  assert.equal(patched[1].traffic_quota, 0)
  assert.equal(patched[1].expires_at, '2026-12-09T23:59:59Z')

  assert.equal(store.quotaPct({ TrafficQuota: 1000, TrafficUp: 998, TrafficDown: 1 }), 99)
  assert.equal(store.quotaPct({ TrafficQuota: 1000, TrafficUp: 999, TrafficDown: 1 }), 100)
})

test('periodic refresh preserves routing, page and notification drafts', async (ctx) => {
  const persisted = {
    'api/settings': { version: 'old', routing: { xhttp: false, warp_rules: ['initial'], bridge_direct: [] } },
    'api/page-settings': { page: { title: 'old' }, platforms: [] },
    'api/notify': { settings: { chats: '123' }, has_token: true, status: { pending: 0 } },
  }
  stubFetch(ctx, async (path, options) => {
    if (path === 'api/sub-preview') return json([])
    if (options.method === 'PUT') {
      assert.equal(path, 'api/settings')
      const saved = JSON.parse(options.body)
      assert.equal(saved.xhttp, true)
      persisted[path].routing = saved
      return json(saved)
    }
    return json(persisted[path])
  })
  const refresh = (reset) => Promise.all([store.fetchSettings(reset), store.fetchPage(reset), store.fetchNotify(reset)])
  await refresh(true)
  store.routing.value.xhttp = true
  store.warpRulesText.value = 'one\ntwo'
  store.page.value.title = 'draft'
  store.notify.value.form.chats = '456'
  store.notify.value.token = 'test-token'
  persisted['api/settings'].version = 'new'
  persisted['api/notify'].status.pending = 1
  await refresh()
  assert.equal(store.routing.value.xhttp, true)
  assert.equal(store.panelVersion.value, 'new')
  assert.equal(store.warpRulesText.value, 'one\ntwo')
  assert.equal(store.page.value.title, 'draft')
  assert.equal(store.notify.value.form.chats, '456')
  assert.equal(store.notify.value.token, 'test-token')
  assert.equal(store.notify.value.status.pending, 1)

  await store.saveSettings()
  persisted['api/settings'].routing.xhttp = false
  await store.fetchSettings()
  assert.equal(store.routing.value.xhttp, false)

  await refresh(true)
  assert.equal(store.notify.value.token, '')
  assert.equal(store.page.value.title, 'old')
})

test('import handles non-JSON upstream errors and allows a retry', async (ctx) => {
  let attempts = 0
  stubFetch(ctx, async (path) => {
    if (path === 'api/users') return json([])
    if (attempts++ === 0) return new Response('<html>Bad gateway</html>', { status: 502 })
    return json({ created: 1 }, 201)
  })
  const imported = 'test-user sample\n'
  assert.deepEqual(await store.importUsers(imported), { error: 'HTTP error 502', problems: [] })
  assert.equal(await store.importUsers(imported), null)
})

test('a rejected user status action reports the API error', async (ctx) => {
  const messages = []
  ctx.mock.method(globalThis, 'alert', (message) => messages.push(message))
  stubFetch(ctx, async () => json({ error: 'status unavailable' }, 500))
  await store.toggleUserStatus({ ID: '1', Status: 'active' })
  assert.deepEqual(messages, ['status unavailable'])
})

test('a late deployment dismissal keeps the next deployment form open', async (ctx) => {
  const timers = []
  ctx.mock.method(globalThis, 'setTimeout', (callback) => {
    timers.push(callback)
  })
  stubFetch(ctx, async (path, options) => {
    assert.equal(path, 'api/nodes')
    return options.method === 'POST' ? json({ ip: '192.0.2.1' }, 202) : json([])
  })
  store.openDeploy()
  store.nodeModal.value.ip = '192.0.2.1'
  store.nodeModal.value.password = 'test-password'
  await store.deployNode()
  assert.notEqual(store.nodeModal.value.message, '')
  assert.equal(timers.length, 1)
  store.openDeploy()
  store.nodeModal.value.ip = '192.0.2.2'
  timers[0]()
  assert.equal(store.nodeModal.value.ip, '192.0.2.2')
})

test('terminal ticket request uses cancellation and rejects an invalid successful response', async (ctx) => {
  const controller = new AbortController()
  stubFetch(ctx, async (path, options) => {
    assert.equal(path, 'api/nodes/192.0.2.1/terminal')
    assert.equal(options.signal, controller.signal)
    return json(null)
  })
  await assert.rejects(store.terminalTicket({ IP: '192.0.2.1' }, '123456', controller.signal), /Unexpected response from the panel/)
})
