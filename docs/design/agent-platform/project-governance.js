/* Source flows: contracts/http-v1.md (release revisions), agent-resources-v1.md and agent-resource-policy.md. */
const Governance = (() => {
  let tab = 'inbox', selected = '', notice = '';
  const stages = {draft:'待預檢', checked:'待覆核', approved:'可發布', rejected:'已駁回'};
  const tabs = {inbox:'發布收件匣', catalog:'公司 Agent', resources:'資源版本', assignment:'專案分配', policy:'資源政策'};
  const state = () => db.releaseDesk ||= {records:{}, catalog:[{id:'support',name:'客服知識 Agent',body:'依據企業知識庫回答，並附上來源。'}]};
  const writable = kind => kind==='catalog'||kind==='policy' ? role==='superadmin' : canEdit('agent');
  const resourceList = () => [...items('harness').map(x=>({...x,kind:'harness'})),...items('skill').map(x=>({...x,kind:'skill'}))];
  function subjects(kind) {
    if(kind==='catalog')return state().catalog;
    if(kind==='resources'||kind==='policy')return resourceList();
    return items('agent');
  }
  const ref = (kind,id) => kind==='policy' ? kind+'/'+p+'/'+id : kind+'/'+id;
  function initial(kind,item) {
    if(kind==='policy')return {rule:'可選用',revision:1};
    if(kind==='assignment')return {template:'',revision:0};
    if(kind==='catalog')return {body:item.body,limit:3};
    return {body:item.desc||item.name,tools:'',host:'',entry:'',file:'',bytes:0,sha:''};
  }
  function record(kind,item) {
    const key=ref(kind,item.id);
    return state().records[key] ||= {versions:[{number:1,at:0,reason:'初始設定',config:initial(kind,item)}],draft:null};
  }
  const verbs = (label,method,arg='',primary=false) => '<button class="'+(primary?'primary':'')+'" onclick="Governance.'+method+'('+arg+')">'+label+'</button>';
  function selectKind(kind,id=''){tab=kind;selected=id;notice='';render()}
  function selectedItem(){return subjects(tab).find(x=>x.id===selected)||subjects(tab)[0]}
  function format(config) {
    if('rule' in config)return config.rule+' · 資源 v'+config.revision+(config.clear?' · 解除封鎖 '+config.clear:'');
    if('template' in config)return config.template ? (state().catalog.find(t=>t.id===config.template)?.name||'公司 Agent')+' · v'+config.revision:'未分配公司版本';
    if('limit' in config)return config.body+' · 每件最多 '+config.limit+' 次模型請求';
    return [config.body,config.tools&&'必要工具 '+config.tools,config.entry&&config.host+' / '+config.entry].filter(Boolean).join(' · ');
  }
  function inbox() {
    const list=[];
    for(const kind of ['catalog','resources','assignment','policy']) for(const item of subjects(kind)){
      const r=record(kind,item);
      if(r.draft)list.push('<div class="line"><div><strong>'+esc(item.name)+'</strong><p>'+tabs[kind]+' · '+esc(r.draft.reason)+'</p></div><span class="tag">'+stages[r.draft.stage]+'</span>'+verbs('開啟草稿','selectKind',"'"+kind+"','"+item.id+"'")+'</div>');
    }
    return '<section class="panel"><div class="line"><h2>待處理草稿</h2><span>'+list.length+' 件</span></div>'+(list.join('')||'<div class="line"><div><h3>目前沒有待處理草稿</h3><p>可從公司 Agent 建立下一版，再分配給專案中的 Agent。</p></div>'+verbs('查看公司 Agent','selectKind',"'catalog'")+'</div>')+'</section>';
  }
  function usage(id) {
    return [...items('group'),...items('agent')].filter(x=>x.h===id||x.s?.includes(id)).map(x=>x.name).join('、')||'目前專案無引用';
  }
  function view(){
    const nav='<div class="gov-tabs" aria-label="版本管理">'+Object.entries(tabs).map(([key,label])=>
      '<button aria-pressed="'+(key===tab)+'" onclick="Governance.selectKind(\''+key+'\')">'+label+'</button>').join('')+'</div>';
    const item=tab!=='inbox'&&selectedItem();
    let body='';
    if(tab==='inbox')body=inbox();
    else if(!item)body='<section class="panel"><p>目前沒有可管理的項目。</p></section>';
    else {
      const row=record(tab,item),latest=row.versions.at(-1),draft=row.draft;
      const picker='<label>'+tabs[tab]+' <select onchange="Governance.selectKind(\''+tab+'\',this.value)">'+options(subjects(tab),item.id)+'</select></label>';
      const context={catalog:'公司共用範本 · 專案固定分配的版本',resources:item.kind==='harness'?'Harness 版本':'Skill 版本',assignment:'專案 Agent · 固定公司版本',policy:'平台管理者設定的專案例外'}[tab];
      const impact=['policy','resources'].includes(tab)?'<p>本專案引用　'+esc(usage(item.id))+'</p>':'';
      body='<div class="line">'+picker+'</div><section class="panel"><div class="line"><div><h2>'+esc(item.name)+'</h2><p>'+context+'</p></div><span class="tag">已發布 v'+latest.number+'</span></div><div><h3>生效設定</h3><p>'+esc(format(latest.config))+'</p>'+impact+'</div></section>';
      if(tab==='catalog'||tab==='assignment'){
        const scope=tab==='catalog'?'已分配此公司範本的所有 Agent':'此專案 Agent';
        body+='<section class="panel"><div class="line"><div><h3>調用狀態 · '+(row.paused?'已停用':'啟用中')+'</h3><p>'+scope+' · 停用會保留群組與分配設定。</p></div>'+(writable(tab)?verbs(row.paused?'恢復調用':'停用調用','toggleAgent'):'')+'</div></section>';
      }
      if(tab==='policy'){
        const hold=row.hold;
        body+='<section class="panel"><div class="line"><div><h3>'+ (hold?'緊急封鎖生效中':'緊急處置')+'</h3><p>'+ (hold?esc(hold.reason)+' · '+esc(hold.id)+' · '+when(hold.at):'範圍為目前專案，封鎖後新調用立即重新判斷可用路由。')+'</p></div>'+(writable(tab)?verbs(hold?'準備解除封鎖':'緊急封鎖',hold?'editClear':'emergency'):'')+'</div></section>';
      }
      if(tab==='resources'){
        body+='<section class="panel"><div class="line"><div><h3>資源生命週期</h3><p>'+ (row.archived?'已封存，停止建立新版本。':'使用中的固定版本可在版本歷史中追蹤。')+'</p></div>'+(!row.archived&&writable(tab)?verbs('封存資源','retire',"'archive',0"):'')+'</div></section>';
      }
      if(tab==='resources' && latest.config.file)body+='<section class="panel"><h2>套件附件</h2><p>'+esc(latest.config.file)+' · '+latest.config.bytes+' bytes</p><small>SHA-256　'+esc(latest.config.sha)+'</small></section>';
      body+='<section class="panel"><div class="line"><h2>發布草稿</h2>'+(draft?'<span class="tag">'+stages[draft.stage]+'</span>':'')+'</div>';
      if(draft){
        body+='<div><p>基準 v'+draft.base+' · '+esc(draft.reason)+'</p><dl class="gov-diff"><dt>目前</dt><dd>'+esc(format(latest.config))+'</dd><dt>草稿</dt><dd>'+esc(format(draft.config))+'</dd></dl><p>編輯者 '+esc(draft.author)+(draft.reviewer?' ／ 覆核者 '+esc(draft.reviewer):'')+'</p></div>';
        if(writable(tab))body+='<div class="gov-tabs">'+verbs('修改草稿','editDraft')+(draft.stage==='draft'?verbs('執行預檢','advance',"'check'",true):draft.stage==='checked'?verbs('模擬第二位管理者覆核','review','',true):draft.stage==='approved'?verbs('發布版本','advance',"'publish'",true):'')+'</div>';
      }else body+='<div class="line"><p>目前沒有草稿。</p>'+(writable(tab)&&!row.archived?verbs('建立下一版','editDraft','',true):'')+'</div>';
      body+='</section><section class="panel"><h2>版本歷史</h2>'+row.versions.slice().reverse().map(v=>'<div class="line"><div><strong>v'+v.number+'　'+(v.revoked?'已撤銷 · ':'')+esc(v.reason)+'</strong><p>'+esc(format(v.config))+'</p><small>'+(v.at?when(v.at):'示範初始版本')+'</small></div>'+(tab==='resources'&&writable(tab)&&!v.revoked?verbs('撤銷此版','retire',"'revoke',"+v.number):'')+(writable(tab)&&!row.archived&&!v.revoked&&v.number!==latest.number&&!draft?verbs('回復為草稿','restore',String(v.number)):'')+'</div>').join('')+'</section>';
    }
    return '<h1>版本與發布</h1>'+nav+(notice?'<p role="status" class="notice">'+esc(notice)+'</p>':'')+body;
  }
  function audit(event,detail){logChange(event,'配置',tab==='catalog'?'global':w,tab==='catalog'?'':p,detail);saveState();notice=event;render()}
  function saveDraft(config,reason){
    const item=selectedItem(),row=record(tab,item);
    row.draft={base:row.versions.at(-1).number,config,reason,author:'示範編輯者 · '+role,stage:'draft'};
    audit('已儲存 '+item.name+' 的草稿',reason);
  }
  function editClear(){editDraft(true)}
  function editDraft(clear=false){
    if(!writable(tab))return;
    const item=selectedItem(),row=record(tab,item);if(row.archived)return;const cfg=row.draft?.config||row.versions.at(-1).config;
    let content='';
    if(tab==='policy') {
      const versions=record('resources',item).versions.filter(v=>!v.revoked).map(v=>({id:String(v.number),name:'v'+v.number}));
      content=sel('專案適用規則','rule',strings(['不開放','可選用','預設啟用','強制啟用']),cfg.rule)+sel('固定資源版本','revision',versions,String(cfg.revision));
      if(row.hold) content+='<label><input type="checkbox" name="clear" '+(clear||cfg.clear===row.hold.id?'checked':'')+'> 此次發布一併解除 '+esc(row.hold.id)+'</label><small>完成預檢、第二人覆核與發布後，僅新調用適用新政策。</small>';
    } else if(tab==='assignment'){
      const versions=state().catalog.flatMap(t=>record('catalog',t).versions.map(v=>({id:t.id+'/'+v.number,name:t.name+' · v'+v.number})));
      content=sel('分配的公司版本','binding',[{id:'none',name:'解除分配'},...versions],cfg.template?cfg.template+'/'+cfg.revision:'none');
    } else {
      content='<label>執行指示<textarea required name="body" rows="4">'+esc(cfg.body)+'</textarea></label>';
      if(tab==='catalog')content+=input('每件模型請求上限','limit',cfg.limit,'required type="number" min="1" max="100"');
      else content+=input('必要工具（以逗號分隔）','tools',cfg.tools,'')+'<fieldset><legend>執行套件（選填）</legend>'+input('Host 類型','host',cfg.host,'')+input('入口檔名','entry',cfg.entry,'')+'<label>入口附件<input name="attachment" type="file"></label><small>'+esc(cfg.file?'已附 '+cfg.file:'選擇單一入口附件，預檢時核對檔名與摘要。')+'</small></fieldset>';
    }
    openForm('編輯 '+item.name+' 草稿',content+input('變更原因','reason',row.draft?.reason||''),'儲存草稿',f=>{
      if(!writable(tab))return '目前角色無法變更此設定。';
      const value=Object.fromEntries(f),reason=value.reason.trim();if(!reason)return '請填寫變更原因。';
      let config;
      if(tab==='assignment'){const [template,revision]=value.binding.split('/');config={template:template==='none'?'':template,revision:Number(revision)||0}}
      else if(tab==='policy')config={rule:value.rule,revision:Number(value.revision),clear:value.clear?row.hold?.id:''};
      else if(tab==='catalog')config={body:value.body.trim(),limit:Number(value.limit)};
      else{
        config={...cfg,body:value.body.trim(),tools:value.tools.trim(),host:value.host.trim(),entry:value.entry.trim()};
        const file=fields.querySelector('input[type=file]').files[0];
        if(file?.name){
          if(file.size<1||file.size>8388608)return '請選擇 1 byte 至 8 MiB 的附件。';
          if(!file.digest)return '附件摘要仍在計算，請稍後再儲存。';
          Object.assign(config,{file:file.name,bytes:file.size,sha:file.digest});
        }
      }
      saveDraft(config,reason);
    });
    if(tab==='resources'){
      const picker=fields.querySelector('input[type=file]');
      picker.onchange=async()=>{const file=picker.files[0];if(!file)return;
        try{const digest=await crypto.subtle.digest('SHA-256',await file.arrayBuffer());file.digest=Array.from(new Uint8Array(digest),n=>n.toString(16).padStart(2,'0')).join('');error.textContent=''}
        catch{error.textContent='無法計算附件摘要，請在本機預覽網址開啟。'}
      };
    }
  }
  function advance(step){
    if(!writable(tab))return;
    const item=selectedItem(),row=record(tab,item),d=row.draft;if(!d)return;
    if(tab==='policy' && !record('resources',item).versions.some(v=>v.number===d.config.revision&&!v.revoked)){
      notice='固定資源版本已撤銷。請修改草稿，選擇可用版本。';render();return;
    }
    if(tab==='policy' && d.config.clear && (row.hold?.id!==d.config.clear || (row.hold.required&&d.config.rule!=='強制啟用'))){
      notice='解除受阻：封鎖編號必須有效，並保留原有強制規則。';render();return;
    }
    if(step==='check'&&d.stage==='draft'){
      const c=d.config;
      if(tab==='resources'&&(c.host||c.entry||c.file)&&(!c.host||!c.sha||c.entry!==c.file)){notice='預檢受阻：套件須指定 Host，入口檔名須與附件一致。';render();return}
      if(tab==='assignment'&&c.template&&!avail(item)){notice='預檢受阻：Agent 綁定的模型無法在此 Workspace 使用。';render();return}
      d.stage='checked';audit('預檢通過 · '+item.name,d.reason);
    }else if(step==='publish'&&d.stage==='approved'&&d.base===row.versions.at(-1).number){
      row.versions.push({number:d.base+1,config:d.config,reason:d.reason,author:d.author,reviewer:d.reviewer,at:Date.now()});
      if(tab==='policy'&&row.hold&&d.config.clear===row.hold.id) {
        logChange('解除緊急封鎖 · '+item.name,'配置',w,p,row.hold.id+' · '+d.reason);row.hold=null;
      }
      if(tab==='resources')get(item.kind,item.id).desc=d.config.body;
      if(tab==='assignment')item.companyBinding={...d.config};
      row.draft=null;audit('已發布 '+item.name+' v'+(d.base+1),d.reason);
    }
  }
  function review(){
    const item=selectedItem(),d=record(tab,item).draft;
    if(!writable(tab)||d?.stage!=='checked')return;
    openForm('覆核 '+item.name,'<p>示範覆核者　張雅婷（第二位具名管理者）</p><p>草稿異動　'+esc(format(d.config))+'</p>'+sel('覆核結果','decision',strings(['核准','駁回']))+input('覆核意見','reason',''),'送出覆核',f=>{
      d.stage=f.get('decision')==='核准'?'approved':'rejected';d.reviewer='張雅婷';
      audit('張雅婷已'+f.get('decision')+' '+item.name+' 草稿',f.get('reason'));
      db.audit[0].actor='張雅婷 · 模擬覆核者';saveState();
    });
  }
  function restore(num){
    const row=record(tab,selectedItem()),v=row.versions.find(x=>x.number===num);
    if(writable(tab)&&v&&!row.draft)saveDraft(structuredClone(v.config),'回復至 v'+num);
  }
  const style=document.createElement('style');
  style.textContent='.gov-tabs{display:flex;align-items:center;flex-wrap:wrap;gap:8px;margin:18px 0}.gov-tabs [aria-pressed=true]{background:#173d4d;color:white;border-color:#173d4d}.gov-diff{display:grid;grid-template-columns:3em minmax(0,1fr);gap:10px;margin:16px 0}.gov-diff dd{margin:0;overflow-wrap:anywhere}.gov-diff dt{color:#536877}.panel small{overflow-wrap:anywhere}';
  document.head.append(style);
  function retire(mode,num) {
    if(tab!=='resources'||!writable(tab))return;
    const item=selectedItem(),row=record(tab,item),version=row.versions.find(v=>v.number===num);
    if(mode==='archive'?row.archived:(!version||version.revoked))return;
    const title=mode==='archive'?'封存資源':'撤銷 v'+num;
    openForm(title+' · '+item.name,'<p>本專案引用　'+esc(usage(item.id))+'</p><p>'+ (mode==='archive'?'封存後停止建立新版本。':'使用此固定版本的路由將無法使用此資源。')+'</p>'+input('處置原因','reason',''),'確認'+title,f=>{
      if(mode==='archive'){row.archived=true;row.draft=null}else version.revoked=true;
      audit(title+' · '+item.name,f.get('reason'));
    });
  }
  function toggleAgent(){
    if(!['catalog','assignment'].includes(tab)||!writable(tab))return;
    const item=selectedItem(),row=record(tab,item),title=row.paused?'恢復調用':'停用調用';
    const impact=tab==='catalog'?db.agent.filter(x=>x.companyBinding?.template===item.id).map(x=>x.name):[item.name];
    openForm(title+' · '+item.name,'<p>影響 Agent　'+esc(impact.join('、')||'目前沒有固定此範本的分配')+'</p>'+input('原因','reason',''),'確認'+title,f=>{
      row.paused=!row.paused;audit(title+' · '+item.name,f.get('reason'));
    });
  }
  function emergency(){
    if(tab!=='policy'||!writable(tab))return;
    const item=selectedItem(),row=record(tab,item);if(row.hold)return;
    openForm('緊急封鎖 '+item.name,'<p>涵蓋 '+esc(pr().name)+' 的所有引用版本。受影響路由　'+esc(usage(item.id))+'</p>'+input('封鎖原因','reason','')+'<label><input type="checkbox" name="confirm" required> 確認立即封鎖目前專案的此項資源</label>','確認緊急封鎖',f=>{
      if(!f.has('confirm')||!String(f.get('reason')).trim())return '請確認範圍並填寫原因。';
      row.hold={id:'stop-'+Date.now().toString(36),at:Date.now(),reason:f.get('reason'),required:row.versions.at(-1).config.rule==='強制啟用'};
      if(row.draft){row.draft.stage='draft';delete row.draft.reviewer}
      audit('緊急封鎖 · '+item.name,row.hold.id+' · '+row.hold.reason);
    });
  }
  function resolve(agent,group) {
    const blocked=[],resources=[];
    const attached=new Set([agent?.h, group?.h,...(agent?.s||[]),...(group?.s||[])]);
    for(const resource of resourceList()){
      const ruleRecord=record('policy',resource),policy=ruleRecord.versions.at(-1).config;
      if(ruleRecord.hold){
        if(ruleRecord.hold.required||attached.has(resource.id)||policy.rule==='強制啟用')blocked.push(resource.name+' · 緊急封鎖');
        continue;
      }
      const required=['強制啟用','預設啟用'].includes(policy.rule);
      const version=record('resources',resource).versions.find(v=>v.number===policy.revision);
      if((attached.has(resource.id)||required)&&(!version||version.revoked||policy.rule==='不開放'))blocked.push(resource.name);
      else if(required||attached.has(resource.id))resources.push(resource.name+' v'+policy.revision);
    }
    const bound=agent?.companyBinding;
    const company=bound?.template?format(bound):'';
    if(agent && record('assignment',agent).paused)blocked.push(agent.name+' · 已停用');
    const template=bound?.template&&state().catalog.find(x=>x.id===bound.template);
    if(template && record('catalog',template).paused)blocked.push(template.name+' · 公司 Agent 已停用');
    return {blocked,resources,company};
  }
  return {view,selectKind,editDraft,advance,review,restore,resolve,retire,toggleAgent,emergency,editClear};
})();
