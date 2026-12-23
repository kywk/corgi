import test from 'node:test'
import assert from 'node:assert/strict'
import { stopURI, confirmedStop } from '../index.js'

test('exit and release must match the canceled execution', () => {
  const e = { taskId: 't', attemptId: 'a', agentId: 'n', canceledAtMs: 1 }
  const task = { id: 't', status: { state: 'TASK_STATE_CANCELED' }, metadata: { [stopURI]: e } }
  const check = () => confirmedStop(task, 't', 'a', 'n')
  assert.equal(check(), false)
  e.stoppedAtMs = 3
  assert.equal(check(), false)
  e.releasedAtMs = 2
  assert.equal(check(), false)
  e.releasedAtMs = 4
  assert.equal(check(), true)
  assert.equal(confirmedStop(task, 't', 'a', 'other'), false)
})
