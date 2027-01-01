// Keep the full Paseo daemon alive behind Runtime's authenticated local proxy.
import {spawn} from 'node:child_process'
import {join} from 'node:path'
import * as fs from 'node:fs/promises'
import killTree from 'tree-kill'

const root=process.env.PASEO_HOME||process.cwd()
const cli=join(import.meta.dirname,'node_modules/@getpaseo/cli/dist/index.js')
await fs.mkdir(root,{recursive:true})
const configPath=join(root,'config.json')
let config={version:1}
try {
  config=JSON.parse(await fs.readFile(configPath,'utf8'))
} catch(error) {
  if(error.code!=='ENOENT') throw error
}
config.version??=1
const defaultWorkspace=process.env.PASEO_DEFAULT_WORKSPACE
if(defaultWorkspace) {
  await fs.mkdir(defaultWorkspace,{recursive:true})
  config.worktrees={...(config.worktrees||{})}
  if(!config.worktrees.root) config.worktrees.root=defaultWorkspace
}
config.daemon={...(config.daemon||{}),listen:process.env.PASEO_LISTEN,mcp:{...(config.daemon?.mcp||{}),enabled:false},relay:{...(config.daemon?.relay||{}),enabled:false}}
config.daemon.tools={...(config.daemon.tools||{}),enabled:config.daemon.tools?.enabled??true,groups:{...(config.daemon.tools?.groups||{})}}
for(const name of ['orchestration','schedules','changeRequests','browser']) config.daemon.tools.groups[name]??=true
config.daemon.mcp.injectIntoAgents=false
config.agents={...(config.agents||{}),skills:{...(config.agents?.skills||{})}}
config.agents.skills.selection??={mode:'all'}
config.features={...(config.features||{}),webUi:{...(config.features?.webUi||{}),enabled:true}}
config.features.dictation??={enabled:false}
const temporaryConfig=`${configPath}.${process.pid}.tmp`
await fs.writeFile(temporaryConfig,JSON.stringify(config,null,2)+'\n',{mode:0o600})
await fs.rename(temporaryConfig,configPath)
const daemon=spawn(process.execPath,[cli,'daemon','run'],{
  cwd:root,
  env:{...process.env,PASEO_HOME:root,PASEO_WEB_UI_ENABLED:'1',PASEO_RELAY_ENABLED:'0',PASEO_MCP_ENABLED:'0'},
  // Paseo's CLI reads process.stdout while loading. Give the hidden Windows
  // process writable pipes and forward both streams to Runtime diagnostics.
  stdio:['ignore','pipe','pipe'],
  detached:process.platform!=='win32',
  windowsHide:true,
})
daemon.stdout.pipe(process.stdout,{end:false})
daemon.stderr.pipe(process.stderr,{end:false})
let stopping=false
const stop=()=>{
  if(stopping)return
  stopping=true
  if(daemon.pid&&daemon.exitCode===null&&daemon.signalCode===null) {
    killTree(daemon.pid,'SIGKILL',error=>{
      if(error&&daemon.exitCode===null&&daemon.signalCode===null) {
        console.error('Paseo shutdown failed:',error)
        daemon.kill('SIGKILL')
      }
    })
  }
}
daemon.on('error',error=>console.error('Paseo process failed:',error))
daemon.on('close',(code,signal)=>{
  if(!stopping)console.error(`Paseo daemon exited (${signal||code})`)
  process.exitCode=stopping?0:(code||1)
  process.stdin.destroy()
})
process.on('SIGTERM',stop)
process.on('SIGINT',stop)
process.stdin.on('end',stop)
process.stdin.resume()
