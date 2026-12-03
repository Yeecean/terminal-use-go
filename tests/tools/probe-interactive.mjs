// Records the interactive-tool call sequence against a terminal-use server.
// Usage: node tests/tools/probe-interactive.mjs --out <file> [--cwd <dir>] -- <server command...>
import { mkdirSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { connect, parseArgs } from './mcp-stdio.mjs'

const workDir = process.platform === 'win32' ? 'C:\\p0probe' : '/tmp/p0probe'
mkdirSync(workDir, { recursive: true })

const options = parseArgs(process.argv.slice(2))
const client = connect(options)
await client.initialize('probe-interactive')

// A free-standing ANSI file: alternate screen, colours and wide CJK text, with
// no exit sequence so the screen can be inspected while it is still active.
const altScreenFile = join(workDir, 'p0-alt.txt')
const ESC = String.fromCharCode(27)
writeFileSync(altScreenFile, [
  `${ESC}[?1049h`,
  `${ESC}[2J${ESC}[H`,
  `${ESC}[1;33mALT-SCREEN-MARK${ESC}[0m`,
  `${ESC}[2;1m中文宽字符 wide chars${ESC}[0m`,
  `plain line`
].join('\r\n'), 'utf8')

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
      : { type: item.type, text: item.text })
  })
  const step = steps[steps.length - 1]
  const head = (step.content[0]?.text ?? '').split('\n')[0].slice(0, 100)
  console.error(`${name} ${step.durationMs}ms isError=${step.isError} :: ${head}`)
  return step
}

// --- interactive tools on one shell session -------------------------------
await run('terminal_create', { label: 'interactive', shell: 'cmd.exe', cols: 100, rows: 30, cwd: workDir })
await run('terminal_type', { sessionId: 1, text: 'echo typed-line' })
await run('terminal_press', { sessionId: 1, key: 'Enter' })
await run('terminal_read', { sessionId: 1, rows: 8 })
await run('terminal_type', { sessionId: 1, text: 'paste-a\npaste-b', paste: true })
await run('terminal_press', { sessionId: 1, key: 'Ctrl+C' })
await run('terminal_read', { sessionId: 1, rows: 6 })
await run('terminal_click', { sessionId: 1, col: 10, row: 5 })
await run('terminal_click', { sessionId: 1, col: 10, row: 5, preview: false })
await run('terminal_scroll', { sessionId: 1, direction: 'up', amount: 2 })
await run('terminal_resize', { sessionId: 1, cols: 100, rows: 40 })
await run('terminal_read', { sessionId: 1, rows: 3 })
await run('terminal_batch', {
  sessionId: 1,
  actions: [{ type: 'type', text: 'echo batch-ok' }, { type: 'press', key: 'Enter' }]
})
await run('terminal_read', { sessionId: 1, rows: 6 })

// --- scrollback paging ----------------------------------------------------
await run('terminal_type', { sessionId: 1, text: 'for /l %i in (1,1,150) do @echo line-%i' })
await run('terminal_press', { sessionId: 1, key: 'Enter' })
await run('terminal_wait', { sessionId: 1, until: 'quiet', quietMs: 500, timeoutMs: 20000 })
await run('terminal_read', { sessionId: 1, page: 0, rows: 10 })
await run('terminal_read', { sessionId: 1, page: 1, rows: 10 })
await run('terminal_screenshot', { sessionId: 1, page: 1 })

// --- alternate screen and wide characters --------------------------------
await run('terminal_create', { label: 'altscreen', command: `Get-Content -Encoding UTF8 ${altScreenFile}` })
await run('terminal_wait', { sessionId: 2, pattern: 'ALT-SCREEN-MARK', timeoutMs: 10000 })
await run('terminal_read', { sessionId: 2, rows: 30 })
await run('terminal_screenshot', { sessionId: 2 })

// --- soft reset -----------------------------------------------------------
await run('terminal_reset', { sessionId: 1 })
await run('terminal_read', { sessionId: 1, rows: 3 })

await run('terminal_destroy', { sessionId: 2 })
await run('terminal_destroy', { sessionId: 1 })

writeFileSync(options.out, JSON.stringify({
  capturedAt: new Date().toISOString(),
  client: { platform: process.platform, arch: process.arch, node: process.version },
  serverCommand: options.command,
  steps
}, null, 2) + '\n')
client.close()
