// Records a deterministic call sequence against a terminal-use server.
// Usage: node tests/tools/probe-reference.mjs --out <file> [--cwd <dir>] -- <server command...>
// Dynamic fields (pid, cwd, durations, exit at) are recorded as-is; compare them
// only after normalization, see tests/testdata/upstream/README.md.
import { writeFileSync } from 'node:fs'
import { connect, parseArgs } from './mcp-stdio.mjs'

const options = parseArgs(process.argv.slice(2))
const client = connect(options)
await client.initialize('probe-reference')

const steps = []
const run = async (name, args) => {
  const startedAt = Date.now()
  const message = await client.callTool(name, args)
  const result = message.result ?? {}
  steps.push({
    name,
    args,
    durationMs: Date.now() - startedAt,
    isError: result.isError === true,
    error: message.error,
    content: (result.content ?? []).map(item => item.type === 'image'
      ? { type: 'image', mimeType: item.mimeType, base64Length: (item.data ?? '').length, startsWith: (item.data ?? '').slice(0, 16) }
      : { type: item.type, text: item.text }),
    structuredContent: result.structuredContent
  })
  const first = steps[steps.length - 1]
  const head = (first.content[0]?.text ?? '').split('\n')[0].slice(0, 110)
  console.error(`${name} ${first.durationMs}ms isError=${first.isError} :: ${head}`)
}

await run('terminal_list', {})
await run('terminal_create', { label: 'probe', cols: 80, rows: 24 })
await run('terminal_type', { sessionId: 1, text: 'echo hello-p0' })
await run('terminal_wait', { sessionId: 1, until: 'command', timeoutMs: 10000 })
await run('terminal_read', { sessionId: 1, rows: 6 })
await run('terminal_screenshot', { sessionId: 1 })
await run('terminal_create', { command: 'cmd /c exit 3' })
await run('terminal_read', { sessionId: 2, rows: 4 })
await run('terminal_type', { sessionId: 2, text: 'whoami' })
await run('terminal_reset', { sessionId: 2, hardReset: true })
await run('terminal_list', {})
await run('terminal_read', { sessionId: 999 })
await run('terminal_destroy', { sessionId: 2 })
await run('terminal_destroy', { sessionId: 1 })
await run('terminal_list', {})

writeFileSync(options.out, JSON.stringify({
  capturedAt: new Date().toISOString(),
  client: { platform: process.platform, arch: process.arch, node: process.version },
  serverCommand: options.command,
  steps
}, null, 2) + '\n')
client.close()
