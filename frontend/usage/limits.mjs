import { stateFor } from './usage.mjs'

// A provider can have several limits at once. The verified limit with the least
// left is in charge, and any verified limit at zero blocks the provider.
// Stale, expired and count-only rows are ignored: they are never read as clear
// and never as blocked. A limit for one model group applies only to that group.
export function verified(rows, now = Date.now(), group = '') {
  return rows.filter(row => (row.group === '' || row.group === group) &&
    row.unit === '%' && !['Expired', 'Stale'].includes(stateFor(row, now)))
}

export function inCharge(rows, now = Date.now(), group = '') {
  const live = verified(rows, now, group)
  if (!live.length) return {charge: null, state: 'Unknown', blocked: false, backAt: null}
  const until = row => row.reset ?? Infinity
  const charge = live.reduce((a, b) =>
    b.value < a.value || (b.value === a.value && until(b) > until(a)) ? b : a)
  const used = live.filter(row => row.value === 0)
  // The provider is back when every exhausted limit has reset. Without a reset
  // time that moment is unknown, and it is never guessed from the clock.
  const backAt = used.length && used.every(row => row.reset != null)
    ? Math.max(...used.map(row => row.reset)) : null
  return {charge, state: stateFor(charge, now), blocked: used.length > 0, backAt}
}
