// Records what happens at the session cap: 51 creates on a server whose cap is
// 50 must evict the least-recently-used session and keep the rest.
// Usage: node tests/tools/probe-caps.mjs --out <file> [--cwd <dir>] -- <server command...>
import { mkdirSync, writeFileSync } from 'node:fs'
import { connect, parseArgs } from './mcp-stdio.mjs'

const workDir = process.env.TERMINAL_USE_PROBE_WORKDIR ?? (process.platform === 'win32' ? 'C:\\p0probe' : '/tmp/p0probe')
mkdirSync(workDir, { recursive: true })

const options = parseArgs(process.argv.slice(2))
const client = connect(options)
await client.initialize('probe-caps')

const steps = []
const record = async (name, args) => {
  const startedAt = Date.now()
  const message = await client.callTool(name, args, 120000)
  const result = message.result ?? {}
  const text = (result.content ?? []).filter(c => c.type === 'text').map(c => c.text).join('\n')
  steps.push({ name, args, durationMs: Date.now() - startedAt, isError: result.isError === true, text })
  return text
}

const createStartedAt = Date.now()
const createDurations = []
let createFailures = 0
for (let i = 1; i <= 51; i++) {
  const at = Date.now()
  const message = await client.callTool('terminal_create', { label: `cap-${i}`, shell: 'cmd.exe', cwd: workDir }, 120000)
  createDurations.push(Date.now() - at)
  if (message.error || !message.result || message.result.isError === true) createFailures++
}
const createMs = Date.now() - createStartedAt

const listText = await record('terminal_list', {})
const live = /^(\d+) live session\(s\)/m.exec(listText)?.[1] ?? 'unknown'
const tombstones = (listText.match(/tombstoned: (\w+)/g) ?? []).length

// Touching an evicted id respawns it under the same id and reports why.
const evictedTouch = await record('terminal_read', { sessionId: 1, rows: 3 })
const afterText = await record('terminal_list', {})
const liveAfterRevival = /^(\d+) live session\(s\)/m.exec(afterText)?.[1] ?? 'unknown'
const tombstonesAfterRevival = (afterText.match(/tombstoned: (\w+)/g) ?? []).length

writeFileSync(options.out, JSON.stringify({
  capturedAt: new Date().toISOString(),
  client: { platform: process.platform, arch: process.arch, node: process.version },
  serverCommand: options.command,
  createMs,
  createFailures,
  createDurationsMs: createDurations,
  live,
  tombstones,
  liveAfterRevival,
  tombstonesAfterRevival,
  steps,
  evictedTouch
}, null, 2) + '\n')

const checks = [
  ['cap-reached', live === '50'],
  ['eviction-tombstone', tombstones >= 1],
  ['evicted-notice', /evicted/i.test(evictedTouch)],
  ['evicted-call-is-error', steps[1]?.isError === true],
  ['no-create-failures', createFailures === 0],
  ['revival-stays-within-cap', liveAfterRevival === '50'],
  ['revival-evicts-one', tombstonesAfterRevival === 1]
]
console.error(`created 51 sessions in ${createMs}ms; live=${live}; tombstone lines=${tombstones}`)
for (const [name, ok] of checks) console.error(`${ok ? 'PASS' : 'FAIL'}  ${name}`)
if (checks.some(([, ok]) => !ok)) process.exitCode = 1
client.close()
