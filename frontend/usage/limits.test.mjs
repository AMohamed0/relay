import { test } from 'node:test'
import assert from 'node:assert/strict'
import { inCharge } from './limits.mjs'

const now = Date.UTC(2026, 11, 13, 10)
const hour = 3600000
const row = (key, value, patch = {}) => ({key, group: '', label: key, value, unit: '%',
  updated: now, reset: now + (key === 'week' ? 50 : 2) * hour, ...patch})

test('a used-up week blocks even when the 5-hour window has room', () => {
  const result = inCharge([row('5h', 62), row('week', 0)], now)
  assert.equal(result.charge.key, 'week')
  assert.equal(result.blocked, true)
  assert.equal(result.state, 'Exhausted')
  assert.equal(result.backAt, now + 50 * hour)
})

test('a used-up 5-hour window blocks until its own, earlier reset', () => {
  const result = inCharge([row('5h', 0), row('week', 71)], now)
  assert.equal(result.charge.key, '5h')
  assert.equal(result.blocked, true)
  assert.equal(result.backAt, now + 2 * hour)
})

test('with both used up the provider is back at the later reset', () => {
  const result = inCharge([row('5h', 0), row('week', 0)], now)
  assert.equal(result.charge.key, 'week')
  assert.equal(result.backAt, now + 50 * hour)
})

test('warnings follow the limit with the least left', () => {
  for (const [week, state] of [[11, 'Available'], [10, 'Low'], [5, 'Prepare handoff']]) {
    const result = inCharge([row('5h', 62), row('week', week)], now)
    assert.equal(result.charge.key, 'week')
    assert.equal(result.state, state)
    assert.equal(result.blocked, false)
    assert.equal(result.backAt, null)
  }
})

test('a limit for one model group only blocks sessions in that group', () => {
  const rows = [row('5h', 62), row('week', 40), row('week-large', 0, {group: 'large'})]
  assert.equal(inCharge(rows, now, 'small').blocked, false)
  assert.equal(inCharge(rows, now).charge.key, 'week')
  assert.equal(inCharge(rows, now, 'large').blocked, true)
  assert.equal(inCharge(rows, now, 'large').charge.key, 'week-large')
})

test('stale, expired and count-only readings are neither clear nor blocked', () => {
  const ignored = [row('week', 0, {updated: now - 601000}), row('5h', 0, {reset: now}),
    row('requests', 0, {unit: 'count'})]
  assert.deepEqual(inCharge(ignored, now), {charge: null, state: 'Unknown', blocked: false, backAt: null})
  assert.deepEqual(inCharge([], now), {charge: null, state: 'Unknown', blocked: false, backAt: null})
  const result = inCharge([...ignored, row('5h', 62)], now)
  assert.equal(result.charge.value, 62)
  assert.equal(result.blocked, false)
})

test('a missing weekly reading leaves the 5-hour window in charge', () => {
  assert.equal(inCharge([row('5h', 30)], now).charge.key, '5h')
})

test('a tie goes to the limit that holds longer, and an unknown reset is never guessed', () => {
  assert.equal(inCharge([row('5h', 8), row('week', 8)], now).charge.key, 'week')
  const open = inCharge([row('5h', 0), row('week', 0, {reset: null})], now)
  assert.equal(open.charge.key, 'week')
  assert.equal(open.blocked, true)
  assert.equal(open.backAt, null)
})
