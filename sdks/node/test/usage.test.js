import { test } from 'node:test'
import assert from 'node:assert/strict'
import { reportedUsage, usageURI } from '../index.js'

const read = record => reportedUsage({ metadata: { [usageURI]: record } })

test('reported usage tells zero from not reported', () => {
  const used = read({ attemptId: 'a', modelProfile: 'm', inputTokens: 0, estimatedCost: '0.010', currency: 'USD', later: 1 })
  assert.deepEqual(used, { attemptId: 'a', modelProfile: 'm', inputTokens: 0, outputTokens: undefined, estimatedCost: '0.010', currency: 'USD' })
})

test('a null token count is not reported', () => {
  assert.deepEqual(read({ inputTokens: null, outputTokens: 3, estimatedCost: '1', currency: 'USD' }),
    { attemptId: undefined, modelProfile: undefined, inputTokens: undefined, outputTokens: 3, estimatedCost: '1', currency: 'USD' })
})

test('unreadable usage is null', () => {
  for (const task of [null, undefined, {}, { metadata: {} }]) assert.equal(reportedUsage(task), null)
  for (const record of ['x', null, {}, { estimatedCost: '1' }, { currency: 'USD' }, { estimatedCost: 1, currency: 'USD' },
    { estimatedCost: '1', currency: 1 }, ...[-1, 1.5, '1', true, {}].flatMap(count => [
      { estimatedCost: '1', currency: 'USD', inputTokens: count }, { estimatedCost: '1', currency: 'USD', outputTokens: count }])])
    assert.equal(read(record), null, JSON.stringify(record))
})
