import { test } from 'node:test'
import assert from 'node:assert/strict'
import { shouldPromptReturn } from './return.mjs'

const now = 2_000_000
const watch = { task: '42', attempt: 'b', provider: 'claude', account: 'local', key: '5h',
  reset: now - 1000, status: 'waiting' }
const reading = { ...watch, reset: now + 18000000, updated: now, unit: '%', value: 94 }

test('offer a return only for a fresh, replenished window and a pending request', () => {
  assert.equal(shouldPromptReturn(watch, reading, now), true)
  for (const status of ['off','ready','dismissed','complete'])
    assert.equal(shouldPromptReturn({...watch, status}, reading, now), false)
  for (const key of ['task','attempt','provider','account','key']) {
    assert.equal(shouldPromptReturn(watch, {...reading, [key]: 'different'}, now), false)
    assert.equal(shouldPromptReturn({...watch, [key]: null}, {...reading, [key]: null}, now), false)
  }
})

test('a timer, stale, unverifiable, low or count-only reading cannot trigger a return', () => {
  for (const patch of [{reset: null}, {reset: now}, {updated: now - 2000}, {updated: now+1},
    {unit:'count'}, {value:10}, {value:101}, {value: NaN}, {value:'94'}, {updated: null}])
    assert.equal(shouldPromptReturn(watch, {...reading,...patch}, now), false)
  assert.equal(shouldPromptReturn(watch, null, now), false)
  assert.equal(shouldPromptReturn({...watch, reset: null}, reading, now), false)
  assert.equal(shouldPromptReturn(watch, reading, now + 600001), false)
})
