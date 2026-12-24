import { test } from 'node:test'
import assert from 'node:assert/strict'
import { Client } from '../index.js'

const base = 'https://gateway.test/gw'
const path = base + '/v1/projects/p/agents/a/'
const agent = { alias: 'a', cardUrl: path + '.well-known/agent-card.json' }
const uri = 'https://corgi.internal/ext/recovery/v1'
const params = { lookupByMessageId: true, retention: 'taskLifetime' }
const echo = { 'A2A-Extensions': uri }
const task = { id: 't' }

test('recovery requires capability, extension echo and consistent lookup', async () => {
  let response
  let supported = true
  const client = new Client(base, 'token', { fetch: async (url, options) => {
    assert.equal(options.method, 'GET')
    assert.equal(options.redirect, 'manual')
    if (url === agent.cardUrl) return Response.json({
      capabilities: { extensions: [{ uri, params: supported ? params : {} }] }
    })
    assert.equal(url, path + 'http/v1/tasks?pageSize=1')
    assert.equal(options.headers['A2A-Extensions'], uri)
    assert.equal(options.headers['Corgi-Message-Id'], '5risP3g')
    return response
  } })
  const lookup = () => client.getTaskByMessageId(agent, '測?x')
  const found = { ...echo, 'Corgi-Lookup': 'found' }
  const unknown = { ...echo, 'Corgi-Lookup': 'unknown' }
  response = Response.json({ tasks: [task] }, { headers: found })
  assert.deepEqual(await lookup(), task)
  response = Response.json({ tasks: [] }, { headers: unknown })
  assert.equal(await lookup(), null)
  for (const [tasks, headers] of [[[], found], [[task], unknown], [undefined, unknown],
    [[task, task], found], [[task], echo], [[task], { 'Corgi-Lookup': 'found' }]]) {
    response = Response.json({ tasks }, { headers })
    await assert.rejects(lookup(), /recovery response/)
  }
  supported = false
  await assert.rejects(lookup(), /unsupported/)
  await assert.rejects(client.supportsRecovery({ ...agent, cardUrl: agent.cardUrl.replace('gateway', 'other') }), /Untrusted/)
})

test('known task subscription bypasses recovery discovery', async () => {
  const client = new Client(base, 'token', { fetch: async (url, options) => {
    assert.equal(url, path + 'http/v1/tasks/t:subscribe')
    assert.equal(options.method, 'POST')
    assert.equal(options.body, '{}')
    assert.equal(options.headers.Accept, 'text/event-stream')
    return new Response('data: {"id":"t"}\n\n')
  } })
  const events = []
  for await (const event of client.subscribeToTask(agent, 't')) events.push(event)
  assert.deepEqual(events, [task])
})

test('recoverTask never reads the card and still requires a consistent answer', async () => {
  let response
  const client = new Client(base, 'token', { cardKeys: { keys: [] }, fetch: async (url, options) => {
    assert.equal(url, path + 'http/v1/tasks?pageSize=1')
    assert.equal(options.headers['A2A-Extensions'], uri)
    assert.equal(options.headers['Corgi-Message-Id'], '5risP3g')
    return response
  } })
  const recover = () => client.recoverTask(agent, '測?x')
  response = Response.json({ tasks: [task] }, { headers: { ...echo, 'Corgi-Lookup': 'found' } })
  assert.deepEqual(await recover(), task)
  response = Response.json({ tasks: [] }, { headers: { ...echo, 'Corgi-Lookup': 'unknown' } })
  assert.equal(await recover(), null)
  for (const [tasks, headers] of [[[task], {}], [[], {}], [[], { 'Corgi-Lookup': 'unknown' }], [[task], echo],
    [[], { ...echo, 'Corgi-Lookup': 'found' }], [[task], { ...echo, 'Corgi-Lookup': 'unknown' }]]) {
    response = Response.json({ tasks }, { headers })
    await assert.rejects(recover(), /recovery response/)
  }
  response = Response.json({ title: 'Not Found' }, { status: 404 })
  await assert.rejects(recover(), { status: 404 })
  for (const id of ['', undefined, '\ud800']) await assert.rejects(client.recoverTask(agent, id), TypeError)
  await assert.rejects(client.recoverTask({ ...agent, cardUrl: 'https://other.test/' }, 'x'), /Untrusted/)
})
