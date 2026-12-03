// Exercises the local attach protocol against a terminal-use server: initial
// replay, resize, bidirectional data and detach.
// Usage: node tests/tools/probe-attach.mjs --out <file> [--cwd <dir>] -- <server command...>
import net from 'node:net'
import { mkdirSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { tmpdir } from 'node:os'
import { connect, parseArgs } from './mcp-stdio.mjs'

const FRAME_DATA = 0x01
const FRAME_RESIZE = 0x02
const FRAME_DETACH = 0xff
const FRAME_NAMES = { [FRAME_DATA]: 'DATA', [FRAME_RESIZE]: 'RESIZE', [FRAME_DETACH]: 'DETACH' }

const workDir = process.platform === 'win32' ? 'C:\\p0probe' : '/tmp/p0probe'
mkdirSync(workDir, { recursive: true })

const options = parseArgs(process.argv.slice(2))
const client = connect(options)
await client.initialize('probe-attach')

const sessionId = 1
const attachPath = process.platform === 'win32'
  ? `\\\\.\\pipe\\terminal-use-${client.pid}-${sessionId}`
  : join(tmpdir(), `terminal-use-${process.getuid?.() ?? 'user'}`, `${client.pid}-${sessionId}.sock`)

const wait = ms => new Promise(resolve => setTimeout(resolve, ms))
const encode = (type, payload = '') => {
  const body = Buffer.from(payload, 'utf8')
  const frame = Buffer.alloc(5 + body.length)
  frame[0] = type
  frame.writeUInt32BE(body.length, 1)
  body.copy(frame, 5)
  return frame
}

const steps = []
const record = async (name, args) => {
  const message = await client.callTool(name, args)
  const result = message.result ?? {}
  const text = (result.content ?? []).filter(c => c.type === 'text').map(c => c.text).join('\n')
  steps.push({ name, args, isError: result.isError === true, text })
  console.error(`${name} isError=${result.isError === true} :: ${text.split('\n')[0].slice(0, 90)}`)
  return text
}

await record('terminal_create', { label: 'attach-probe', cols: 80, rows: 24, cwd: workDir })

// The socket only exists once the session does, so connecting has to wait.
const frames = []
const startedAt = Date.now()
let closeObservedAt = null
const socket = net.connect(attachPath)
let pending = Buffer.alloc(0)

socket.on('data', chunk => {
  pending = Buffer.concat([pending, chunk])
  while (pending.length >= 5) {
    const type = pending[0]
    const length = pending.readUInt32BE(1)
    if (pending.length < 5 + length) break
    const payload = pending.subarray(5, 5 + length)
    frames.push({
      atMs: Date.now() - startedAt,
      type: FRAME_NAMES[type] ?? type,
      length,
      preview: payload.toString('utf8').slice(0, 160).replace(/\u001b/g, '<ESC>')
    })
    pending = pending.subarray(5 + length)
  }
})
socket.on('close', () => { closeObservedAt = Date.now() - startedAt })
socket.on('error', err => { frames.push({ atMs: Date.now() - startedAt, error: String(err) }) })

await wait(1500) // replay is written as soon as the socket is accepted
const dataFrames = frames.filter(f => f.type === 'DATA')
console.error(`frames after connect: ${frames.length} (${dataFrames.length} DATA)`)

// Resize is client -> server only; the server applies it to the session.
socket.write(encode(FRAME_RESIZE, '100,40'))
await wait(500)
const afterResize = await record('terminal_read', { sessionId, rows: 3 })

// Input from the attached client reaches the shell and comes back as broadcast.
socket.write(encode(FRAME_DATA, 'echo attach-hello\r'))
await wait(1200)
const afterTyping = await record('terminal_read', { sessionId, rows: 40 })

socket.write(encode(FRAME_DETACH))
await wait(1000)
await record('terminal_destroy', { sessionId })

writeFileSync(options.out, JSON.stringify({
  capturedAt: new Date().toISOString(),
  client: { platform: process.platform, arch: process.arch, node: process.version },
  serverCommand: options.command,
  attachPath,
  frames,
  steps,
  closeObservedAt
}, null, 2) + '\n')

const checks = [
  ['replay-received', dataFrames.length > 0],
  ['resize-applied', afterResize.includes('999x999')],
  ['input-echoed', afterTyping.includes('attach-hello')],
  ['detach-closed-socket', closeObservedAt !== null]
]
for (const [name, ok] of checks) console.error(`${ok ? 'PASS' : 'FAIL'}  ${name}`)
if (checks.some(([, ok]) => !ok)) process.exitCode = 1
client.close()

