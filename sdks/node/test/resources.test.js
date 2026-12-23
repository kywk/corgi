import { test } from 'node:test'
import assert from 'node:assert/strict'
import { Client, resourcesURI, usedResources } from '../index.js'

// Later v1 releases may add fields and enum values, which must not break clients.
test('reads resource versions and ignores unknown fields', async () => {
  const base = 'https://gateway.example.invalid'
  const agent = { alias: 'bot', kind: 'later', cardUrl: base + '/v1/projects/p/agents/bot/.well-known/agent-card.json',
    resources: [{ kind: 'skill', slug: 'summary', name: 'Summary', revision: 3 }], later: 1 }
  const skill = { resourceId: 'r', slug: 'summary', revision: 3, sha256: 'ab', confirmed: true }
  const fetch = async url => Response.json(url.endsWith('/agents/bot') ? agent
    : { id: 't', metadata: { [resourcesURI]: { later: [], harnesses: [], skills: [{ ...skill, later: 1 }, { resourceId: 'q' }] } } })
  const client = new Client(base, 'token', { fetch })
  const found = await client.getAgent('p', 'bot')
  assert.equal(found.resources[0].revision, 3)
  const used = usedResources(await client.getTask(found, 't'))
  assert.deepEqual(used.skills[0], skill)
  assert.equal(used.skills[1].confirmed, false)
  assert.deepEqual(used.harnesses, [])
  for (const task of [null, {}, { metadata: { [resourcesURI]: 'x' } }, { metadata: { [resourcesURI]: { skills: 1 } } }])
    assert.equal(usedResources(task), null)
})
