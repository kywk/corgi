// Project-scoped operations views. All dispatches, costs and node changes use local fixtures.
const opsState = { target: '', fault: 'normal', lastRun: '', query: '', page: 0, ledger: 'all' };
const opsStyle = document.createElement('style');
opsStyle.textContent = `
.ops-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,210px),1fr));gap:16px}
.ops-form{display:flex;align-items:end;gap:14px;flex-wrap:wrap;margin:20px 0}
.ops-form label{flex:1;min-width:min(190px,100%)}
.ops-map{background:#173944;color:#fff;border-radius:12px;padding:24px;display:grid;grid-template-columns:minmax(0,1fr) 24px minmax(0,1fr) 24px minmax(0,1.7fr);align-items:center}
.ops-map small{color:#c5dbe0}.ops-station{border:1px solid #729298;padding:14px;border-radius:8px;background:#214750;overflow-wrap:anywhere}.ops-station+.ops-station{margin-top:7px}.ops-station small,.ops-station b{display:block}.ops-path{height:1px;background:#a8cbc7}
.ops-table-wrap{max-width:100%;overflow:auto}.ops-table{width:100%;border-collapse:collapse;text-align:left;font-size:14px}.ops-table th,.ops-table td{padding:11px 14px;border-bottom:1px solid #e3e7ea;white-space:nowrap}.ops-table thead th{background:#eef3f5}.ops-table th:first-child{position:sticky;left:0;background:white}
.ops-log{padding:8px 18px;overflow-wrap:anywhere}.ops-log summary{cursor:pointer;padding:10px 0}.ops-log p{margin:6px 0}.ops-trace{padding-left:24px}.ops-trace li{margin:10px 0}.ops-trace small{display:block}
@media(max-width:750px){.ops-map{grid-template-columns:1fr;gap:0}.ops-path{height:14px;width:1px;margin-left:25px}.ops-map{padding:16px}}
`;
opsStyle.textContent += `
body main .job-filters > label { margin:0 }
.job-register .job-row { padding:0;border-top:1px solid #dae3e8 }
.job-register .job-row > summary,.job-register .job-head { display:grid;grid-template-columns:minmax(190px,1.4fr) minmax(140px,1fr) 75px minmax(112px,.65fr) 96px;gap:12px;align-items:center;padding:11px 18px }
.job-register .job-head { background:#edf3f5;font-size:13px;color:#486071 }
.job-row > summary { cursor:pointer;list-style:none }
.job-row > summary::-webkit-details-marker { display:none }
.job-row > summary:hover,.job-row[open] > summary { background:#f1f7f8 }
.job-row summary strong,.job-row summary small { display:block;overflow-wrap:anywhere }
.job-row summary strong:before { content:'›';margin-right:8px;color:#17647c }
.job-row[open] summary strong:before { content:'⌄' }
.job-row .tag { justify-self:start }
.job-body { padding:16px 20px;background:#f9fbfc }
.job-body details { margin-top:14px }
.job-body details summary { cursor:pointer;font-weight:600 }
@media(max-width:1050px){
.job-register .job-head {display:none}
.job-register .job-row > summary { grid-template-columns:1fr 1fr auto }
.job-row .job-time,.job-row .job-measure { font-size:13px;color:#506674 }
}
@media(max-width:600px){
.job-register .job-row > summary {grid-template-columns:minmax(0,1fr) auto;gap:6px 12px;padding:12px}
.job-row .tag {grid-row:1;grid-column:2}
.job-row .job-worker {grid-column:1/-1}
.job-body {padding:12px}
}
`;
document.head.append(opsStyle);

