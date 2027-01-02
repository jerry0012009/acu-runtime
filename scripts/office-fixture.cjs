const fs=require('fs');const http=require('http');const requestLog=process.env.ACU_FIXTURE_REQUEST_LOG;
http.createServer((req,res)=>{let data="";req.on("data",d=>data+=d);req.on("end",()=>{let v;try{v=JSON.parse(data)}catch{}
const path=req.url.split('?')[0],model=v?.model;
console.log(req.method,path,model,data.includes("LOCAL_CHECK"),req.headers.authorization?.startsWith("Bearer local-demo-only")||req.headers['x-api-key']==="local-demo-only");
if(requestLog){try{fs.appendFileSync(requestLog,JSON.stringify({method:req.method,path,body:v||null})+'\n',{mode:0o600})}catch(error){console.error('fixture log failed',error.message)}}
if(path.endsWith('/models')){res.setHeader('Content-Type','application/json');return res.end(JSON.stringify({object:"list",data:["gpt-5.4","claude-sonnet-4-6"].map(id=>({id,object:"model"}))}))}
let t="ACU_LOCAL_TEST_OK"+(process.env.ACU_FIXTURE_RESPONSE_MARKER&&data.includes(process.env.ACU_FIXTURE_RESPONSE_MARKER)?" "+process.env.ACU_FIXTURE_RESPONSE_MARKER:""), events=[],full;
if(path.endsWith('/messages')){
let message={type:'message',role:'assistant',id:'msg_local',model,content:[],stop_reason:null,stop_sequence:null,usage:{input_tokens:30,output_tokens:1}};
full={...message,content:[{type:'text',text:t}],stop_reason:'end_turn'};
events=[{type:'message_start',message},{type:'content_block_start',index:0,content_block:{type:'text',text:''}},{type:'content_block_delta',index:0,delta:{type:'text_delta',text:t}},{type:'content_block_stop',index:0},{type:'message_delta',delta:{stop_reason:'end_turn',stop_sequence:null},usage:{output_tokens:8}},{type:'message_stop'}]
}else if(path.endsWith('/responses')){
const item={type:'message',id:'msg_test',role:'assistant',status:'completed',content:[{type:'output_text',text:t,annotations:[]}]};
let response={id:'resp_test',model,status:'in_progress',object:'response',created_at:Math.floor(Date.now()/1000),output:[]};full={...response,status:'completed',output:[item],usage:{input_tokens:30,output_tokens:8,total_tokens:38,input_tokens_details:{cached_tokens:0},output_tokens_details:{reasoning_tokens:0}}};
events=[{type:'response.created',response},{type:'response.output_item.added',output_index:0,item:{...item,status:'in_progress',content:[]}},{type:'response.output_text.delta',delta:t,output_index:0,content_index:0,item_id:'msg_test'},{type:'response.output_item.done',output_index:0,item},{type:'response.completed',response:full}]
}else{res.writeHead(404);return res.end('{}')}
if(!v?.stream){res.setHeader('Content-Type','application/json');return res.end(JSON.stringify(full))}
res.writeHead(200,{'Content-Type':'text/event-stream','Cache-Control':'no-cache'});events.forEach((e,i)=>res.write('event: '+e.type+'\ndata: '+JSON.stringify({...e,sequence_number:i})+'\n\n'));res.end()
})}).listen(17678,'127.0.0.1')
