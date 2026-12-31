// Run in a clean target containing package*.json and npm ci --ignore-scripts.
import {join,dirname} from 'node:path'
import {mkdir,rename,readdir,rm,copyFile,access} from 'node:fs/promises'
const platform=process.argv[2]||process.platform, arch=process.argv[3]||process.arch
const win=platform==='win32', suffix=win?'.exe':''
const packageArch=arch==='amd64'?'x64':arch
const target=(arch==='arm64'?'aarch64':'x86_64')+'-'+(win?'pc-windows-msvc':platform==='darwin'?'apple-darwin':'unknown-linux-musl')
const deps='node_modules',bin='bin'
await mkdir(bin,{recursive:true})
await copyFile(join(import.meta.dirname,'paseo.mjs'),'paseo.mjs')
await copyFile(win?join(deps,'node-win-x64/bin/node.exe'):process.execPath,join(bin,'node'+suffix))
if(platform==='darwin'){
  const nodeLib=join(dirname(dirname(process.execPath)),'lib')
  await mkdir('lib',{recursive:true})
  for(const name of await readdir(nodeLib))if(name.startsWith('libnode.')&&name.endsWith('.dylib'))await copyFile(join(nodeLib,name),join('lib',name))
}
if(win)await rm(join(deps,'node-win-x64/bin'),{recursive:true})
const vendor=join(deps,'@openai','codex-'+platform+'-'+packageArch,'vendor',target)
for(const sub of ['codex','path']){
  for(const name of await readdir(join(vendor,sub)))await rename(join(vendor,sub,name),join(bin,name))
}
await access(join(bin,'codex'+suffix))
await access(join(deps,'@anthropic-ai','claude-agent-sdk-'+platform+'-'+packageArch,'claude'+suffix))
await rm(join(deps,'.bin'),{recursive:true,force:true})
for(const file of await readdir(deps,{recursive:true})){
  if(file.endsWith('.map') || /\.d\.[mc]?ts$/.test(file))await rm(join(deps,file),{force:true})
}
