import { test } from 'node:test'
import assert from 'node:assert/strict'
import { createServer } from 'node:http'
import { once } from 'node:events'
import { setTimeout } from 'node:timers/promises'
import { readFileSync } from 'node:fs'
import { Client, ProblemDetail, UnverifiedCardError, outputData, receiptURI, verifyCard, verifyReceipt } from '../index.js'

// Signed test data shared by the three SDKs. See sdks/testdata/generate.go.
const evidence = JSON.parse(readFileSync(new URL('../../testdata/evidence.json', import.meta.url)))
// The fixture stores the receipt JWS in parts.
evidence.task = evidence.task.replace('JWS_PARTS', evidence.jwsParts.join('.'))
const card = name => evidence.cards.find(item => item.name === name).card
const base = 'https://gateway.example.invalid'
const path = base + '/v1/projects/p/agents/a/'
const agent = { alias: 'a', cardUrl: path + '.well-known/agent-card.json' }

test('verifyCard accepts only cards signed by a given key', () => {
  for (const item of evidence.cards) {
    assert.equal(verifyCard(item.card, evidence.jwks), item.valid, item.name)
    assert.equal(verifyCard(new TextEncoder().encode(item.card), evidence.jwks), item.valid, item.name)
    assert.equal(verifyCard(item.card, { keys: [] }), false)
  }
  // A lenient decoder reads the invalid byte as the signed U+FFFD.
  const text = card('replacement character')
  assert.equal(verifyCard(Buffer.from(text.replace('\\ufffd', '\xFF'), 'latin1'), evidence.jwks), false)
  assert.equal(verifyCard(text.replace('\\ufffd', '\uD800'), evidence.jwks), false)
  for (const invalid of [undefined, null, {}, JSON.parse(card('plain'))]) assert.equal(verifyCard(invalid, evidence.jwks), false)
  assert.equal(verifyCard(card('plain'), undefined), false)
  for (const change of [{ kty: 'EC' }, { crv: 'X25519' }, { x: 'AA' }, { alg: 'ES256' }, { use: 'enc' }])
    assert.equal(verifyCard(card('plain'), { keys: [{ ...evidence.jwks.keys[1], ...change }] }), false)
})

test('cardKeys rejects unverified cards before any lookup', async () => {
  let current
  let cards = 0
  let lookups = 0
  const fetch = async url => {
    if (url === agent.cardUrl) {
      cards++
      return new Response(current)
    }
    lookups++
    return Response.json({ tasks: [{ id: 't' }] },
      { headers: { 'A2A-Extensions': 'https://corgi.internal/ext/recovery/v1', 'Corgi-Lookup': 'found' } })
  }
  const client = new Client(base, 'token', { fetch, cardKeys: evidence.jwks })
  current = card('unicode')
  assert.equal(await client.getCard(agent), current)
  assert.equal(await client.supportsRecovery(agent), true)
  assert.deepEqual(await client.getTaskByMessageId(agent, 'm'), { id: 't' })
  assert.deepEqual([cards, lookups], [3, 1])
  const rejects = async client => {
    for (const call of [client.getCard(agent), client.supportsRecovery(agent), client.getTaskByMessageId(agent, 'm')])
      await assert.rejects(call, UnverifiedCardError)
  }
  for (const name of ['tampered value', 'no signatures', 'empty']) {
    current = card(name)
    await rejects(client)
  }
  current = card('plain')
  for (const cardKeys of [{ keys: [] }, {}, null]) await rejects(new Client(base, 'token', { fetch, cardKeys }))
  assert.equal(lookups, 1)

  // Without keys an unsigned card still works.
  const unchecked = new Client(base, 'token', { fetch })
  current = card('no signatures')
  assert.equal(await unchecked.getCard(agent), current)
  assert.deepEqual(await unchecked.getTaskByMessageId(agent, 'm'), { id: 't' })
})

