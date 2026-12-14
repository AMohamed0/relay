// Clearance uses Swift JSONEncoder's default Date representation, seconds since 2001.
const epoch = Date.UTC(2001, 0, 1)
function timestamp(seconds) {
  const value = Math.round(epoch + seconds * 1000)
  if (!Number.isFinite(seconds) || !Number.isFinite(new Date(value).getTime()))
    throw new TypeError('Invalid time')
  return value
}

export function readSnapshot(input, now = Date.now()) {
  const at = timestamp(input.at)
  if (at > now + 60000 || !Array.isArray(input.rows) || input.rows.length > 256)
    throw new TypeError('Invalid snapshot')
  const keys = new Set()
  const rows = input.rows.map(({group, label, percent, count, updatedAt, reset}) => {
    const key = JSON.stringify([group, label])
    if (![group, label].every(s => typeof s === 'string' && s.length <= 128) ||
        !label.trim() || keys.has(key)) throw new TypeError('Invalid window')
    keys.add(key)
    const updated = updatedAt == null ? at : timestamp(updatedAt)
    const value = percent ?? count
    if (updated > now + 60000 || !Number.isFinite(value) || value < 0 ||
        (percent != null && (count != null || value > 100))) throw new TypeError('Invalid amount')
    return {key, group, label, updated, value, unit: percent == null ? 'count' : '%',
      reset: reset == null ? null : timestamp(reset)}
  })
  return {at, rows}
}

export function latest(current, incoming) {
  return current && current.at >= incoming.at ? current : incoming
}

export function stateFor(row, now = Date.now()) {
  if (row.reset != null && row.reset <= now) return 'Expired'
  if (now - row.updated > 600000 || row.updated > now + 60000) return 'Stale'
  if (row.value === 0) return 'Exhausted'
  if (row.unit === 'count') return 'Count'
  if (row.value <= 5) return 'Prepare handoff'
  if (row.value <= 10) return 'Low'
  return 'Available'
}

export function change(current, previous) {
  if (!previous || current.key !== previous.key || current.unit !== previous.unit ||
      current.reset == null || current.reset !== previous.reset || current.updated <= previous.updated)
    return null
  return current.value - previous.value
}
