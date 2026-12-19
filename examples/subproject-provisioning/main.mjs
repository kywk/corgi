import assert from 'node:assert/strict'
import { randomUUID } from 'node:crypto'
import { Client, ProblemDetail } from '../../sdks/node/index.js'

const { CORGI_URL, CORGI_TOKEN, CORGI_PROJECT, CORGI_ALIAS } = process.env
const [mode, ...tenants] = process.argv.slice(2)
assert(CORGI_TOKEN && ['create', 'verify'].includes(mode) && tenants.length === 2 &&
  tenants[0] !== tenants[1] && tenants.every(id => /^[\w.-]{1,64}$/.test(id)),
  'Set CORGI_TOKEN and pass create|verify tenant-a tenant-b')
const client = new Client(CORGI_URL, CORGI_TOKEN)
const ids = []
for (const tenant of tenants) {
  let child
  if (mode === 'create') {
    child = await client.createSubproject(CORGI_PROJECT, tenant, tenant, 'demo-' + tenant)
  } else {
    const page = await client.listSubprojects(CORGI_PROJECT, { externalProjectId: tenant })
    child = page.subprojects.find(item => item.externalProjectId === tenant)
  }
  assert(child?.id && child.parentProjectId === CORGI_PROJECT)
  console.log(tenant, child.id)
  ids.push(child.id)
}
assert.notEqual(ids[0], ids[1])
if (mode === 'verify') {
  const agents = await Promise.all(ids.map(id => client.getAgent(id, CORGI_ALIAS)))
  for (const [i, agent] of agents.entries()) {
    assert.equal(agent.cardUrl, CORGI_URL.replace(/\/+$/, '') + '/v1/projects/' +
      encodeURIComponent(ids[i]) + '/agents/' + encodeURIComponent(CORGI_ALIAS) + '/.well-known/agent-card.json')
    const { task } = await client.sendMessage(agent, {
      configuration: { returnImmediately: true },
      message: { messageId: randomUUID(), role: 'ROLE_USER', parts: [{ data: { text: tenants[i] } }] }
    })
    assert(task?.id)
    assert.equal((await client.getTask(agent, task.id)).id, task.id)
    await assert.rejects(client.getTask(agents[1 - i], task.id),
      e => e instanceof ProblemDetail && [403, 404].includes(e.status))
    console.log(tenants[i], 'cross-project read denied')
  }
}
