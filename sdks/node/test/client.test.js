import { test } from 'node:test'
import assert from 'node:assert/strict'
import { createServer } from 'node:http'
import { once } from 'node:events'
import { readFileSync } from 'node:fs'
import { Client, ProblemDetail, verifyReceipt, receiptURI } from '../index.js'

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
      assert.equal(req.headers['a2a-extensions'], receiptURI)
      let data = ''
      for await (const chunk of req) data += chunk
      assert.equal(JSON.parse(data).message.messageId, 'm')
      return res.end('{"task":{"id":"t"}}')
    }
    res.writeHead(403).end('{"title":"Denied","status":403,"detail":"scope"}')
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
    e instanceof ProblemDetail && e.status === 403 && e.detail === 'scope' && e.type === 'about:blank' && e.title === 'Denied')
})

test('receipt binds claims, task and exact output', () => {
  const { receipt, jwks, jwsParts } = JSON.parse(readFileSync(new URL('receipt.json', import.meta.url)))
  receipt.jws = jwsParts.join('.')
  const output = Buffer.from('[]')
  assert.ok(verifyReceipt(receipt, jwks, 't', output))
  assert.ok(!verifyReceipt(receipt, jwks, 'other', output))
  assert.ok(!verifyReceipt(receipt, jwks, 't', Buffer.from('[ ]')))
  assert.ok(!verifyReceipt({ ...receipt, nodeId: 'other' }, jwks, 't', output))
  assert.ok(!verifyReceipt({ ...receipt, jws: receipt.jws.slice(0, -8) + 'AAAAAAAA' }, jwks, 't', output))
})
