import { randomUUID } from 'node:crypto'
import { Client, confirmedStop } from '../../sdks/node/index.js'

const { CORGI_URL, CORGI_TOKEN, CORGI_PROJECT, CORGI_ALIAS } = process.env
if (!CORGI_TOKEN) throw new Error('Missing CORGI_TOKEN')
const client = new Client(CORGI_URL, CORGI_TOKEN)
const agent = await client.getAgent(CORGI_PROJECT, CORGI_ALIAS)
const key = process.env.CORGI_RECOVER_MESSAGE_ID
if (key !== undefined) {
  const task = await client.getTaskByMessageId(agent, key)
  const { CORGI_STOP_TASK, CORGI_STOP_ATTEMPT, CORGI_STOP_AGENT } = process.env
  if (CORGI_STOP_TASK !== undefined && !confirmedStop(task, CORGI_STOP_TASK, CORGI_STOP_ATTEMPT, CORGI_STOP_AGENT))
    throw new Error('stop unconfirmed')
  console.log(JSON.stringify(task))
} else {
  if (process.env.CORGI_STOP_TASK !== undefined) throw new Error("missing CORGI_RECOVER_MESSAGE_ID")
  console.log(await client.sendMessage(agent, {
    message: { messageId: randomUUID(), role: 'ROLE_USER', parts: [{ data: { text: '整理筆記' } }] }
  }))
}
