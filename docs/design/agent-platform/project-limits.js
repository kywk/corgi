const ProjectLimits = (() => {
  function policy() {
    return pr().limits ??= { maxSeats: 12, maxCalls: 2000, seats: 4, calls: 1000, used: 0 };
  }
  function reserve() {
    const cfg = policy();
    if (cfg.seats < 1) return '專案併行額度為零';
    if (cfg.used >= cfg.calls) return '專案模型請求額度已用完';
    cfg.used++;
    return '';
  }
  function edit() {
    if(!canEdit('limits')||!pr())return;
    const cfg=policy(), platform=role==='superadmin';
    const rows=[['maxSeats','平台併行上限'],['maxCalls','平台請求上限'],['seats','專案併行席位'],['calls','專案模型請求額度']];
    openForm('調整專案執行政策',rows.map(([k,label],i)=>input(label,k,cfg[k],'type="number" min="0" max="1000000000" step="1" required '+(i<2&&!platform?'readonly':''))).join(''),'套用政策',f=>{
      const next={...cfg};
      for(const [key] of rows) if(platform||!key.startsWith('max'))next[key]=Number(f.get(key));
      if(next.seats>next.maxSeats||next.calls>next.maxCalls)return '專案設定超出平台上限，請調低後再套用。';
      pr().limits=next;
      logChange('更新專案執行政策','配置',w,p,'併行席位 '+cfg.seats+' → '+next.seats+' ／ 模型額度 '+cfg.calls+' → '+next.calls);
      saveState();render();
    });
  }
  function view(){
    if(!pr())return '<h1>專案執行政策</h1><p>請先建立 Project。</p>';
    const cfg=policy();
    return '<div class="line"><h1>專案執行政策</h1>'+(canEdit('limits')?action('調整政策','ProjectLimits.edit()','primary'):'')+'</div><p class="muted">平台設定上限，Workspace 管理員在上限內調整專案額度。每次調度演練逐筆檢查模型請求。</p><section class="panel"><div class="line"><h2>併行席位</h2><strong>'+cfg.seats+' 席 ／ 平台上限 '+cfg.maxSeats+'</strong></div><div class="line"><h2>模型請求額度</h2><strong>'+cfg.calls+' 次 ／ 平台上限 '+cfg.maxCalls+'</strong></div><div class="line"><h2>本機演練已使用</h2><strong>'+cfg.used+' 次</strong></div></section>';
  }
  return {reserve, edit, view};
})();
