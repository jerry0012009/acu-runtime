// Keep the full Paseo daemon alive behind Runtime's authenticated local proxy.
import {join} from 'node:path'
import {createInterface} from 'node:readline'
import * as fs from 'node:fs/promises'

const root=process.env.PASEO_HOME||process.cwd()
const input=createInterface({input:process.stdin})
const {value:password}=await input[Symbol.asyncIterator]().next()
if(!/^[a-f0-9]{64}$/.test(password)) throw new Error('Missing local authentication')
for(const name of Object.keys(process.env)) {
  if(/^PASEO_(RELAY_|APP_BASE_URL$|PASSWORD$|WEB_UI_DIST_DIR$)/i.test(name)) delete process.env[name]
}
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
// Every new Runtime session starts offline. Leave the live switch to Paseo;
// a launch override (even "0") would lock it in the Devices panel.
config.daemon={...config.daemon,listen:process.env.PASEO_LISTEN,
  mcp:{...config.daemon?.mcp,enabled:false,injectIntoAgents:false},
  mcpServer:{...config.daemon?.mcpServer,enabled:false},
  relay:{...config.daemon?.relay,enabled:false,requireProtectedSecurity:true}}
config.daemon.tools={...(config.daemon.tools||{}),enabled:config.daemon.tools?.enabled??true,groups:{...(config.daemon.tools?.groups||{})}}
for(const name of ['orchestration','schedules','changeRequests','browser']) config.daemon.tools.groups[name]??=true
config.agents={...(config.agents||{}),skills:{...(config.agents?.skills||{})}}
config.agents.skills.selection??={mode:'all'}
config.features={...(config.features||{}),webUi:{...(config.features?.webUi||{}),enabled:true}}
config.features.dictation??={enabled:false}
const temporaryConfig=`${configPath}.${process.pid}.tmp`
await fs.writeFile(temporaryConfig,JSON.stringify(config,null,2)+'\n',{mode:0o600})
await fs.rename(temporaryConfig,configPath)
// Give only Paseo's configuration loader the password, never a terminal or agent.
const {createPaseoDaemon,createRootLogger,loadConfig}=await import('@getpaseo/server')
const settings=loadConfig(root,{env:{...process.env,PASEO_PASSWORD:password}})
if(!settings.auth?.managedByEnv || settings.relayEnabled) throw new Error('Invalid local startup policy')
const logger=createRootLogger({log:settings.log},{paseoHome:root,file:false})
const daemon=await createPaseoDaemon(settings,logger)
let stopping=false
const stop=async()=>{
  if(stopping)return
  stopping=true
  try { await daemon.stop({keepTerminals:false}) }
  finally { process.exit(0) }
}
await daemon.start()
process.on('SIGTERM',stop)
process.on('SIGINT',stop)
input.on('close',stop)
if(input.closed) await stop()
