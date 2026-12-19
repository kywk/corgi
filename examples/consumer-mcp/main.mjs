import { Client } from '../../sdks/node/index.js'

const { CORGI_URL, CORGI_TOKEN, CORGI_PROJECT, CORGI_ALIAS, CORGI_TOOL } = process.env
if (!CORGI_TOKEN) throw new Error('Missing CORGI_TOKEN')
const client = new Client(CORGI_URL, CORGI_TOKEN)
const agent = await client.getAgent(CORGI_PROJECT, CORGI_ALIAS)
const endpoint = new URL(agent.mcpUrl)
const expected = CORGI_URL.replace(/\/+$/, '') + '/v1/projects/' + encodeURIComponent(CORGI_PROJECT) + '/mcp'
if (endpoint.href !== expected) throw new Error('Expected canonical project ID and same gateway')

const version = '2026-07-28'
let sequence = 0
async function rpc(method, params) {
  const id = ++sequence
  params._meta = {
    'io.modelcontextprotocol/protocolVersion': version,
    'io.modelcontextprotocol/clientCapabilities': {},
    'io.modelcontextprotocol/clientInfo': { name: 'notes-agent', version: '1' }
  }
  const response = await fetch(endpoint, {
    method: 'POST', redirect: 'error', signal: AbortSignal.timeout(120000),
    headers: {
      Authorization: 'Bearer ' + CORGI_TOKEN, 'Content-Type': 'application/json',
      Accept: 'application/json, text/event-stream',
      'Mcp-Protocol-Version': version, 'Mcp-Method': method,
      ...(params.name && { 'Mcp-Name': params.name })
    },
    body: JSON.stringify({ jsonrpc: '2.0', id, method, params })
  })
  if (!response.ok) throw new Error('MCP HTTP ' + response.status)
  // 此範例等待單次呼叫結束，略過串流中的進度通知。
  const body = await response.text()
  const messages = response.headers.get('content-type')?.startsWith('text/event-stream')
    ? body.split(/\r?\n\r?\n/).map(event => event.split(/\r?\n/)
        .filter(line => line.startsWith('data:')).map(line => line.slice(5)).join('\n').trim())
        .filter(Boolean).map(data => JSON.parse(data))
    : [JSON.parse(body)]
  const reply = messages.find(message => message.id === id)
  if (!reply?.result || reply.result.isError) throw new Error(reply?.error?.message ?? 'MCP tool failed')
  return reply.result
}

const { tools } = await rpc('tools/list', {})
if (!CORGI_TOOL) console.log(tools)
else {
  if (!tools.some(tool => tool.name === CORGI_TOOL)) throw new Error('Tool unavailable')
  console.log(await rpc('tools/call', { name: CORGI_TOOL, arguments: { text: '整理筆記' } }))
}
