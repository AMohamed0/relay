// The host supplies a verified provider reading and the active task assignment.
// A reminder can offer review. It never grants the assignment write access.
export function shouldPromptReturn(watch, reading, now = Date.now()) {
  if (watch?.status !== 'waiting' || !reading) return false
  for (const key of ['task', 'attempt', 'provider', 'account', 'key']) {
    if (!watch[key] || reading[key] !== watch[key]) return false
  }
  return reading.unit === '%' && Number.isFinite(reading.value) &&
    reading.value > 10 && reading.value <= 100 &&
    Number.isFinite(watch.reset) && Number.isFinite(reading.reset) &&
    Number.isFinite(reading.updated) && reading.updated >= watch.reset &&
    reading.updated <= now && now - reading.updated <= 600000 && reading.reset > now
}
