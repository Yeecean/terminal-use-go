import { writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { tmpdir } from 'node:os'
import { connect } from './mcp-stdio.mjs'
const ESC = String.fromCharCode(27)
const f = join(tmpdir(), 'tu-alt2.txt')
writeFileSync(f, [`${ESC}[?1049h`, `${ESC}[2J${ESC}[H`, `${ESC}[1;33mALT-SCREEN-MARK${ESC}[0m`, `${ESC}[2;1m中文宽字符 wide chars${ESC}[0m`, `plain line`].join('\r\n'), 'utf8')
const c = connect({ command: ['node', 'bin/terminal-use.js'], cwd: 'C:\\home\\Workspace\\projects\\_ref\\dl\\src\\terminal-use-df3a3d4531dbb63ece50ce534a5044bcca017c68' })
await c.initialize('shot-check')
await c.callTool('terminal_create', { label: 'alt', command: `Get-Content -Encoding UTF8 ${f}` })
await c.callTool('terminal_wait', { sessionId: 1, pattern: 'plain line', timeoutMs: 10000 })
const r = await c.callTool('terminal_screenshot', { sessionId: 1, filePath: 'C:\\home\\Workspace\\projects\\_ref\\alt-upstream.png' })
console.log(r.result.content.map(x => x.text ?? x.type).join(' | '))
c.close()

