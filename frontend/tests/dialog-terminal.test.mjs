import assert from 'node:assert/strict'
import { test } from 'node:test'
import { activateDialog } from '../src/ui/dialogFocus.js'
import { runTerminalConnection } from '../src/ui/terminalConnection.js'

test('closing during a pending ticket or terminal initialization prevents socket creation', async () => {
  for (const stage of ['ticket', 'initialize']) {
    const controller = new AbortController()
    const { promise, resolve } = Promise.withResolvers()
    const calls = []
    const result = runTerminalConnection(controller.signal,
      () => stage === 'ticket' ? promise : Promise.resolve('fixture'),
      () => { calls.push('initialize'); return promise },
      ticket => calls.push(ticket))
    await Promise.resolve()
    controller.abort()
    resolve('fixture')
    await result
    assert.deepEqual(calls, stage === 'ticket' ? [] : ['initialize'])
  }
})

test('initialization errors propagate and a new connection can be attempted', async () => {
  const getTicket = async () => 'fixture'
  const calls = []
  const open = ticket => calls.push(ticket)
  await assert.rejects(runTerminalConnection(new AbortController().signal, getTicket, async () => {
    throw new Error('module load failed')
  }, open), /module load failed/)
  await runTerminalConnection(new AbortController().signal, getTicket, async () => {}, open)
  assert.deepEqual(calls, ['fixture'])
})

test('nested dialogs wrap focus and restore it to the opener', t => {
  const doc = new EventTarget()
  doc.body = { style: { overflow: 'auto' } }
  globalThis.getComputedStyle = () => ({ visibility: 'visible' })
  Object.defineProperty(globalThis, 'document', { configurable: true, value: doc })
  t.after(() => { delete globalThis.document; delete globalThis.getComputedStyle })
  const element = () => ({
    tabIndex: 0, isConnected: true, matches: () => false, getClientRects: () => [{}],
    focus() { doc.activeElement = this },
  })
  const opener = element()
  const launch = element()
  const close = element()
  const panel = items => Object.assign(element(), {
    querySelectorAll: () => items,
    contains: target => items.includes(target),
  })
  const press = (key, shiftKey = false) => doc.dispatchEvent(Object.assign(
    new Event('keydown', { cancelable: true }), { key, shiftKey }))
  const events = []
  opener.focus()
  const outer = activateDialog(panel([launch]), () => events.push('outer'))
  assert.equal(doc.activeElement, launch)
  const inner = activateDialog(panel([close, element()]), () => events.push('inner'))
  assert.equal(doc.activeElement, close)
  press('Tab', true)
  assert.notEqual(doc.activeElement, close)
  press('Tab')
  assert.equal(doc.activeElement, close)
  press('Escape')
  assert.deepEqual(events, ['inner'])
  inner()
  assert.equal(doc.activeElement, launch)
  assert.equal(doc.body.style.overflow, 'hidden')
  outer()
  assert.equal(doc.activeElement, opener)
  assert.equal(doc.body.style.overflow, 'auto')
})
