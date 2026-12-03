// Minimal MCP stdio client used by the P0 baseline tools.
// Speaks newline-delimited JSON-RPC 2.0, the framing the MCP stdio transport uses.
import { spawn } from 'node:child_process'

export function parseArgs(argv) {
  const options = {}
  let i = 0
  for (; i < argv.length; i++) {
    const arg = argv[i]
    if (arg === '--') { i++; break }
    if (arg === '--cwd') { options.cwd = argv[++i]; continue }
    if (arg === '--out') { options.out = argv[++i]; continue }
    throw new Error(`Unknown option ${arg}`)
  }
  options.command = argv.slice(i)
  if (!options.command.length) throw new Error('Missing server command after --')
  if (!options.out) throw new Error('Missing --out <file>')
  return options
}

export function connect({ command, cwd }) {
  const child = spawn(command[0], command.slice(1), { cwd, stdio: ['pipe', 'pipe', 'pipe'] })
  child.stderr.on('data', chunk => process.stderr.write('[server] ' + chunk))

  let buffer = ''
  let nextId = 1
  const pending = new Map()

  child.stdout.on('data', chunk => {
    buffer += chunk.toString('utf8')
    let index
    while ((index = buffer.indexOf('\n')) >= 0) {
      const line = buffer.slice(0, index).trim()
      buffer = buffer.slice(index + 1)
      if (!line) continue
      const message = JSON.parse(line)
      const resolve = pending.get(message.id)
      if (resolve) { pending.delete(message.id); resolve(message) }
    }
  })

  const send = message => child.stdin.write(JSON.stringify(message) + '\n')
  const request = (method, params, timeoutMs = 60000) => new Promise((resolve, reject) => {
    const id = nextId++
    const timer = setTimeout(() => { pending.delete(id); reject(new Error(`timeout: ${method}`)) }, timeoutMs)
    pending.set(id, message => { clearTimeout(timer); resolve(message) })
    send({ jsonrpc: '2.0', id, method, params })
  })

  const initialize = async (clientName) => {
    const message = await request('initialize', {
      protocolVersion: '2025-06-18',
      capabilities: {},
      clientInfo: { name: clientName, version: '1.0.0' }
    })
    send({ jsonrpc: '2.0', method: 'notifications/initialized' })
    return message
  }

  // Keep the exit code the caller set: a failed assertion must fail the run.
  const close = () => { child.stdin.end(); setTimeout(() => process.exit(process.exitCode ?? 0), 300) }

  return { pid: child.pid, request, initialize, close, callTool: (name, args, timeoutMs) => request('tools/call', { name, arguments: args }, timeoutMs) }
}
