// Captures `initialize` and `tools/list` from an MCP stdio server.
// Usage: node tests/tools/export-tools-list.mjs --out <file> [--cwd <dir>] -- <server command...>
import { createRequire } from 'node:module'
import { writeFileSync } from 'node:fs'
import { connect, parseArgs } from './mcp-stdio.mjs'

const options = parseArgs(process.argv.slice(2))
const client = connect(options)

const initialize = await client.initialize('export-tools-list')
const list = await client.request('tools/list', {})

writeFileSync(options.out, JSON.stringify({
  capturedAt: new Date().toISOString(),
  client: { platform: process.platform, arch: process.arch, node: process.version },
  serverCommand: options.command,
  initialize: initialize.result,
  toolsList: list.result
}, null, 2) + '\n')

console.error(`captured ${list.result?.tools?.length ?? 0} tools -> ${options.out}`)
client.close()
