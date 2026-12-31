import { test } from 'node:test'
import assert from 'node:assert/strict'
import { createServer } from 'node:http'
import { once } from 'node:events'
import { readFileSync } from 'node:fs'
import { Client, ProblemDetail, verifyReceipt, receiptURI, resourcesURI, usageURI } from '../index.js'

test('Discovery ETag, A2A send and ProblemDetail', async t => {
  const server = createServer(async (req, res) => {
    assert.equal(req.headers.authorization, 'Bearer token')
    if (req.url === '/gw/v1/projects/slug/agents') {
      res.setHeader('ETag', '"v1"')
      if (req.headers['if-none-match'] === '"v1"') return res.writeHead(304).end()
      return res.end(JSON.stringify({ items: [{ alias: 'bot', cardUrl: base + '/v1/projects/id/agents/bot/.well-known/agent-card.json' }] }))
    }
    if (req.url === '/gw/v1/projects/id/agents/bot/http/v1/message:send') {
      assert.equal(req.method, 'POST')
      assert.equal(req.headers['content-type'], 'application/a2a+json')
      assert.equal(req.headers['a2a-version'], '1.0')
      assert.equal(req.headers['a2a-extensions'], receiptURI + ', ' + resourcesURI + ', ' + usageURI)
      let data = ''
      for await (const chunk of req) data += chunk
      assert.equal(JSON.parse(data).message.messageId, 'm')
      return res.end('{"task":{"id":"t"}}')
    }
    res.writeHead(403, { 'Retry-After': '7' }).end('{"title":"Denied","status":403,"detail":"scope","code":"fields_missing","params":{"fields":["id"]}}')
  })
  server.listen(0, '127.0.0.1')
  await once(server, 'listening')
  t.after(() => server.close())
  const base = 'http://127.0.0.1:' + server.address().port + '/gw'
  const client = new Client(base, 'token')
  const { data, etag } = await client.listAgents('slug')
  assert.equal(etag, '"v1"')
  assert.deepEqual(await client.listAgents('slug', etag), { etag, notModified: true })
  const result = await client.sendMessage(data.items[0], { message: { messageId: 'm' } })
  assert.equal(result.task.id, 't')
  await assert.rejects(client.getAgent('slug', 'other'), e =>
    e instanceof ProblemDetail && e.status === 403 && e.detail === 'scope' && e.type === 'about:blank' && e.title === 'Denied' && e.retryAfter === 7 &&
    e.code === 'fields_missing' && e.params.fields[0] === 'id')
})

test('receipt binds claims, task and exact output', () => {
  const { receipt, jwks, jwsParts } = JSON.parse(readFileSync(new URL('receipt.json', import.meta.url)))
  receipt.jws = jwsParts.join('.')
  const output = Buffer.from('[]')
  assert.ok(verifyReceipt(receipt, jwks, 't', output))
  assert.ok(!verifyReceipt(receipt, jwks, 'other', output))
  assert.ok(!verifyReceipt(receipt, jwks, 't', Buffer.from('[ ]')))
  assert.ok(!verifyReceipt({ ...receipt, agentId: 'other' }, jwks, 't', output))
  assert.ok(!verifyReceipt({ ...receipt, jws: receipt.jws.slice(0, -8) + 'AAAAAAAA' }, jwks, 't', output))
})

test('streamMessage decodes split UTF-8 and SSE lines, and reports HTTP errors', async () => {
  const base = 'https://gateway.example.invalid/gw'
  const agent = { alias: 'bot', cardUrl: base + '/v1/projects/id/agents/bot/.well-known/agent-card.json' }
  const fetch = async (url, init) => {
    assert.equal(url, base + '/v1/projects/id/agents/bot/http/v1/message:stream')
    assert.equal(init.method, 'POST')
    assert.equal(init.headers.Authorization, 'Bearer token')
    assert.equal(init.headers['A2A-Extensions'], receiptURI + ', ' + resourcesURI + ', ' + usageURI)
    assert.equal(init.headers['A2A-Version'], '1.0')
    assert.equal(init.headers.Accept, 'text/event-stream')
    assert.ok(init.signal instanceof AbortSignal)
    if (!JSON.parse(init.body).message) return new Response('{"title":"Denied"}', { status: 403 })
    return new Response(new ReadableStream({
      start(controller) {
        const text = ': ping\r\n\r\nevent: task\r\ndata: {\r\ndata:"task":{"id":"甲"}}\r\n\r\ndata: {"task":{"id":"b"}}\n\n'
        for (const byte of Buffer.from(text)) controller.enqueue(Uint8Array.of(byte))
        controller.close()
      }
    }))
  }
  const client = new Client(base, 'token', { fetch, timeoutMs: 5000 })
  const ids = []
  for await (const event of client.streamMessage(agent, { message: {} })) ids.push(event.task.id)
  assert.deepEqual(ids, ['甲', 'b'])
  await assert.rejects(client.streamMessage(agent, {}).next(),
    e => e instanceof ProblemDetail && e.status === 403 && e.title === 'Denied')
})
