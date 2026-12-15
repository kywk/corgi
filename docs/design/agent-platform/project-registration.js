// Synthetic CR02 records live only in this page. Never persist a prompt or a credential.
const Registration = (() => {
  const dependencies = {reader:['read','check'], reviewer:['check','total','tax'], writer:['total','explain']};
  const agents = Object.keys(dependencies);
  const skills = [...new Set(Object.values(dependencies).flat())];
  const keys = ['erp', ...agents, ...skills];
  const scopes = new Map();
  const people = {superadmin:'林怡安', 'workspace admin':'吳采瑜', 'workspace manager':'李柏翰'};
  const actor = () => accessPreviewName() || people[role] || role;
  const admin = () => ['superadmin','workspace admin'].includes(role);
  const edit = () => canEdit('registration');
  const valid = () => page==='registration' && allowed(page) && accessWorkspaces(role).includes(w) && pr()?.w===w;
  const title = k => agents.includes(k) ? 'invoice-'+k : k==='erp' ? 'Namespace · erp' : 'erp.'+k;
  const related = k => agents.filter(a => k==='erp' || dependencies[a].includes(k));
  const time = t => new Date(t).toLocaleTimeString('zh-TW',{hour12:false});
  const label = k => title(k)+' r'+data.items[k].rev;
  let scope, data, ui;

  function sample(first=false) {
    const items = {};
    for (const k of keys) {
      const passed = !first && ['reader','read','check','total'].includes(k);
      items[k] = {
        rev: first ? 1 : ({check:2,tax:3,reviewer:7}[k] || 1),
        target: agents.includes(k) && !first ? 'Finance A' : '',
        author:'李柏翰', reviewers:[], approved:!first && ['erp','read','check','total'].includes(k),
        result:passed?'通過':'', expires:passed ? Date.now()+3600000 : 0,
        decision:!first && k==='explain'?'已拒絕':''
      };
    }
    return {items, log:first?['ERP 提交申請 184 · Namespace 待審']: [
      '吳采瑜 · 拒絕 explain r1，缺少個資遮罩規則',
      '吳采瑜 · 確認隔離試跑 T01，核准 read r1、check r2、total r1。reader r1 組合通過',
      '吳采瑜 · 核准 erp，ERP 取得提交權','ERP · Manifest m184 提交申請 184']};
  }
  function sync() {
    const next = JSON.stringify([w,p,role,actor(),accessPreview?.bindingId]);
    if (scope===next && page==='registration') return;
    scope=next;
    ui={list:'待處理',tab:'配給與權限',filters:{},selected:new Set(),notes:{},original:false};
    const id=JSON.stringify([w,p]);
    if (!scopes.has(id)) scopes.set(id,w==='w1' && p==='p1'?sample():{log:[]});
    data=scopes.get(id);
  }
  function record(text) {
    data.log.unshift(time(Date.now())+' · '+actor()+' · '+text);
  }
  function blocked(k) {
    if (k==='erp') return '';
    if (!data.items.erp.approved) return 'Namespace 待核准';
    for (const dep of dependencies[k]||[]) {
      const item=data.items[dep];
      if (item.life || item.decision) return dep+' '+(item.life||item.decision);
      if (!item.approved) return dep+' 待核准';
    }
    return '';
  }
  function evidence(item) {
    if (item.running) return '試跑中';
    if (item.result==='失敗') return '試跑失敗';
    if (!item.result) return '待試跑';
    return item.expires<=Date.now()?'證據過期':'';
  }
  function state(k) {
    const i=data.items[k];
    if (i.life || i.decision) return i.life || i.decision;
    if (k==='erp') return i.approved?'已核准':'待指派';
    const waiting=dependencies[k]?.find(d=>!data.items[d].approved);
    if (waiting && blocked(k)===waiting+' 待核准' && evidence(data.items[waiting])) return evidence(data.items[waiting]);
    if (blocked(k)) return blocked(k).includes('拒絕') || blocked(k).includes('修改')?'需修改':'相依阻擋';
    if (agents.includes(k) && !i.target) return '待配置';
    if (i.managed && !i.accepted) return '待消費端接受';
    if (i.approved && !agents.includes(k)) return '已核准';
    return evidence(i) || (i.high && !i.approved?'待覆核':i.approved?'待啟用':agents.includes(k)?'可啟用':'可核准');
  }
  function gate(k) {
    const i=data.items[k];
    if (!valid() || !edit()) return '唯讀，請洽專案管理者';
    if (i.life || i.decision) return i.life || i.decision;
    if (i.author===actor()) return '作者不得自審';
    if (k==='erp') return admin()?(ui.grant?'':'請確認 ERP 提交權'):'需 Workspace 管理員指派';
    if (blocked(k)) return blocked(k);
    if (i.managed && !i.accepted) return '待消費端接受';
    if (agents.includes(k) && !i.target) return '待配置';
    if (i.high && !i.approved && i.reviewers.includes(actor())) return '需另一位具名覆核者';
    return evidence(i);
  }
  const button = (text,cmd,style='',disabled=false) =>
    '<button type="button" data-cr="'+cmd+'" class="'+style+'" '+(style==='current'?'aria-current="page" ':'')+(disabled?'disabled':'')+'>'+esc(text)+'</button>';
  const pick = (name,caption,values,current) => '<label>'+caption+'<select data-choice="'+name+'">'+
    values.map(v=>'<option '+(v===current?'selected':'')+'>'+esc(v)+'</option>').join('')+'</select></label>';
  const check = (name,text,on=false) => '<label class="cr-check"><input type="checkbox" data-check="'+name+'" '+(on?'checked':'')+'>'+esc(text)+'</label>';
  const tabs = (values,active,cmd) => '<div class="cr-tabs">'+values.map(v=>button(v,cmd+':'+v,v===active?'current':'')).join('')+'</div>';
  const badge = status => {
    const ok=['可啟用','已核准','已啟用','可核准','通過'].includes(status);
    return '<span class="cr-badge '+(ok?'ok':'')+'">'+(ok?'✓ ':'◷ ')+esc(status)+'</span>';
  };
  function summary() {
    return agents.map(k=>k+' '+state(k)+(blocked(k)?'（'+blocked(k)+'）':'')).join('，');
  }
  function inbox() {
    if (!data.items) return '<section class="cr-box"><h2>尚無申請</h2>'+
      (admin()?'使用接入精靈設定 ERP，等待首次握手。':'請洽 Workspace 管理員開放申請。')+
      (data.permissions?'<p>已配置 '+esc(data.permissions.join('、'))+' · erp</p>'+ (admin()?button('模擬首次提交','first'):''):'')+'</section>';
    const statuses=agents.map(state);
    const filters={type:['申請類型','新服務接入','資源更新','配給異動'],client:['消費端','ERP','CRM'],
      wait:['等待時間','少於 1 小時','超過 1 小時'],status:['狀態',...new Set(statuses)]};
    const type=data.type||'新服務接入';
    const values=[type,'ERP','超過 1 小時',...statuses];
    const match=Object.values(ui.filters).every(v=>!v||values.includes(v)) && (!ui.mine || keys.some(actionable));
    const pending=agents.some(k=>!data.items[k].life);
    return '<div class="cr-row">'+Object.entries(filters).map(([key,[caption,...opts]])=>
      pick(key,caption,['全部',...opts],ui.filters[key])).join('')+check('mine','需我處理',ui.mine)+'</div>'+
      (!pending?'<p>已處理完畢，請至已啟用或歷程查詢。</p>':!match?'<p>無符合結果</p>'+button('清除條件','clear'):
      '<section class="cr-box"><div class="cr-row"><h2>ERP · '+type+'</h2>'+badge('高風險 · 寫入')+
      '<span>SDK · 等待 2 小時</span></div><p>3 項需求 · 5 個 Skill · '+statuses.filter(s=>s==='可啟用').length+
      ' 項可啟用</p><p>'+summary()+'</p>'+button((edit()?'審查':'檢視')+'申請 184','open','primary')+'</section>');
  }
  function actionable(k) {
    const i=data.items[k];
    return edit() && !i.life && !i.decision && !blocked(k) && (agents.includes(k)||!i.approved) &&
      (k!=='erp'||admin()) && i.author!==actor() && !i.reviewers.includes(actor());
  }
  function tree() {
    return '<section class="cr-box cr-tree"><h2>需求與相依資源</h2>'+keys.map(k=>{
      const i=data.items[k];
      return '<div class="cr-node '+(ui.key===k?'chosen':'')+'">'+
        (edit() && agents.includes(k) && !i.life?check(k,'選取 '+title(k),ui.selected.has(k)):'')+
        '<button data-cr="item:'+k+'">'+esc(label(k))+badge(state(k))+'</button>'+
        (dependencies[k]?'<small>'+dependencies[k].join(' · ')+'</small>':'')+'</div>';
    }).join('')+(edit()?button('批次核准並啟用（'+ui.selected.size+'）','batch','',!ui.selected.size):'')+'</section>';
  }
  function config(k,i) {
    if (k==='erp'&&!admin()&&!i.approved) return '管理權與提交權待指派';
    if (k==='erp') return i.approved?'管理者 · '+esc(i.owner||'吳采瑜')+'　可提交 · ERP':
      '<p>首次申請不取得所有權。CRM 同名申請保留待審。</p>'+pick('owner','指定管理者',['吳采瑜','林怡安'],ui.owner)+
      check('grant','允許 ERP 提交至 erp',ui.grant);
    if (!agents.includes(k)) return '<p>文字型 Skill · 影響 '+related(k).length+' 項需求</p>'+related(k).map(a=>button(title(a),'item:'+a)).join(' ')+
      (i.managed?'<p>受管衍生版 · '+(i.accepted?'ERP 已接受':'須由 ERP 明確接受')+'</p>':'');
    return '<p>必要 · '+dependencies[k].map(d=>button(label(d),'item:'+d)).join(' ')+
      '</p><p>選用 · OCR 未授權，不阻擋配給。契約 invoice → result</p>'+
      (edit()?'<h3>全部符合</h3><p>Finance A · Project · '+dependencies[k].length+'/'+dependencies[k].length+
      ' · 無額外工具</p><p>Finance B · Workspace · 額外寫入工具已隔離</p>'+
      '<details><summary>需補配置 · Group West（公司目錄）</summary>North 缺 '+dependencies[k][0]+
      '，South 版本不符。成員逐一檢查，群組缺掛載授權。</details><p>已選 · '+esc(i.target||'尚未指定，建議不會自動啟用')+'</p>'+
      (!i.life && !i.decision?button('選擇 Finance A','target:A')+' '+button('選擇 Finance B','target:B')+' '+button('建立專案衍生配置','derive'):''):
      '候選及內部授權資訊已遮蔽');
  }
  // Project the visible content before rendering or generating downloads.
  function body(k,old=false) {
    if (!edit()) return '';
    const text={read:'擷取發票號碼與日期。',check:'檢查必填欄位。',total:'核對各項加總。',
      tax:'標記稅額不一致的項目。',explain:'以繁體中文說明差異。'};
    const i=data.items[k];
    if (agents.includes(k)) return dependencies[k].map(d=>body(d,old)).join('\n');
    if (old) return k==='tax'?'檢查稅額。':i.managed?text[k]:'尚無生效版';
    return text[k]+(i.managed?'\n遮蔽所有個人資料。':'')+(k==='tax'?'\n  保留 <invoice> 原文。\n'+
      Array.from({length:36},(_,n)=>'第 '+(n+1)+' 欄 · 核對稅率、未稅金額與四捨五入後的應稅總額。').join('\n'):'');
  }
  function diff(k,i) {
    if (!edit()) return '無正文權限，請洽 Workspace 管理員。';
    const print=old=>'<pre tabindex="0">'+esc(ui.spaces?body(k,old).replaceAll(' ','·').replaceAll('\n','↵\n'):body(k,old))+'</pre>';
    const summary='工具 · '+(i.high?'新增寫入（雙人覆核）':'無擴權')+' ｜ 順序 · '+(dependencies[k]||[k]).join(' → ')+' ｜ 模型政策 · 受管 v2';
    return '<p id="cr-summary">'+summary+'</p>'+button('複製摘要','copy')+
      '<div class="cr-row">'+pick('mode','檢視',['並列差異','生效原文','候選原文'],ui.mode)+check('spaces','顯示空白與換行',ui.spaces)+'</div>'+
      '<div class="cr-diff">'+(ui.mode==='候選原文'?'':'<div>生效版'+print(true)+'</div>')+
      (ui.mode==='生效原文'?'':'<div>候選版 · r'+i.rev+print(false)+'</div>')+'</div>'+
      (dependencies[k]?'<details><summary>相依資源版本</summary>'+dependencies[k].map(label).join(' → ')+'</details>':'');
  }
  function trial(k,i) {
    return '<p>'+esc(label(k))+' · '+esc(i.target||'隔離草稿')+' · 受管政策 v2<br>沙箱 S1 · 替身工具 ledger · 必要案例 T01 v1</p>'+
      '<p>輸入／期望／實際 · '+(!edit()?'敏感資料已遮蔽':'發票 001 ／ 通過 ／ '+(i.result||'尚無結果'))+'</p>'+
      badge(evidence(i)||'通過')+(i.running?button('更新結果','update','',true):'')+(i.result==='失敗'?' 欄位 result 缺漏':i.expires?' 有效至 '+time(i.expires):'')+
      (edit()&&!i.life&&!i.approved&&!i.decision?'<div class="cr-row">'+check('fail','模擬案例失敗',ui.fail)+
      button('重新試跑','run','',!canRun(k))+button('模擬證據過期','expire','',!!evidence(i))+'</div>':'');
  }
  function history() {
    return '<section class="cr-box"><h2>申請 184 · 稽核鏈</h2><p>ERP · 主體 service · 憑證識別 K01 · Manifest m184 · 受管政策 v2</p>'+
      data.log.map(line=>'<p>'+esc(line)+'</p>').join('')+'</section>';
  }
  function canRun(k) {
    const i=data.items[k];
    return edit() && k!=='erp' && !i.running && !i.life && !i.decision && !blocked(k) &&
      (!agents.includes(k)||i.target) && (!i.managed||i.accepted);
  }
  function decisions(k,i) {
    if (!edit()) return '<p>唯讀 · 請洽專案管理者</p>';
    if (i.life) return button('查看版本與維運','list:已啟用');
    if (k==='erp'&&!admin()&&!i.approved) return '<p>需 Workspace 管理員指派</p>';
    if (i.decision) return '<p>'+i.decision+' · '+esc(i.reason||'缺少個資遮罩規則')+'</p>'+
      button('重新開案','reopen')+(skills.includes(k)?' '+button('建立受管衍生版本','managed'):'');
    if (i.approved && !agents.includes(k)) return '<p>✓ 已核准 · '+esc(i.reviewers.join('、')||i.owner||'吳采瑜')+'</p>';
    const reason=gate(k);
    const dual=i.high&&!i.reviewers.length;
    let primary=button(k==='erp'?'核准 Namespace':dual?'送交覆核':i.approved?'啟用配給':agents.includes(k)?'核准並啟用':'核准資源',
      'approve','primary',!!reason || (k==='erp'&&!ui.grant));
    if (blocked(k)) primary=button('補齊配置','item:'+(data.items.erp.approved?dependencies[k].find(d=>!data.items[d].approved||data.items[d].life):'erp'),'primary');
    else if (i.managed&&!i.accepted) primary=button('模擬 ERP 接受參照','accept','primary');
    else if (agents.includes(k)&&!i.target) primary=button('補齊配置','tab:配給與權限','primary');
    else if (k!=='erp'&&evidence(i)) primary=button('執行隔離試跑','run','primary',!canRun(k));
    return '<div class="cr-decision"><label>審查意見<textarea id="cr-note" rows="2">'+esc(ui.notes[k])+'</textarea></label>'+
      '<p>'+esc(reason||'條件已滿足')+' · '+(i.high?'兩位具名管理者':'具名管理者')+' · '+esc(i.reviewers.join('、'))+'</p>'+
      '<div class="cr-row">'+(!i.approved?button('要求修改','changes')+button('拒絕','reject')+button('儲存草稿','save'):'')+
      (!reason && agents.includes(k)&&!dual&&!i.approved?button('僅核准','only'):'')+primary+'</div>'+
      button('模擬設定衝突','conflict')+'</div>';
  }
  function detail() {
    const k=ui.key,i=data.items[k];
    const tabsForItem=k==='erp'?['配給與權限','歷程']:['配給與權限','內容差異','試跑結果','歷程'];
    const panel=ui.tab==='歷程'?history():ui.tab==='內容差異'?diff(k,i):ui.tab==='試跑結果'?trial(k,i):config(k,i);
    return button('返回申請清單','back')+'<h1>ERP · 申請 184</h1>'+(ui.long?'<p>'+('跨區財務共用服務'.repeat(10))+'</p>':'')+'<p>'+summary()+'</p><div class="cr-grid">'+tree()+
      '<article class="cr-box"><div class="cr-row"><h2 id="cr-item" tabindex="-1">'+esc(label(k))+'</h2>'+badge(state(k))+'</div>'+
      tabs(tabsForItem,ui.tab,'tab')+panel+decisions(k,i)+'</article></div>';
  }
  function active() {
    const versions=agents.filter(k=>data.items?.[k].life);
    if (!versions.length) return '<p>尚無啟用紀錄。請先完成試跑與核准。</p>';
    return pick('signal','模擬觀測',['在線','忙碌','單次失敗','證據過期','尚無心跳'],ui.signal)+versions.map(k=>{
      const i=data.items[k],enabled=i.life==='已啟用',unknown=ui.signal==='證據過期',busy=ui.signal==='忙碌';
      return '<section class="cr-box"><h2>ERP · '+esc(label(k))+'</h2><p>'+esc(i.target)+' · '+badge(i.life)+
        ' · '+(unknown?'狀態未知':busy?'在線但忙碌':'在線')+' · '+(!enabled||unknown?'不可送件':busy?'可排隊':'可送件')+
        ' · '+(enabled&&!busy&&!unknown?'可立即執行':'不可立即執行')+'</p><p>'+
        (ui.signal==='尚無心跳'?'尚未收到服務回報 · <a href="../../guides/consumer-registration.md">串接指南</a>':
        (ui.signal==='單次失敗'?'連線降級 · 保留有效證據 · ':'')+'最近觀測 10 秒前 · 2 個執行個體 · 最後送件 5 分鐘前')+'</p>'+
        button('任務 T184 稽核','list:歷程')+' '+(edit() && i.life!=='已撤銷'?
        (enabled?button('一般停用','stop:'+k):i.life==='已停用'?button('重驗並啟用','resume:'+k):'')+
        (i.life!=='已退役'?button('退役','retire:'+k):'')+button('緊急撤銷','revoke:'+k,'critical')+
        dependencies[k].map(d=>button('撤銷 '+label(d),'revoke:'+d,'critical')).join(''):'')+'</section>';
    }).join('')+(data.revoked?'<section class="cr-box">已取消排隊 2 · 已中止 1 · 無法中止 1（外部已提交）· 未知 1（待回報） '+button('查看稽核','list:歷程')+'</section>':'');
  }
  const permissions=['requestAgent','registerSkill','registerHarness'];
  function wizard() {
    return '<section class="cr-box"><h2>專案接入 · ERP</h2>'+pick('modeKey','憑證模式',['使用已配置的 Agent','允許提交需求'],ui.modeKey)+
      (ui.modeKey==='允許提交需求'?'<fieldset><legend>申請權限 · Namespace 範圍</legend>'+
        [...permissions,'erp'].map(v=>check(v,v,ui.grants.has(v))).join('')+'</fieldset>':'')+
      button('建立示範憑證','issue','primary')+' '+button('取消','back')+'</section>';
  }
  function exportable() {
    return ui.client==='ERP'?agents.filter(k=>data.items?.[k].life==='已啟用'&&!blocked(k)):[];
  }
  function exporting() {
    const list=exportable();
    return '<section class="cr-box"><h2>匯出 Manifest</h2>'+pick('clientId','Access Client',['請選擇','ERP','CRM'],ui.client)+
      list.map(k=>check('export-'+k,label(k)+' → '+data.items[k].target+' · invoice → result · 選用 OCR 未授權',ui.exports.has(k))).join('')+
      (ui.client==='CRM'?'<p>CRM 未獲 ERP 配給授權。</p>':!list.length?'<p>請選擇已有啟用配給的消費端。</p>':'')+
      pick('format','格式',['Consumer','Development'],ui.format)+
      (ui.format==='Development'?'<p>'+(admin()&&!ui.denied?'包含正文 · '+exportSkills().map(label).join('、'):
      '正文已隱藏，請向 Workspace 管理員申請逐項匯出權限。')+'</p>'+button('模擬收回匯出權','deny'):'')+
      '<p>不含憑證及內部節點資訊。</p>'+button('下載設定','download','primary',!mayDownload())+' '+button('取消','back')+'</section>';
  }
  const exportSkills=()=>[...new Set([...ui.exports].flatMap(k=>dependencies[k]))];
  function mayDownload() {
    return valid() && edit() && ui.exports.size && [...ui.exports].every(k=>exportable().includes(k)) &&
      (ui.format!=='Development'||(admin()&&!ui.denied));
  }
  // Seed projects use p1…p3. The workbench creates project-<base36 timestamp>.
  function projectRef() {
    const seeded = /^p[1-3]$/.test(p);
    const serial = seeded ? Number(p.slice(1)) : parseInt(p.slice('project-'.length),36);
    const suffix = serial.toString(16).padStart(12,'0');
    const slug = {p1:'customer-support',p2:'case-routing',p3:'developer-desk'}[p] || p;
    return {id:'prj_019b4a2e-7c12-7000-8000-'+suffix,slug};
  }
  function download(blank) {
    if (!blank&&!mayDownload()) return refresh('匯出權限已變更');
    const manifest={manifestVersion:'1.0',project:projectRef(),namespace:'erp',accessClient:'ac_erp',
      agents:blank?[]:[...ui.exports].map(k=>({name:title(k),bindingId:'bind_'+k,bindingRevision:data.items[k].rev,
        requiredSkills:dependencies[k].map(d=>({name:title(d),revision:data.items[d].rev})),requiredCapabilities:['invoice-'+k],optionalSkills:[],harnesses:[],
        inputSchema:{type:'object',required:['invoice']},outputSchema:{type:'object',required:['result']}}))};
    if (!blank&&ui.format==='Development') manifest.skills=exportSkills().map(k=>({name:k,content:body(k)}));
    const link=document.createElement('a');
    link.href=URL.createObjectURL(new Blob([JSON.stringify(manifest,null,2)],{type:'application/json'}));
    link.download='manifest.json';
    link.click();
    setTimeout(()=>URL.revokeObjectURL(link.href),1000);
    if (!blank) record('匯出 '+ui.format+' · '+[...ui.exports].map(label).join('、'));
  }
  function view() {
    if (!valid()) return '<h1>無法驗權，請重新選擇授權專案。</h1>';
    let content;
    if (ui.error) content='<p>'+ui.error+'</p>'+button('重新載入','retry');
    else if (ui.page==='wizard'&&admin()) content=wizard();
    else if (ui.page==='export'&&edit()) content=exporting();
    else if (ui.key) content=detail();
    else content='<div class="cr-row"><h1>註冊審核中心</h1>'+(admin()?button('接入精靈','wizard'):'')+
      (edit()?button('匯出設定','export'):'')+'</div>'+tabs(['待處理','已啟用','歷程'],ui.list,'list')+
      (ui.list==='待處理'?inbox():ui.list==='已啟用'?active():data.items?history():'尚無歷程')+
      '<details><summary>示範情境</summary>'+button('網路失敗','network')+button('驗權失敗','denied')+button('長名稱','long')+'</details>';
    return '<div id="cr"><small>示範 · '+esc(pr().name)+' ／ '+esc(actor())+' · '+(edit()?'審查':'唯讀')+
      '</small><div id="cr-live" role="status" tabindex="-1">'+esc(ui.message)+'</div>'+content+
      '<dialog id="cr-dialog" aria-labelledby="cr-title"></dialog></div>';
  }
  function refresh(message='',focus) {
    ui.message=message;
    render();
    const target=focus?main.querySelector(focus):message?main.querySelector('#cr-live'):null;
    target?.focus({preventScroll:true});
    if (target) target.scrollIntoView({block:'nearest'});
  }
  function confirmAction(heading,html,action,callback) {
    const box=document.getElementById('cr-dialog'),current=data,owner=scope;
    box.innerHTML='<form><h2 id="cr-title">'+esc(heading)+'</h2>'+html+
      '<p role="alert"></p><div class="cr-row">'+button('取消','cancel')+'<button class="primary">'+esc(action)+'</button></div></form>';
    box.querySelector('form').onsubmit=e=>{
      e.preventDefault();
      if (!valid()||!edit()||data!==current||scope!==owner) return box.close();
      const issue=callback(new FormData(e.target));
      if (issue) box.querySelector('[role=alert]').textContent=issue;
      else box.close();
    };
    box.onclose=()=>box.replaceChildren();
    box.showModal();
  }
  function approve(k,only=false) {
    const i=data.items[k];
    const reason=gate(k);
    if (reason) return reason;
    if (!i.approved) {
      i.reviewers.push(actor());
      if (i.high && i.reviewers.length<2) {
        record(label(k)+' 初審通過，送交覆核');
        return '已送交覆核';
      }
      if (k==='erp') i.owner=ui.owner||'吳采瑜';
      i.approved=true;
      record('核准 '+label(k)+' '+(ui.notes[k]||''));
    }
    if (!only && agents.includes(k)) {
      i.life='已啟用';
      record('啟用 '+label(k)+' · '+i.target+' · '+dependencies[k].map(label).join('、'));
      ui.selected.delete(k);
      return '已啟用';
    }
    return '已核准';
  }
  function review(batch,only) {
    const selection=batch?[...ui.selected]:[ui.key];
    const reason=k=>gate(k)||(batch&&data.items[k].high&&!data.items[k].reviewers.length?'先送交覆核':'');
    const ready=selection.filter(k=>!reason(k));
    const versions=new Map(ready.map(k=>[k,data.items[k].rev]));
    const prefix='選取 '+selection.length+' · 可執行 '+ready.length+' · 跳過 '+(selection.length-ready.length)+
      ' · 相依阻擋 '+selection.filter(k=>blocked(k)).length;
    confirmAction(batch?'批次確認':'確認決策','<p>'+prefix+'</p>'+selection.map(k=>'<p>'+esc(label(k))+' · '+
      esc(reason(k)||'可執行')+'</p>').join('')+
      '<label class="cr-check"><input type="checkbox" required>已檢視差異、權限及適用的試跑結果</label>','確認送出',()=>{
        if (!ready.length) return '無可執行項目，請取消並補齊條件。';
        const results=selection.map(k=>{
          if (!versions.has(k)) return [k,reason(k)||'請重新確認'];
          if (versions.get(k)!==data.items[k].rev || evidence(data.items[k])==='證據過期') {
            ui.selected.delete(k);
            return [k,'設定已更新，請重新檢視差異'];
          }
          return [k,reason(k)||approve(k,only)];
        });
        const count=results.filter(([,v])=>v==='已啟用').length;
        refresh((count?'已啟用 '+count+' 項。':'')+results.map(([k,v])=>k+' '+v).join('，')+'。'+summary());
      });
  }
  function resetEvidence(i) {
    Object.assign(i,{approved:false,reviewers:[],result:'',expires:0,running:null});
  }
  function run(k) {
    if (!canRun(k)) return;
    const i=data.items[k],project=data,failed=ui.fail;
    resetEvidence(i);
    const id=setTimeout(()=>{
      if (i.running!==id) return;
      i.running=null;
      i.result=failed?'失敗':'通過';
      i.expires=failed?0:Date.now()+3600000;
      project.log.unshift(time(Date.now())+' · T01 · '+title(k)+' r'+i.rev+' · '+i.result);
      if (data!==project||!valid()) return;
      const live=main.querySelector('#cr-live');
      if (live) live.textContent=label(k)+' 試跑'+i.result+'。請更新結果。';
      const reload=main.querySelector('[data-cr="update"]');
      if (reload) reload.disabled=false;
    },900);
    i.running=id;
    ui.tab='試跑結果';
    record('啟動 T01 '+label(k)+' · '+(i.target||'隔離草稿')+' · '+(dependencies[k]||[]).map(label).join('、'));
    refresh('隔離試跑中，可離頁。');
  }
  function lifecycle(cmd,k) {
    const i=data.items[k], affected=agents.includes(k)?[k]:related(k);
    const name=cmd==='stop'?'一般停用':cmd==='retire'?'退役':'緊急撤銷';
    const consequence={stop:'拒新件，暫停排隊與重試，允許執行中完成。',
      retire:'永久拒新件，既有任務依政策完成。不可恢復。',
      revoke:'不可恢復。拒新件、取消排隊、要求中止，阻擋工具與重試。已發生的外部操作無法撤回。'}[cmd];
    confirmAction(name+' · '+label(k),'<p>'+esc(pr().name)+' · ERP · '+affected.map(a=>esc(label(a))+' / '+esc(data.items[a].target||'未配置')).join('、')+
      '</p><p>可見範圍 · Group 0 · 排隊 2 · 執行中 3</p><p>'+consequence+'</p>'+
      '<label>理由<input name="reason" required></label><label>輸入目標名稱 '+title(k)+'<input name="target" required></label>',
      '確認'+name,f=>{
        if (f.get('target')!==title(k)||!f.get('reason').trim()) return '請填寫理由與正確目標名稱。';
        i.life={stop:'已停用',retire:'已退役',revoke:'已撤銷'}[cmd];
        if (cmd==='revoke') {
          for (const a of affected) if (data.items[a].life) data.items[a].life=i.life;
          data.revoked=true;
          record('T184 · 取消 2，中止 1，無法中止 1，未知 1');
        }
        record(name+' '+label(k)+' · '+f.get('reason')+' · '+affected.join('、'));
        refresh(name+'已記錄。'+consequence);
      });
  }
  function openItem(k) {
    ui.key=k;
    ui.tab='配給與權限';
    ui.mode='並列差異';
    ui.fail=false;
    ui.notes[k]??=data.items[k].draft?.[actor()]||'';
    refresh('','#cr-item');
  }
  main.addEventListener('input',e=>{
    if (e.target.id==='cr-note') ui.notes[ui.key]=e.target.value;
  });
  main.addEventListener('change',e=>{
    if (!valid()) return;
    const {choice,check:key}=e.target.dataset;
    if (!choice&&!key) return;
    const {value,checked}=e.target;
    const positions=[...main.querySelectorAll('pre')].map(el=>el.scrollTop);
    if (choice==='clientId') { ui.client=value; ui.exports.clear(); }
    else if (['mode','modeKey','signal','owner','format'].includes(choice)) ui[choice]=value;
    else if (choice) ui.filters[choice]=value==='全部'?'':value;
    else if (['spaces','mine','fail','grant'].includes(key)) ui[key]=checked;
    else {
      const set=key.startsWith('export-')?ui.exports:agents.includes(key)?ui.selected:ui.grants;
      const id=key.replace('export-','');
      if (checked) set.add(id);
      else set.delete(id);
    }
    refresh('',choice?'[data-choice="'+choice+'"]':'[data-check="'+key+'"]');
    main.querySelectorAll('pre').forEach((el,n)=>el.scrollTop=positions[n]||Math.max(0,...positions));
  });
  main.addEventListener('click',e=>{
    const control=e.target.closest('[data-cr]');
    if (!control) return;
    if (control.dataset.cr.startsWith('jump:') && shortcut()) {
      const target=control.dataset.cr.split(':')[1];
      go('registration');
      if (!valid()) return;
      if (target==='history') {
        ui.list='歷程';
        return refresh();
      }
      ui.y=0;
      return openItem(target);
    }
    if (!valid()) return;
    const [cmd,arg]=control.dataset.cr.split(':');
    const k=ui.key,i=data.items?.[k];
    switch (cmd) {
      case 'long': ui.long=!ui.long; break;
      case 'network': ui.error='網路失敗，請檢查連線後重試。'; break;
      case 'denied':
        scope=null;
        sync();
        ui.error='驗權失敗，請確認專案指派。';
        break;
      case 'retry': ui.error=''; break;
      case 'clear': ui.filters={}; ui.mine=false; break;
      case 'list': ui.list=arg; ui.key=null; return refresh('','[data-cr="list:'+arg+'"]');
      case 'open':
        ui.y=scrollY;
        return openItem(keys.find(actionable)||'reader');
      case 'item': return openItem(arg);
      case 'back': {
        const selector=ui.key?'open':ui.page;
        ui.page=ui.key=null;
        refresh('','[data-cr="'+selector+'"]');
        if (selector==='open') window.scrollTo(0,ui.y);
        return;
      }
      case 'tab': ui.tab=arg; return refresh('','[data-cr="tab:'+arg+'"]');
      case 'copy':
        navigator.clipboard.writeText(main.querySelector('#cr-summary').textContent).then(
          ()=>control.textContent='已複製',()=>control.textContent='請手動複製');
        return;
      case 'cancel': control.closest('dialog').close(); return;
      case 'update': return refresh('結果已更新');
      default: {
        if (!edit()) return;
        switch (cmd) {
          case 'wizard':
            if (!admin()) return;
            ui.page='wizard'; ui.grants=new Set(); ui.modeKey='使用已配置的 Agent'; break;
          case 'issue': {
            if (!admin()) return;
            const open=ui.modeKey==='允許提交需求';
            if (open && (!ui.grants.has('erp') || ui.grants.size<2)) return refresh('請明選權限及 Namespace。');
            data.permissions=open?permissions.filter(v=>ui.grants.has(v)):['discover','invoke'];
            ui.page=null;
            record('建立示範憑證 · '+data.permissions.join('、'));
            refresh('請從外部注入憑證，勿寫入 Manifest。');
            return confirmAction('只顯示一次','<p>示範 Key · DEMO-'+crypto.randomUUID()+'</p>由服務的機密管理工具注入。'+
              button('下載空白範本','blank'),'已保存',()=>refresh('示範憑證已隱藏'));
          }
          case 'blank': return download(true);
          case 'first':
            if (!admin() || data.items) return;
            if (!['requestAgent','registerSkill'].every(v=>data.permissions.includes(v))) return refresh('缺少 requestAgent 或 registerSkill，請重新設定。');
            const submission=sample(true);
            submission.log.push(...data.log);
            Object.assign(data,submission);
            break;
          case 'export': ui.page='export'; ui.exports=new Set(); ui.client='請選擇'; ui.format='Consumer'; break;
          case 'deny': ui.denied=true; break;
          case 'download': return download(false);
          case 'target':
          case 'derive': {
            const target=cmd==='derive'?'Finance A · 專案版':'Finance '+arg;
            if (i.life || i.decision || target===i.target) return;
            return confirmAction('確認配置差異','<p>'+esc(i.target||'無')+' → '+target+'</p>'+
              (cmd==='derive'?'僅修改本專案，新增寫入，需要雙人覆核。':'固定必要 Skill，隔離額外工具。')+'須重新試跑。',
              '確認配置',()=>{
                resetEvidence(i);
                i.target=target;
                i.high=cmd==='derive';
                if (i.high) i.author=actor();
                i.rev++;
                data.type='配給異動';
                record('配置 '+label(k)+' · '+target);
                refresh('已更新配置，舊證據失效');
              });
          }
          case 'run': return run(k);
          case 'expire': i.expires=0; return refresh('證據過期，請重新試跑');
          case 'approve':
          case 'only': return review(false,cmd==='only');
          case 'batch': return review(true,false);
          case 'changes':
          case 'reject':
            if (!ui.notes[k]?.trim()) return refresh('請先填寫審查意見');
            if (i.author===actor()) return refresh('作者不得自審');
            if (k==='erp'&&!admin()) return refresh('需 Workspace 管理員指派');
            i.reason=ui.notes[k];
            i.decision=cmd==='changes'?'要求修改':'已拒絕';
            record(label(k)+' '+i.decision+' · '+i.reason);
            break;
          case 'save':
            i.draft??={};
            i.draft[actor()]=ui.notes[k]||'';
            return refresh('已儲存個人草稿');
          case 'managed':
          case 'reopen':
            return confirmAction('重新審查',cmd==='managed'?'另建版本，新增個資遮蔽指令。原文保留，需 ERP 明確接受。':
              '沿用原文，保留先前決策並重新試跑。','確認重審',()=>{
                i.decision='';
                resetEvidence(i);
                if (cmd==='managed') {
                  i.rev++; i.managed=true; i.author=actor(); i.accepted=false;
                  data.type='資源更新';
                }
                record('重審 '+label(k));
                refresh('已重開審查');
              });
          case 'accept': i.accepted=true; record('ERP 接受 '+label(k)); break;
          case 'conflict':
            ui.selected.clear(); ui.grant=false;
            resetEvidence(i); i.rev++;
            ui.tab=k==='erp'?'配給與權限':'內容差異';
            record('設定異動 '+label(k));
            return refresh('設定已更新，請重新檢視差異');
          case 'stop':
          case 'retire':
          case 'revoke': return lifecycle(cmd,arg);
          case 'resume': {
            const item=data.items[arg];
            if (item.life!=='已停用'||blocked(arg)) return;
            if (evidence(item)) {
              item.life='';
              resetEvidence(item);
              ui.list='待處理';
              return openItem(arg);
            }
            item.life='已啟用';
            record('重驗並啟用 '+label(arg));
            break;
          }
          default: return;
        }
      }
    }
    refresh();
  });
  function shortcut() {
    if (!allowed('registration') || !accessWorkspaces(role).includes(w) || pr()?.w!==w || !data.items) return '';
    const entry={
      keys:['Access Client · ERP','reader'], agent:['Agent · invoice-reviewer','reviewer'],
      governance:['Skill · '+label('check'),'check'], jobs:['任務 T184 · 稽核鏈','history']
    }[page];
    if (!entry || (page==='jobs'&&!agents.some(k=>data.items[k].life))) return '';
    return '<p>示範申請 184 · '+button(entry[0],'jump:'+entry[1])+'</p>';
  }
  return {view,sync,shortcut};
})();