function opsTable(headers, rows) {
  if (!rows.length) return '<div class="empty">此範圍尚無紀錄。</div>';
  return '<div class="ops-table-wrap"><table class="ops-table"><thead><tr>'+headers.map(h=>'<th scope="col">'+esc(h)+'</th>').join('')+'</tr></thead><tbody>'+rows.map(cols=>'<tr>'+cols.map((value,i)=>i?'<td>'+value+'</td>':'<th scope="row">'+value+'</th>').join('')+'</tr>').join('')+'</tbody></table></div>';
}
function opsStation(title, heading, detail) {
  return '<div class="ops-station"><small>'+esc(title)+'</small><b>'+esc(heading)+'</b><small>'+esc(detail)+'</small></div>';
}
function opsTargets() {
  return live().map(id=>get('group',id)||get('agent',id)).filter(x=>x && x.p===p);
}
function simulate() {
  if (allowed('route')) go('route');
}
function opsPolicy(agent,target){
  return typeof Governance!=='undefined' && Governance.resolve ? Governance.resolve(agent,target.members?target:null) : {blocked:[],resources:[],company:''};
}
function opsRoute() {
  if (!pr()) return '<h1>調度演練</h1><p>請先建立專案。</p>';
  const targets=opsTargets();
  const target=targets.find(t=>t.id===opsState.target)||targets[0];
  if (!target) return '<h1>調度演練</h1><p>此專案尚未發布 Agent 或 Group。</p>';
  const members=target.members?target.members.map(id=>get('agent',id)).filter(Boolean):[target];
  const fields='<label>已發布的調用目標<select onchange="opsState.target=this.value;opsState.lastRun=\'\';render()">'+options(targets,target.id)+'</select></label>';
  const fault='<label>演練情境<select onchange="opsState.fault=this.value;opsState.lastRun=\'\';render()">'+options([{id:'normal',name:'正常請求'},{id:'timeout',name:'首個可用 Agent 逾時'},{id:'unavailable',name:'所有可用 Agent 逾時'}],opsState.fault)+'</select></label>';
  const topology='<div class="ops-map">'+opsStation('調用來源',pr().name,'Project '+p)+'<i class="ops-path"></i>'+opsStation(target.members?'Agent Group':'直接呼叫',target.name,target.strategy||'單一 Agent')+'<i class="ops-path"></i><div>'+members.map((a,i)=>opsStation((target.members?'成員 '+(i+1)+' · ':'')+(avail(a)&&!opsPolicy(a,target).blocked.length?'可調用':'資源、授權或模型未就緒'),a.name,name('provider',a.v)+' ／ '+a.model)).join('')+'</div></div>';
  const last=jobsForProject(30).find(j=>j.id===opsState.lastRun);
  return '<h1>調度演練</h1><p class="muted">選擇已發布目標，追蹤專案到實際模型的路徑。演練會留下示範工作與計量紀錄。</p><div class="ops-form">'+fields+fault+(canEdit('agent')?action('執行演練','opsDispatch()','primary'):'')+'</div>'+topology+(last?'<section class="panel"><div><h2>演練結果 · '+last.status+'</h2>'+opsTrace(last)+action('開啟工作明細',"opsOpenJob('"+last.id+"')")+'</div></section>':'');
}
function opsDispatch() {
  if (!allowed('route')||!canEdit('agent')) return;
  const targets=opsTargets(),target=targets.find(t=>t.id===opsState.target)||targets[0];
  if (!target) return;
  let agents=target.members?target.members.map(id=>get('agent',id)).filter(Boolean):[target];
  if (target.strategy==='輪流分流' && agents.length) {
    const start=(target.turn||0)%agents.length;
    agents=agents.slice(start).concat(agents.slice(0,start));
    target.turn=(target.turn||0)+1;
  }
  const attempts=[];
  let winner, timedOut=false;
  for (const a of agents) {
    const policy=opsPolicy(a,target);
    const eligible=avail(a)&&!policy.blocked.length;
    let limitReason='';
    if(eligible && pr().budgetMode==='hard'){
      const now=new Date().toISOString().slice(0,7);
      const used=db.jobs.filter(j=>j.p===p && new Date(j.time).toISOString().slice(0,7)===now).reduce((s,j)=>s+j.cost+(j.held||0),0);
      const bound=Math.max(0.0024,(520*db.rates.input+180*db.rates.output)/1e6);
      if(used+attempts.filter(row=>row.outcome.startsWith('失敗')).length*0.0024+bound>pr().budget)limitReason='已達專案模型成本硬上限';
    }
    if(eligible&&!limitReason&&typeof ProjectLimits!=='undefined')limitReason=ProjectLimits.reserve();
    const ready=eligible&&!limitReason;
    const timeout=ready && (opsState.fault==='unavailable'||(opsState.fault==='timeout'&&!timedOut));
    attempts.push({agent:a.name,endpoint:name('provider',a.v),model:a.model,
      outcome:limitReason?'略過 · '+limitReason:policy.blocked.length?'略過 · '+policy.blocked.join('、'):!ready?'略過 · 模型停用或未授權':timeout?'失敗 · 上游回應逾時':'完成 · 模型已回覆'});
    if (timeout) timedOut=true;
    if (ready && !timeout) {winner=a;break}
  }
  addJob(target.id,winner);
  const job=db.jobs[0];
  job.attempts=attempts;
  job.agentId=winner?.id||'';
  job.revision=pr().rev;
  job.taskFee=winner?0.01:0;
  if(winner){
    const policy=opsPolicy(winner,target);
    job.detail+=([policy.company,...policy.resources].filter(Boolean).length?' ／ 生效版本 '+[policy.company,...policy.resources].filter(Boolean).join('、'):'');
  }
  job.ms=(winner?780:0)+attempts.filter(a=>a.outcome.startsWith('失敗')).length*4000;
  job.held=attempts.filter(a=>a.outcome.startsWith('失敗')).length*0.0024;
  job.status=winner?'完成':'失敗';
  if (!winner) job.detail=timedOut?'上游逾時，無可用的後續路徑':'沒有已授權且啟用的模型';
  opsState.lastRun=job.id;
  saveState();render();
}
function opsOpenJob(id) {
  if (!allowed('jobs')) return;
  opsState.query=id;opsState.page=0;jobStatus='全部';go('jobs');
  const details=document.querySelector('.ops-log');
  if (details) {details.open=true;details.scrollIntoView({block:'nearest'});}
}
function opsTrace(j) {
  const steps=j.attempts||[{agent:j.agent,endpoint:j.provider,model:j.model,outcome:j.status}];
  const entries=steps.map((a,i)=>'<li><b>'+esc(a.agent)+'</b> · '+esc(a.outcome)+'<small>'+esc(a.endpoint)+' ／ '+esc(a.model)+' · 路徑 '+(i+1)+'</small></li>').join('');
  return '<ol class="ops-trace"><li>專案受理 · '+esc(j.targetName)+'<small>'+esc(when(j.time))+' ／ '+esc(j.id)+'</small></li>'+entries+'</ol><p>'+esc(j.detail)+'</p><small>'+fmt(j.input)+' 輸入 ／ '+fmt(j.output)+' 輸出 Token · '+fmt(j.ms)+' ms · USD '+money(j.cost)+'</small>';
}
function opsJobSnapshot(j){
  const a=j.agentId?get('agent',j.agentId):items('agent').find(a=>a.name===j.agent);
  return opsTable(['配置','當次執行','目前配置'],[
    ['Agent',esc(j.agent),esc(a?.name||'無對應 Agent')],
    ['模型',esc(j.model),esc(a?.model||'—')],
    ['Provider',esc(j.provider),esc(a?name('provider',a.v):'—')],
    ['專案發布版本',j.revision?'v'+esc(j.revision):'未記錄','v'+esc(pr()?.rev||0)]
  ]);
}
function opsJobRow(j){
  return '<details class="ops-log job-row"><summary><span><strong>'+esc(j.targetName)+'</strong><small>'+esc(j.id)+'</small></span><span class="job-worker">'+esc(j.agent)+'<small>'+esc(j.model)+'</small></span>'+status(j.status==='完成',esc(j.status),esc(j.status))+'<span class="job-time">'+esc(when(j.time))+'</span><span class="job-measure">'+fmt(j.ms)+' ms<small>'+fmt(j.input+j.output)+' Token</small></span></summary><div class="job-body"><h3>執行路徑</h3>'+opsTrace(j)+'<details><summary>比較當次與目前配置</summary>'+opsJobSnapshot(j)+'</details></div></details>';
}
function jobsView(){
  const q=opsState.query.trim().toLowerCase(),jobs=jobsForProject(30).filter(j=>(jobStatus==='全部'||j.status===jobStatus)&&[j.id,j.targetName,j.agent,j.detail].some(v=>String(v).toLowerCase().includes(q)));
  const pages=Math.max(1,Math.ceil(jobs.length/15));opsState.page=Math.min(opsState.page,pages-1);
  const selected=jobs.slice(opsState.page*15,(opsState.page+1)*15);
  return '<h1>Agent 工作</h1><form class="ops-form job-filters" onsubmit="event.preventDefault();opsState.query=this.elements.q.value;opsState.page=0;render()"><label>搜尋工作<input type="search" name="q" value="'+esc(opsState.query)+'" placeholder="工作 ID、Agent 或等待原因"></label><label>狀態<select onchange="jobStatus=this.value;opsState.page=0;render()">'+options(strings(['全部','排隊中','執行中','等待補充','取消中','完成','失敗','已取消']),jobStatus)+'</select></label><button>查詢</button></form><section class="panel job-register"><div class="line"><h2>近 30 天</h2><small>'+jobs.length+' 筆工作</small></div>'+'<div class="job-head"><span>調用目標／工作 ID</span><span>執行 Agent／模型</span><span>狀態</span><span>開始時間</span><span>耗時／用量</span></div>'+selected.map(opsJobRow).join('')+(jobs.length?'':'<div class="empty">查無符合條件的工作。</div>')+'</section><div class="line subsection"><button '+(opsState.page?'':'disabled')+' onclick="opsState.page--;render()">上一頁</button><small>第 '+(opsState.page+1)+'／'+pages+' 頁</small><button '+(opsState.page<pages-1?'':'disabled')+' onclick="opsState.page++;render()">下一頁</button></div>';
}
const opsOriginalStats=stats;
stats=function(){
  const jobs=jobsForProject();
  const completed=jobs.filter(j=>j.status==='完成');
  const usage=jobs.reduce((sum,j)=>sum+j.cost,0);
  const held=jobs.reduce((sum,j)=>sum+(j.held||0),0);
  const fees=completed.reduce((sum,j)=>sum+(j.taskFee||0),0);
  const ledger=jobs.flatMap(j=>{
    const lines=[[j,'model','模型計量',j.cost,'已結算']];
    if(j.taskFee)lines.push([j,'fee','成功任務費',j.taskFee,'已結算']);
    if(j.held)lines.push([j,'held','模型預留',j.held,'待對帳']);
    if(j.reconciliation&&!j.held)lines.push([j,'resolved','預留釋放',j.reconciliation.prior||0,'已確認未送出']);
    return lines;
  }).filter(([,kind])=>opsState.ledger==='all'||kind===opsState.ledger);
  const month=new Date().toISOString().slice(0,7);
  const used=db.jobs.filter(j=>j.p===p && new Date(j.time).toISOString().slice(0,7)===month).reduce((n,j)=>n+j.cost+(j.held||0),0);
  const budget=pr()?.budget??20;
  const summary=opsOriginalStats().replace(/<strong>USD [^<]* ／ [^<]*<\/strong><p>本月累計 · [^<]*<\/p>/,'<strong>USD '+money(used)+' ／ '+money(budget)+'</strong><p>本月模型費用與預留 · '+(pr()?.budgetMode==='hard'?'硬上限':'影子模式')+' · '+(used>=budget?'已達門檻':'預算內')+'</p>');
  return summary+'<section class="panel"><div class="line"><div><h2>結算與對帳</h2><small>示範帳本 · 模型用量費、成功任務費及待確認的預留分列</small></div><label>明細類型<select onchange="opsState.ledger=this.value;render()">'+options([{id:'all',name:'全部'},{id:'model',name:'模型計量'},{id:'fee',name:'成功任務費'},{id:'held',name:'待對帳預留'}],opsState.ledger)+'</select></label></div><div class="ops-grid"><span>模型費用 <b>USD '+money(usage)+'</b></span><span>任務費 <b>USD '+money(fees)+'</b></span><span>待對帳預留 <b>USD '+money(held)+'</b></span></div>'+opsTable(['工作 ID','來源','狀態','金額（USD）'],ledger.slice(0,30).map(([j,k,label,amount,state])=>[allowed('jobs')?action(esc(j.id),"opsOpenJob('"+j.id+"')"):esc(j.id),label,state,money(amount)+(k==='held'&&role==='superadmin'?'　'+action('對帳',"opsReconcile('"+j.id+"')"):'')]))+'<div><small>依工作時間排序，顯示最近 '+Math.min(ledger.length,30)+'／'+ledger.length+' 筆。</small></div></section>';
};
function opsInit(){
  if (!db.ops?.initialized){
    db.ops={pool:12,nodes:[],flows:[]};
    db.project.forEach((proj,i)=>{
      db.ops.nodes.push({id:'worker-'+proj.id,n:'推論工作節點 '+(i+1),p:proj.id,w:proj.w,seats:2,busy:1,enabled:true,kind:'Worker',heartbeat:Date.now()-24000});
      const recent=db.jobs.filter(j=>j.p===proj.id&&j.status==='完成').sort((a,b)=>a.time-b.time);
      if(recent.length>=2)db.ops.flows.push({id:'wf-'+proj.id,p:proj.id,w:proj.w,tasks:recent.slice(0,2).map(j=>j.id),time:recent[0].time});
    });
    db.jobs.forEach((j,i)=>{j.taskFee=j.status==='完成'?0.01:0;if(j.status==='失敗'&&j.p==='p1')j.held=0.0024;});
    db.ops.initialized=true;saveState();
  }
}
window.addEventListener('DOMContentLoaded',opsInit,{once:true});
function opsFlows(){
  opsInit();
  const runs=db.ops.flows.filter(r=>r.w===w&&r.p===p);
  return '<h1>工作流程</h1><p class="muted">檢視宿主委派的兩步流程、主管核准與草稿對帳狀態。</p><section class="panel"><div class="line"><h2>流程執行</h2><small>'+runs.length+' 筆</small></div>'+runs.map(r=>'<details class="ops-log" open><summary><strong>文件摘要與交接草稿</strong>　'+status(true,'已完成','')+'</summary><p><code>'+esc(r.id)+'</code> · 流程 v1 · '+esc(when(r.time))+'</p><p>核准狀態　已核准　／　草稿對帳　宿主已確認寫入</p>'+opsTable(['步驟','生效 Agent','子任務'],r.tasks.map((id,i)=>{const j=db.jobs.find(x=>x.id===id);return [i?'2　產出交接草稿':'1　整理文件摘要',esc(j?.agent||'—'),action(esc(id),"opsOpenJob('"+id+"')")]}))+'</details>').join('')+(runs.length?'':'<div class="empty">此專案尚無工作流執行。</div>')+'</section>';
}
function opsNodeWrite() {return canEdit('nodes')}
function opsNodes(){
  opsInit();
  const nodes=db.ops.nodes.filter(n=>n.p===p&&n.w===w);
  const actions=(opsNodeWrite()&&pr())?action('登錄節點','opsNodeForm()','primary'):'';
  return '<div class="line"><h1>執行節點</h1>'+actions+'</div><p class="muted">查看派工席位、節點容量上限與最後心跳。數值來自本機示範。</p><section class="panel"><div class="line"><div><h2>共用推論資源池</h2><p>池總上限 '+fmt(db.ops.pool)+' 席 · 本專案配置 '+fmt(nodes.reduce((s,n)=>s+n.seats,0))+' 席</p></div>'+(role==='superadmin'?action('調整池容量','opsPoolForm()'):'')+'</div></section><section class="panel"><div><h2>'+esc(pr()?.name||'專案')+' 的節點</h2></div>'+opsTable(['執行節點','類型','配置','已用／上限','最後心跳','設定'],nodes.map(n=>[esc(n.n),n.kind,status(n.enabled,'接收新工作','暫停派工'),fmt(n.busy)+'／'+fmt(n.seats),esc(n.heartbeat?when(n.heartbeat):'待報到'),opsNodeWrite()?action('編輯',"opsNodeForm('"+n.id+"')"):'唯讀']))+'</section>';
}
function opsPoolForm(){
  if(role!=='superadmin')return;
  openForm('調整實體資源池容量',input('席位數上限','seats',db.ops.pool,'type="number" min="1" max="10000" step="1" required'),'套用容量',f=>{
    const next=Number(f.get('seats')),busy=db.ops.nodes.reduce((s,n)=>s+n.busy,0);
    if(next<busy)return '目前仍有 '+busy+' 席正在執行。';
    db.ops.pool=next;logChange('調整實體資源池容量','配置','global','','上限 '+next+' 席');saveState();render();
  });
}
function opsNodeForm(id){
  if(!opsNodeWrite()||!pr())return;
  const previous=id?db.ops.nodes.find(n=>n.id===id&&n.p===p&&n.w===w):null;
  if(id&&!previous)return;
  openForm(previous?'編輯執行節點':'登錄執行節點',input('節點名稱','name',previous?.n||'')+sel('類型','kind',strings(['Manager','Worker']),previous?.kind||'Worker')+input('席位數上限','seats',previous?.seats||1,'type="number" min="1" max="10000" step="1" required')+'<label><input type="checkbox" name="enabled" '+(!previous||previous.enabled?'checked':'')+'> 接收新工作</label>','儲存節點',f=>{
    const seats=Number(f.get('seats'));
    if(seats<(previous?.busy||0))return '上限不可低於已使用席位。';
    const n=previous||{id:'worker-'+Date.now().toString(36),w,p,busy:0,heartbeat:null};
    n.n=String(f.get('name')).trim();if(!n.n)return '請輸入節點名稱。';
    n.kind=f.get('kind');n.seats=seats;n.enabled=f.has('enabled');
    if(!previous)db.ops.nodes.push(n);
    persist((previous?'更新':'登錄')+'執行節點 '+n.n);
  });
}

