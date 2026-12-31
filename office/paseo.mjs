// Keep the full Paseo daemon alive behind Runtime's authenticated local proxy.
import {spawn} from 'node:child_process'
import {createInterface} from 'node:readline'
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
config.daemon={...(config.daemon||{}),listen:process.env.PASEO_LISTEN,mcp:{...(config.daemon?.mcp||{}),enabled:false},relay:{...(config.daemon?.relay||{}),enabled:false}}
config.daemon.mcp.injectIntoAgents=false
config.features={...(config.features||{}),webUi:{...(config.features?.webUi||{}),enabled:true}}
const temporaryConfig=`${configPath}.${process.pid}.tmp`
await fs.writeFile(temporaryConfig,JSON.stringify(config,null,2)+'\n',{mode:0o600})
await fs.rename(temporaryConfig,configPath)
const daemon=spawn(process.execPath,[cli,'daemon','run'],{
  cwd:root,
  env:{...process.env,PASEO_HOME:root,PASEO_WEB_UI_ENABLED:'1',PASEO_RELAY_ENABLED:'0',PASEO_MCP_ENABLED:'0'},
  stdio:['ignore','ignore','ignore'],
  detached:true,
  windowsHide:true,
})
const stop=async()=>{
  if(daemon.exitCode===null) await new Promise(resolve=>killTree(daemon.pid,'SIGKILL',resolve))
  process.exit()
}
process.on('SIGTERM',stop)
process.on('SIGINT',stop)
process.stdin.on('end',stop)
await new Promise(resolve=>setTimeout(resolve,300))
if(daemon.exitCode!==null)process.exit(1)
for await(const line of createInterface({input:process.stdin})) {
  if(line.trim()==='stop')break
}
stop()