test('Raw methods keep the bytes that the receipt covers', async () => {
  let response
  let call
  const client = new Client(base, 'token', { fetch: async (url, options) => {
    call = [options.method, url.replace(path + 'http/v1/', ''), options.body]
    return new Response(...response)
  } })
  const receipt = JSON.parse(evidence.task).metadata[receiptURI]
  for (const [send, want, text] of [
    [() => client.sendMessageRaw(agent, { message: {} }), ['POST', 'message:send', '{"message":{}}'], '{"task":' + evidence.task + '}\n'],
    [() => client.getTaskRaw(agent, 't'), ['GET', 'tasks/t', undefined], ' ' + evidence.task],
    [() => client.cancelTaskRaw(agent, 't'), ['POST', 'tasks/t:cancel', '{}'], evidence.task]
  ]) {
    response = [text]
    const raw = await send()
    assert.equal(raw, text)
    assert.deepEqual(call, want)
    assert.deepEqual(outputData(raw), [evidence.output])
    assert.ok(verifyReceipt(receipt, evidence.jwks, 't', outputData(raw)[0]))
  }
  for (const invalid of ['', '{', '{} {}', '\uFEFF{}', Buffer.from('{"a":"\xFF"}', 'latin1')]) {
    response = [invalid]
    await assert.rejects(client.getTaskRaw(agent, 't'))
  }
  response = ['{"title":"Denied"}', { status: 403 }]
  await assert.rejects(client.getTaskRaw(agent, 't'), e => e instanceof ProblemDetail && e.title === 'Denied')
})

async function collect(stream) {
  const events = []
  for await (const event of stream) events.push(event)
  return events
}

test('Raw streams keep event text and reject invalid events', async () => {
  let events = '\uFEFFdata: {"n": 1.00,\r\ndata: "s":"甲"}\r\n\r\n: ping\n\ndata: 9007199254740993\n\n'
  const client = new Client(base, 'token', { fetch: async () => new Response(events) })
  const streams = () => [client.streamMessageRaw(agent, {}), client.subscribeToTaskRaw(agent, 't')]
  for (const stream of streams()) assert.deepEqual(await collect(stream), ['{"n": 1.00,\n"s":"甲"}', '9007199254740993'])
  assert.deepEqual(await collect(client.streamMessage(agent, {})), [{ n: 1, s: '甲' }, 9007199254740992])
  for (events of ['data: 1\n\ndata: {\n\n', Buffer.from('data: 1\n\ndata: "\xFF"\n\n', 'latin1')]) {
    for (const stream of streams()) {
      assert.equal((await stream.next()).value, '1')
      await assert.rejects(stream.next())
    }
  }
})

test('outputData returns the original text of each value', () => {
  const artifacts = String.raw` [ {"parts" : [{"data":1.00 }, {"text":"\"data\":0"},{ "d\u0061ta":{"data":[1E+2,"]"]}}]},{"parts":[{"data":null},{"data":"é\u00e9"}]},{}, {"parts":null}] `
  const want = ['1.00', '{"data":[1E+2,"]"]}', 'null', String.raw`"é\u00e9"`]
  assert.deepEqual(outputData(`{"artifacts":${artifacts}}`), want)
  assert.deepEqual(outputData(` {"task" : {"artifacts":${artifacts}}}\n`), want)
  assert.deepEqual(outputData('{"artifactUpdate":{"artifact":{"parts":[{"data":-0.0}]},"lastChunk":true}}'), ['-0.0'])
  assert.deepEqual(outputData('{"artifacts":[{"parts":[{"data":1,"data":2}]}]}'), ['2'])
  for (const none of ['{"artifacts":[{"parts":[{"Data":1}]}]}', '{}', '{"artifacts":null}', '{"artifacts":[null]}',
    '{"task":null}', '{"artifactUpdate":{}}', '{"statusUpdate":{"taskId":"t"}}']) assert.deepEqual(outputData(none), [], none)
  for (const invalid of ['', 'null', '[]', '1', '{', '{} {}', '\uFEFF{}', '{"artifacts":{}}', '{"artifacts":[1]}', '{"task":[]}',
    '{"artifacts":[{"parts":"x"}]}', '{"artifactUpdate":{"artifact":[]}}', '{"a":"\uD800"}', {}]) assert.throws(() => outputData(invalid))
})

// The server reads the POST and closes the reused connection without a reply.
test('createSubproject is sent once when a reused connection drops', async t => {
  const posts = []
  let drop = true
  const server = createServer(async (req, res) => {
    for await (const _ of req);
    if (req.method === 'POST') {
      posts.push([req.headers['idempotency-key'], req.socket.used === true])
      if (drop) return req.socket.destroy()
    }
    req.socket.used = true
    res.end('{"id":"s"}')
  })
  server.listen(0, '127.0.0.1')
  await once(server, 'listening')
  t.after(() => server.close())
  const client = new Client('http://127.0.0.1:' + server.address().port, 'token')
  await client.getSubproject('p', 's')
  await setTimeout(50) // Let fetch return the connection to its pool.
  await assert.rejects(client.createSubproject('p', 'external', 'name', 'key'), TypeError)
  assert.deepEqual(posts, [['key', true]])
  drop = false
  assert.equal((await client.createSubproject('p', 'external', 'name', 'key')).id, 's')
  assert.equal(posts.length, 2)
})
