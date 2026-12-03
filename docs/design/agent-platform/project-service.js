// Project-scoped service credentials and isolated evaluation fixtures.
const ProjectService = (() => {
  function state() {
    if (!pr()) return null;
    if (!pr().service) pr().service = {
      keys: [], suites: {}, runs: [], limit: 10000
    };
    return pr().service;
  }
  function recordChange(text, detail) {
    logChange(text, '配置', w, p, detail);
    saveState();
    render();
  }
  function credential(label) {
    return { id: crypto.randomUUID(), label, issued: Date.now(), revoked: false };
  }
  function showToken(key) {
    const demo = 'demo_only_' + crypto.randomUUID();
    openForm('一次性示範憑證', '<p>請複製後關閉。清冊只保留名稱及識別碼。</p><label>模擬 Key<input readonly value="' + demo + '" onclick="this.select()"></label><p>所屬專案：' + esc(pr().name) + '</p>', '已記下', () => {});
  }
  function issue(id) {
    if (!canEdit('keys') || !state()) return;
    const old = state().keys.find(k => k.id === id);
    if (id && (!old || old.revoked)) return;
    openForm(old ? '輪替消費端 Key' : '核發消費端 Key', input('服務名稱','keyName',old?.label || '', 'required maxlength="80"') +
      '<p>範圍限定於目前 Project。'+ (old ? '新舊 Key 可並行，服務切換完成後可撤銷舊 Key。' : '請在下游服務的後端保管憑證。')+'</p>', '核發示範 Key', f => {
        const label = String(f.get('keyName')).trim();
        if (!label) return '請輸入服務名稱。';
        const key = credential(label);
        state().keys.unshift(key);
        recordChange(old ? '輪替 Project Key' : '核發 Project Key', label+' · '+key.id);
        setTimeout(() => showToken(key), 0);
      });
  }
  function revoke(id) {
    if (!canEdit('keys')) return;
    const key = state().keys.find(k => k.id === id && !k.revoked);
    if (!key) return;
    openForm('撤銷消費端 Key','<p>'+esc(key.label)+' 使用此 Key 的示範授權將立即失效。</p>','確認撤銷', () => {
      key.revoked = true;
      recordChange('撤銷 Project Key', key.id);
    });
  }
  function keys() {
    const data = state();
    if (!data) return '<h1>消費端憑證</h1><p>請先建立專案。</p>';
    return '<div class="line"><h1>消費端憑證</h1>'+(canEdit('keys')?action('核發 Key','ProjectService.issue()','primary'):'')+'</div><p class="muted">Project Key 供下游服務使用，可調用此專案已發布的目標。</p><section class="panel">'+
      (data.keys.map(k=>'<div class="line"><div><strong>'+esc(k.label)+'</strong><small>'+esc(k.id)+' · '+when(k.issued)+'</small></div>'+status(!k.revoked,'有效','已撤銷')+'<div class="tools">'+
        (!k.revoked && canEdit('keys') ? action('輪替',"ProjectService.issue('"+k.id+"')")+action('撤銷',"ProjectService.revoke('"+k.id+"')"):'')+'</div></div>').join('') || '<div class="empty">此專案尚未核發示範 Key。</div>')+'</section>';
  }
  let agentId = '';
  function currentAgent() { return items('agent').find(a=>a.id===agentId)||items('agent')[0]; }
  function suite() {
    const a=currentAgent();
    return state().suites[a.id] ??= [{title:'識別客服主題',expected:'客服',base:'已收到您的要求',candidate:'已轉交客服處理'}];
  }
  function editCase(i) {
    if (!canEdit('eval') || !currentAgent()) return;
    const test=suite()[i]||{};
    openForm('設定合成案例', [['案例名稱','title'],['預期包含文字','expected'],['基準版模擬輸出','base'],['候選版模擬輸出','candidate']].map(([label,key])=>input(label,key,test[key])).join(''),'儲存案例', f=>{
      const row=Object.fromEntries(f);
      if(Object.values(row).some(v=>!String(v).trim()))return '請填妥所有欄位。';
      suite()[i ?? suite().length]=row;
      recordChange('儲存試跑案例',row.title);
    });
  }
  function run() {
    if (!canEdit('eval') || !currentAgent()) return;
    const a=currentAgent(), tests=suite(), ceiling=tests.length*0.01;
    openForm('確認隔離試跑','<p>'+esc(a.name)+' · '+tests.length+' 個案例 · 每例比較基準與候選兩份輸出。</p><p>本次模擬成本上限 USD '+ceiling.toFixed(2)+'。測試結果另存於試跑歷程。</p>','執行模擬比較',()=>{
      const results=tests.map(t=>({title:t.title,base:t.base.includes(t.expected),candidate:t.candidate.includes(t.expected)}));
      state().runs.unshift({id:crypto.randomUUID(),time:Date.now(),agent:a.id,results,ceiling});
      recordChange('完成隔離版本試跑',a.name+' · '+results.length+' 例');
    });
  }
  function evaluateView() {
    const a=currentAgent();
    if(!a)return '<h1>版本試跑</h1><p>請先在專案建立 Agent。</p>';
    const rows=suite(), write=canEdit('eval');
    return '<div class="line"><h1>版本試跑</h1><label>Agent <select onchange="ProjectService.selectAgent(this.value)">'+options(items('agent'),a.id)+'</select></label></div><p class="muted">以合成案例比對基準版與候選版的輸出；原型使用可編輯的示範回覆。</p><section class="panel"><div class="line"><h2>測試案例</h2><div class="tools">'+(write?action('新增案例','ProjectService.editCase()')+action('預估與試跑','ProjectService.run()','primary'):'')+'</div></div>'+
      rows.map((r,i)=>'<div class="line"><div><strong>'+esc(r.title)+'</strong><small>輸出須包含「'+esc(r.expected)+'」</small></div>'+(write?action('編輯案例','ProjectService.editCase('+i+')'):'')+'</div>').join('')+'</section><h2>試跑歷程</h2><section class="panel ledger">'+
      (state().runs.filter(r=>r.agent===a.id).map(r=>'<details><summary>'+when(r.time)+'　候選版通過 '+r.results.filter(x=>x.candidate).length+'／'+r.results.length+'</summary><div>'+r.results.map(x=>'<p>'+esc(x.title)+'　基準 '+(x.base?'通過':'失敗')+' → 候選 '+(x.candidate?'通過':'失敗')+'</p>').join('')+'</div></details>').join('')||'<div class="empty">此 Agent 尚無試跑紀錄。</div>')+'</section>';
  }
  return {keys, issue, revoke, evaluateView, editCase, run, selectAgent(id){agentId=id;render();}};
})();
