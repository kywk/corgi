import { randomUUID } from 'node:crypto'
import { Client } from '../../sdks/node/index.js'

const { CORGI_URL, CORGI_TOKEN, CORGI_PROJECT, CORGI_ALIAS } = process.env
if (!CORGI_TOKEN) throw new Error('Missing CORGI_TOKEN')
const client = new Client(CORGI_URL, CORGI_TOKEN)
const agent = await client.getAgent(CORGI_PROJECT, CORGI_ALIAS)
console.log(await client.sendMessage(agent, {
  message: { messageId: randomUUID(), role: 'ROLE_USER', parts: [{ data: { text: '整理筆記' } }] }
}))
