import { test } from 'node:test'
import assert from 'node:assert/strict'
import * as sdk from '../index.js'

const base = 'https://gateway.test/gw'
const path = base + '/v1/projects/p/agents/a/'
const agent = { alias: 'a', cardUrl: path + '.well-known/agent-card.json' }
const usageURI = 'https://corgi.internal/ext/usage/v1'
const recoveryURI = 'https://corgi.internal/ext/recovery/v1'
const listed = headers => (headers['A2A-Extensions'] ?? '').split(',').map(item => item.trim())

test('acceptance: A2A requests negotiate usage with receipt and resources', async () => {
  assert.equal(sdk.usageURI, usageURI)
  const seen = []
  const client = new sdk.Client(base, 'token', { fetch: async (url, options) => {
    seen.push(url)
    for (const uri of [sdk.receiptURI, sdk.resourcesURI, usageURI]) assert.ok(listed(options.headers).includes(uri), url + ' lacks ' + uri)
    return options.headers.Accept === 'text/event-stream' ? new Response('data: {}\n\n') : Response.json({})
  } })
  await client.sendMessage(agent, {})
  await client.getTask(agent, 't')
  await client.cancelTask(agent, 't')
  await client.sendMessageRaw(agent, {})
  await client.getTaskRaw(agent, 't')
  await client.cancelTaskRaw(agent, 't')
  for (const stream of [client.streamMessage(agent, {}), client.subscribeToTask(agent, 't'),
    client.streamMessageRaw(agent, {}), client.subscribeToTaskRaw(agent, 't')])
    for await (const event of stream) assert.ok(event)
  assert.equal(seen.length, 10)
})

test('acceptance: reportedUsage tells unreported from zero', () => {
  const read = usage => sdk.reportedUsage({ id: 't', metadata: { [usageURI]: usage } })
  const full = { attemptId: 'x', modelProfile: 'm', inputTokens: 5000000000, outputTokens: 0, estimatedCost: '0.0125', currency: 'USD' }
  assert.deepEqual({ ...read(full) }, full)
  const bare = read({ attemptId: 'x', estimatedCost: '0', currency: 'USD' })
  for (const field of ['modelProfile', 'inputTokens', 'outputTokens']) assert.equal(bare[field], undefined, field)
  assert.equal(bare.estimatedCost, '0')
  const cost = { estimatedCost: '1', currency: 'USD' }
  assert.deepEqual({ ...read({ ...cost, attemptId: 'x', inputTokens: null, outputTokens: 3 }) },
    { ...cost, attemptId: 'x', modelProfile: undefined, inputTokens: undefined, outputTokens: 3 })
  for (const usage of [undefined, null, 'x', {}, { currency: 'USD' }, { estimatedCost: '1' },
    { ...cost, estimatedCost: 1 }, { ...cost, currency: 2 }, { ...cost, estimatedCost: null },
    { ...cost, inputTokens: -1 }, { ...cost, outputTokens: -1 }, { ...cost, inputTokens: 1.5 },
    { ...cost, outputTokens: '5' }, { ...cost, inputTokens: true }])
    assert.equal(read(usage), null, JSON.stringify(usage))
  for (const task of [undefined, null, {}, { metadata: {} }]) assert.equal(sdk.reportedUsage(task), null)
})

const found = { 'A2A-Extensions': recoveryURI, 'Corgi-Lookup': 'found' }
const unknown = { 'A2A-Extensions': recoveryURI, 'Corgi-Lookup': 'unknown' }
const one = '{"tasks":[{"id":"t"}]}'
const none = '{"tasks":[]}'
const rejected = {
  'no echo': [one, { 'Corgi-Lookup': 'found' }],
  'other echo': [none, { 'A2A-Extensions': 'x', 'Corgi-Lookup': 'unknown' }],
  'old gateway': ['{"tasks":[{"id":"newest"}]}', {}],
  'no lookup': [one, { 'A2A-Extensions': recoveryURI }],
  'odd lookup': [none, { ...found, 'Corgi-Lookup': 'maybe' }],
  'found nothing': [none, found],
  'found two': ['{"tasks":[{"id":"t"},{"id":"u"}]}', found],
  'unknown a task': [one, unknown],
  'no tasks': ['{}', unknown],
  'null tasks': ['{"tasks":null}', unknown],
  'task without id': ['{"tasks":[{}]}', found],
  'number id': ['{"tasks":[{"id":1}]}', found],
  'path id': ['{"tasks":[{"id":".."}]}', found],
  'not JSON': ['{', unknown]
}

test('acceptance: recoverTask never reads the card', async () => {
  let answer
  let seen = []
  const fetch = async (url, options) => {
    seen.push(url)
    if (url !== path + 'http/v1/tasks?pageSize=1') return new Response('{}', { status: 404 })
    assert.equal(options.method, 'GET')
    assert.equal(options.headers['Corgi-Message-Id'], '5risP3g')
    assert.equal(options.headers['A2A-Version'], '1.0')
    assert.equal(options.headers.Authorization, 'Bearer token')
    assert.ok(listed(options.headers).includes(recoveryURI))
    return new Response(answer[0], { status: answer[2] ?? 200, headers: answer[1] })
  }
  for (const options of [{ fetch }, { fetch, cardKeys: { keys: [] } }]) {
    const client = new sdk.Client(base, 'token', options)
    const recover = () => { seen = []; return client.recoverTask(agent, '測?x') }
    for (const headers of [found, { ...found, 'A2A-Extensions': 'x, ' + recoveryURI }]) {
      answer = [one, headers]
      assert.deepEqual(await recover(), { id: 't' })
      assert.equal(seen.length, 1)
    }
    answer = [none, unknown]
    assert.equal(await recover(), null)
    for (const [name, value] of Object.entries(rejected)) {
      answer = value
      await assert.rejects(recover, undefined, name)
      assert.equal(seen.length, 1, name)
    }
    for (const status of [403, 404]) {
      answer = ['{}', {}, status]
      await assert.rejects(recover, error => error instanceof sdk.ProblemDetail && error.status === status)
    }
    seen = []
    for (const id of ['', '\ud800', 1, undefined]) await assert.rejects(async () => client.recoverTask(agent, id), TypeError)
    await assert.rejects(async () => client.recoverTask({ ...agent, cardUrl: agent.cardUrl.replace('gateway', 'other') }, 'm'), /Untrusted/)
    assert.equal(seen.length, 0)
  }
})

test('acceptance: getTaskByMessageId still reads the card first', async () => {
  const seen = []
  const client = new sdk.Client(base, 'token', { fetch: async url => {
    seen.push(url)
    return new Response('{}', { status: 404 })
  } })
  await assert.rejects(client.getTaskByMessageId(agent, 'm'), error => error.status === 404)
  assert.deepEqual(seen, [agent.cardUrl])
})
