import { connect } from './mcp-stdio.mjs'
const c = connect({ command: ['node', 'bin/terminal-use.js'], cwd: 'C:\\home\\Workspace\\projects\\_ref\\dl\\src\\terminal-use-df3a3d4531dbb63ece50ce534a5044bcca017c68' })
await c.initialize('wsl-nested')
const call = async (name, args) => {
  const m = await c.callTool(name, args)
  const text = (m.result.content ?? []).filter(x => x.type === 'text').map(x => x.text).join('\n')
  console.log(`--- ${name} isError=${m.result.isError === true}`)
  console.log(text.split('\n').slice(0, 2).join('\n'))
  return text
}
await call('terminal_create', { label: 'wsl', cols: 100, rows: 30, cwd: 'C:\\p0probe' })
await call('terminal_type', { sessionId: 1, text: 'wsl.exe -e bash -lc "uname -s; echo marker-$((6*7))"' })
await call('terminal_press', { sessionId: 1, key: 'Enter' })
const waited = await call('terminal_wait', { sessionId: 1, pattern: 'marker-42', timeoutMs: 40000 })
const read = await call('terminal_read', { sessionId: 1, rows: 30 })
await call('terminal_destroy', { sessionId: 1 })
c.close()
console.log('RESULT marker=' + read.includes('marker-42') + ' linux=' + /^Linux$/m.test(read))
console.log(read.split('\n').filter(l => l.includes('marker') || l === 'Linux').join(' | '))
