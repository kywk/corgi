// Audit filters and export checkpoints operate on the same scoped projection.
const ProjectAudit = (() => {
  let query = '', days = 30;
  function visible() {
    const term=query.trim().toLocaleLowerCase();
    return db.audit.filter(e =>
      (e.w===w || (canReadGlobalAudit() && e.w==='global')) &&
      (auditType==='全部' || e.kind===auditType) &&
      e.time >= Date.now()-days*86400000 &&
      [e.id,e.text,e.actor,e.detail,e.p].some(v=>String(v||'').toLocaleLowerCase().includes(term))
    ).sort((a,b)=>b.time-a.time);
  }
  function exportEvents() {
    if(!canExportAudit() || !allowed('audit'))return;
    const records = visible().map(e=>({...e}));
    openForm('建立稽核匯出快照','<p>Workspace：'+esc(name('ws',w))+'。將匯出目前篩選的 '+records.length+' 筆示範事件及快照識別碼。</p>','下載 JSON',()=>{
      const checkpoint=crypto.randomUUID();
      const report={checkpoint,created_at:new Date().toISOString(),workspace:w,events:records};
      const url=URL.createObjectURL(new Blob([JSON.stringify(report,null,2)],{type:'application/json'}));
      const link=document.createElement('a');
      link.href=url;link.download='corgi-audit-'+checkpoint+'.json';link.click();
      setTimeout(()=>URL.revokeObjectURL(url),30000);
      logChange('匯出稽核快照','授權',w,'',checkpoint+' · '+records.length+' 筆');
      saveState();render();
    });
  }
  function view() {
    const events=visible();
    return '<div class="line"><h1>稽核事件</h1>'+(canExportAudit()?action('匯出快照','ProjectAudit.exportEvents()'):'')+'</div><p class="muted">查詢目前團隊'+(canReadGlobalAudit()?'與全平台':'')+'的設定、授權及調用紀錄。</p><form class="audit-filter" onsubmit="event.preventDefault();ProjectAudit.search(this)"><label>關鍵字<input type="search" name="term" value="'+esc(query)+'" placeholder="操作者、事件或工作編號"></label><label>期間<select name="days">'+options([1,7,30,90].map(n=>({id:String(n),name:'近 '+n+' 天'})),String(days))+'</select></label><label>事件類型<select name="type">'+options(strings(['全部',...new Set(db.audit.map(e=>e.kind))]),auditType)+'</select></label><button>查詢</button></form><div class="line"><h2>查詢結果</h2><small>'+events.length+' 筆事件</small></div><section class="panel ledger">'+(events.map(e=>'<details><summary><small>'+when(e.time)+'</small><strong>'+esc(e.text)+'</strong><span class="tag">'+esc(e.kind)+'</span></summary><div><p>操作者　'+esc(e.actor)+'</p><p>範圍　'+esc(e.w==='global'?'全平台':name('ws',e.w))+' ／ '+esc(e.p?name('project',e.p):'整體')+'</p><p>'+esc(e.detail)+'</p><code>'+esc(e.id)+'</code></div></details>').join('')||'<div class="empty">沒有符合條件的事件。</div>')+'</section>';
  }
  return { view, exportEvents, search(form){const f=new FormData(form);query=f.get('term');days=Number(f.get('days'));auditType=f.get('type');render();} };
})();
auditView=ProjectAudit.view;