function opsReconcile(id){
  if(role!=='superadmin')return;
  const job=db.jobs.find(j=>j.id===id&&j.p===p&&j.w===w&&j.held>0);
  if(!job)return;
  openForm('預留金額對帳','<p>工作 <code>'+esc(id)+'</code> · 待確認 USD '+money(job.held)+'</p>'+sel('比對上游回執後的結果','result',strings(['仍待確認','已證實未送出']))+input('證據摘要','evidence','','required maxlength="160"'),'記錄對帳',f=>{
    const result=f.get('result'),evidence=String(f.get('evidence')).trim();
    if(!evidence)return '請記錄對帳依據。';
    const prior=job.held;
    if(result==='已證實未送出')job.held=0;
    job.reconciliation={result,evidence,prior};
    logChange('模型預留對帳','配置',w,p,id+' ／ '+result+' ／ '+evidence);
    saveState();render();
  });
}
budgetForm=function(){
  if(!canEdit('stats')||!pr())return;
  const proj=pr();
  openForm('專案月預算',input('每月模型費用上限（USD）','budget',proj.budget??20,'type="number" min="0" step="0.01" required')+sel('門檻處理','mode',[{id:'shadow',name:'影子模式 · 記錄超額，繼續派工'},{id:'hard',name:'硬上限 · 無法保留模型費用時停止派工'}],proj.budgetMode||'shadow')+'<p>UTC 曆月計入模型費用與待對帳預留，任務成功費獨立計算。</p>','套用預算',f=>{
    const old=proj.budget;proj.budget=Number(f.get('budget'));proj.budgetMode=f.get('mode');
    persist('月預算 USD '+old+' → '+proj.budget+' ／ '+(proj.budgetMode==='hard'?'硬上限':'影子模式'));
  });
};
