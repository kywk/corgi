// The directory and role assignments below are local prototype records.
let accessPreview = null;
function clearAccessPreview() { accessPreview = null; }
function accessPreviewName() { return accessPreview?.name || ''; }
function activeAuditBinding() {
  if (role !== 'audit' || !accessPreview) return null;
  return db.rbac.bindings.find(b => b.id === accessPreview.bindingId && b.template === 'audit' &&
    (b.subject === accessPreview.id || accessPreview.groups.includes(b.subject)));
}
function canReadGlobalAudit() {
  if (role === 'audit' && accessPreview) return activeAuditBinding()?.scope === '*';
  return role === 'superadmin' || role === 'audit';
}
function canExportAudit() {
  if (role === 'superadmin') return true;
  const b = activeAuditBinding();
  return Boolean(b && (b.scope === '*' || b.scope === w) && b.permissions?.includes('audit.export'));
}
function accessWorkspaces(template) {
  if (template === 'audit' && accessPreview) {
    const b = activeAuditBinding();
    return db.ws.filter(ws => b && (b.scope === '*' || b.scope === ws.id)).map(ws => ws.id);
  }
  if (!template.startsWith('workspace ')) return db.ws.map(x => x.id);
  if (!accessPreview) return db.ws.filter(x => x.id === 'w1').map(x => x.id);
  return db.ws.filter(ws => db.rbac.bindings.some(b =>
    b.template === template && b.scope === ws.id &&
    (b.subject === accessPreview.id || accessPreview.groups.includes(b.subject)))).map(x => x.id);
}
const projectAccess = (() => {
  const people = [
    { id: 'an', name: '林怡安', groups: ['admins'] },
    { id: 'chen', name: '陳志明', groups: ['models'] },
    { id: 'yu', name: '吳采瑜', groups: ['team-ops', 'builders'] },
    { id: 'lee', name: '李柏翰', groups: ['builders'] },
    { id: 'yen', name: '葉子晴', groups: ['finance'] },
    { id: 'hsu', name: '許孟軒', groups: ['review'] }
  ];
  const groups = [
    ['admins', 'corgi-platform-admins', 'superadmin'],
    ['models', 'corgi-model-owners', 'ai manager'],
    ['team-ops', 'cx-team-leads', 'workspace admin'],
    ['builders', 'cx-agent-builders', 'workspace manager'],
    ['finance', 'finance-analysts', 'business manager'],
    ['review', 'internal-auditors', 'audit']
  ];
  const subjects = [
    ...people.map(person => ({ id: person.id, name: person.name })),
    ...groups.map(([id, name]) => ({ id, name }))
  ];
  const isScoped = key => key.startsWith('workspace ');
  const titleOf = id => subjects.find(x => x.id === id)?.name || id;
  const scopeName = id => id === '*' ? '全平台' : name('ws', id);
  const roleNames = Object.keys(roles);
  if (!db.rbac) db.rbac = {
    bindings: groups.map(([subject, , template], i) => ({
      id: 'access-' + i, subject, template, scope: isScoped(template) ? 'w1' : '*'
    })),
    sessions: Object.fromEntries(people.map(person => [person.id, 1]))
  };
  const state = db.rbac;
  const tabs = ['角色指派', '有效權限', '角色矩陣', '登入與會話'];
  let tab = tabs[0], personId = 'yu', workspaceId = w;
  const row = (body, actions = '') => '<div class="line"><div>' + body + '</div><div class="tools">' + actions + '</div></div>';
  const button = (text, method, primary = false) => action(text, 'projectAccess.' + method, primary ? 'primary' : '');
  const description = b => titleOf(b.subject) + ' ／ ' + b.template + ' ／ ' + scopeName(b.scope) + (b.permissions?.includes('audit.export') ? ' · 可匯出稽核' : '');
  function commit(event, scope, detail) {
    logChange(event, '授權', scope === '*' ? 'global' : scope, '', detail);
    saveState();
    msg = event;
    render();
  }
  function permitted(template, target, write) {
    // Use the same gates as the workspace UI; temporarily evaluate a template.
    const active = role;
    try {
      role = template;
      return allowed(target) && (!write || canEdit(target));
    } finally { role = active; }
  }
  function applicable(person, ws) {
    return state.bindings.filter(b => (person.id === b.subject || person.groups.includes(b.subject)) &&
      (b.scope === '*' || b.scope === ws));
  }
  function validScope(template, scope) {
    return roleNames.includes(template) && scopeChoices(template).some(x => x.id === scope);
  }
  function scopeChoices(template) {
    const global = { id: '*', name: '全平台' };
    if (template === 'audit') return [global, ...db.ws];
    return isScoped(template) ? db.ws : [global];
  }
  function formScope() {
    const template = form.elements.template.value;
    const choices = scopeChoices(template);
    document.querySelector('#access-extra').hidden = template !== 'audit';
    if (template !== 'audit') form.elements.auditExport.checked = false;
    form.elements.scope.innerHTML = options(choices, form.elements.scope.value);
  }
  function editor(id) {
    if (role !== 'superadmin') return;
    const binding = state.bindings.find(x => x.id === id);
    const selected = binding?.template || 'workspace manager';
    const html = sel('操作者或企業群組', 'subject', subjects, binding?.subject || 'lee') +
      sel('角色模板', 'template', strings(roleNames), selected) +
      sel('生效範圍', 'scope', scopeChoices(selected), binding?.scope || w) +
      '<fieldset id="access-extra" class="choices" ' + (selected === 'audit' ? '' : 'hidden') + '><legend>額外權限</legend><label><input type="checkbox" name="auditExport" ' +
      (binding?.permissions?.includes('audit.export') ? 'checked' : '') + '> 匯出稽核快照</label><small>audit.export · 限本次指派範圍。</small></fieldset>' +
      input('異動理由', 'reason', '', 'required maxlength="180"') +
      '<small>群組指派會套用至該群組所有成員。示範目錄成員資料可在「有效權限」查閱。</small>';
    openForm(binding ? '編輯角色指派' : '新增角色指派', html, '儲存指派', data => {
      if (role !== 'superadmin') return '需要 superadmin 權限。';
      const subject = data.get('subject'), template = data.get('template'), scope = data.get('scope');
      if (!subjects.some(x => x.id === subject) || !validScope(template, scope)) return '請選擇有效的身分與範圍。';
      const reason = data.get('reason').trim();
      if (!reason) return '請填寫異動理由。';
      if (state.bindings.some(b => b !== binding && b.subject === subject && b.template === template && b.scope === scope))
        return '此身分已有相同角色及範圍的指派。';
      const permissions = template === 'audit' && data.has('auditExport') ? ['audit.export'] : [];
      const next = { id: binding?.id || crypto.randomUUID(), subject, template, scope, permissions };
      const proposed = state.bindings.filter(b => b !== binding).concat(next);
      if (!hasAdmin(proposed)) return '請保留至少一位可登入的平台管理者。';
      const before = binding ? description(binding) : '尚未指派';
      state.bindings = proposed;
      commit('儲存角色指派', scope, before + ' → ' + description(next) + '。理由：' + reason);
    });
    form.elements.template.onchange = formScope;
  }
  function hasAdmin(bindings) {
    return bindings.some(b => b.template === 'superadmin' && b.scope === '*' &&
      people.some(person => person.id === b.subject || person.groups.includes(b.subject)));
  }
  function revoke(id) {
    if (role !== 'superadmin') return;
    const b = state.bindings.find(binding => binding.id === id);
    if (!b) return;
    openForm('撤銷角色指派', '<p>' + esc(description(b)) + '</p>' + input('撤銷理由', 'reason', '', 'required maxlength="180"'), '確認撤銷', data => {
      if (role !== 'superadmin') return '需要 superadmin 權限。';
      const reason = data.get('reason').trim();
      if (!reason) return '請填寫撤銷理由。';
      const remaining = state.bindings.filter(binding => binding !== b);
      if (!hasAdmin(remaining)) return '請先指派另一位平台管理者。';
      state.bindings = remaining;
      commit('撤銷角色指派', b.scope, description(b) + ' → 已移除。理由：' + reason);
    });
  }
  function assignments() {
    return '<section class="panel">' + row('<h2>生效中的指派</h2><small>直接指派與群組指派可並存，同一範圍內取權限聯集。</small>',
      role === 'superadmin' ? button('新增指派', 'editor()', true) : '<small>唯讀</small>') +
      state.bindings.map(b => row('<strong>' + esc(titleOf(b.subject)) + '</strong><small>' +
        (people.some(person => person.id === b.subject) ? '具名操作者' : '企業群組') + ' · ' +
        esc(scopeName(b.scope)) + '</small>', '<code>' + esc(b.template) + '</code>' +
        (role === 'superadmin' ? button('編輯', "editor('" + b.id + "')") + button('撤銷', "revoke('" + b.id + "')") : ''))).join('') + '</section>';
  }
  const pages = () => Object.keys(labels).filter(k => k !== 'overview');
  function experience(id) {
    if (role !== 'superadmin') return;
    const person = people.find(x => x.id === personId);
    const b = applicable(person, workspaceId).find(item => item.id === id);
    if (!b) return;
    accessPreview = { ...person, bindingId: b.id };
    role = b.template;
    w = workspaceId;
    p = items('project')[0]?.id || '';
    go(home());
  }
  function effective() {
    const person = people.find(x => x.id === personId);
    if (!db.ws.some(x => x.id === workspaceId)) workspaceId = db.ws[0]?.id;
    const bindings = applicable(person, workspaceId);
    return '<section class="panel">' + row('<h2>驗算操作者權限</h2><small>切換目標 Workspace，可比較同一位成員在不同團隊的授權。</small>') +
      '<div class="line"><label>操作者 <select onchange="projectAccess.pickPerson(this.value)">' + options(people, personId) +
      '</select></label><label>Workspace <select onchange="projectAccess.pickWorkspace(this.value)">' + options(db.ws, workspaceId) +
      '</select></label></div>' + row('<b>目錄群組</b><p>' + esc(person.groups.map(titleOf).join('、')) + '</p>') +
      row('<b>生效來源</b><p>' + (bindings.length ? '驗算包含以下來源的聯集。可選擇單一角色體驗實際畫面。' : '此 Workspace 沒有適用指派') + '</p>') + bindings.map(b => row(esc(description(b)), role === 'superadmin' ? button('以此授權體驗', "experience('" + b.id + "')") : '')).join('') +
      '</section><section class="panel">' + row('<h2>有效操作</h2>') + row('<b>匯出稽核快照</b><small>audit.export</small>',
        status(bindings.some(b => b.template === 'superadmin' || b.permissions?.includes('audit.export')), '允許匯出', '未授權')) + pages().map(k => {
        const granting = bindings.filter(b => permitted(b.template, k, false));
        const editors = granting.filter(b => permitted(b.template, k, true));
        return row('<b>' + esc(labels[k]) + '</b><small>' + esc((editors.length ? editors : granting).map(b => b.template).filter((v,i,a)=>a.indexOf(v)===i).join('、') || '無適用角色') + '</small>',
          status(granting.length, editors.length ? '可管理' : '可檢視', '無權限'));
      }).join('') + '</section>';
  }
  function matrix() {
    const cell = (k, template) => !permitted(template, k, false) ? '—' : permitted(template, k, true) ? '管理' : '檢視';
    return '<style>.access-matrix th,.access-matrix td{padding:10px 8px;border-bottom:1px solid #e1e8e9}.access-matrix thead{background:#eff4f4}.access-matrix tbody tr:hover{background:#f6f9f9}.access-matrix td{font-size:.88rem}.access-matrix th[scope=row]{white-space:nowrap}</style><section class="panel">' + row('<h2>六種角色的基礎權限</h2><small>Workspace 角色僅於指派的團隊內生效。管理包含該功能授予的異動操作。superadmin 可匯出稽核。audit 預設僅檢視，可依指派範圍額外授予 audit.export。</small>') +
      '<div style="overflow:auto" tabindex="0" aria-label="可橫向捲動的角色權限表"><table class="access-matrix" style="border-collapse:collapse;width:100%;min-width:750px;text-align:left"><thead><tr><th scope="col">功能</th>' +
      roleNames.map(r => '<th scope="col">' + esc(r) + '</th>').join('') + '</tr></thead><tbody>' +
      pages().map(k => '<tr><th scope="row">' + esc(labels[k]) + '</th>' +
        roleNames.map(r => '<td>' + cell(k, r) + '</td>').join('') + '</tr>').join('') + '</tbody></table></div></section>';
  }
  function endSessions(id) {
    if (role !== 'superadmin' || !state.sessions[id]) return;
    openForm('撤銷操作者現有會話', '<p>' + esc(titleOf(id)) + ' 需要重新登入。</p>' + input('撤銷理由', 'reason', ''), '撤銷會話', data => {
      const reason = data.get('reason').trim();
      if (role !== 'superadmin' || !reason) return '請確認權限並填寫理由。';
      state.sessions[id] = 0;
      commit('撤銷操作者會話', '*', titleOf(id) + ' ／ 理由：' + reason);
    });
  }
  function sessions() {
    return '<section class="panel">' + row('<h2>登入來源</h2>') +
      row('<strong>企業 OIDC</strong><p>現行 Gateway 使用 Authorization Code 與 PKCE，依已驗證的 issuer 與 subject 識別操作者。IdP 的 groups 映射至角色與作用範圍。</p>') +
      row('<strong>LDAP 目錄</strong><p>規劃由企業 IdP 同步 LDAP 群組，再透過 OIDC 傳入 Corgi。此頁使用本機示範群組。</p>') +
      row('<strong>緊急登入</strong><p>現行具名緊急登入需填寫理由，會話效期一小時，操作者與憑證識別碼會寫入稽核。</p>') +
      '</section><section class="panel">' + row('<h2>操作者會話</h2><small>示範登入狀態</small>') +
      people.map(person => row('<b>' + esc(person.name) + '</b><small>' + (state.sessions[person.id] ? '有效會話' : '已撤銷') + '</small>',
        role === 'superadmin' && state.sessions[person.id] ? button('撤銷會話', "endSessions('" + person.id + "')") : '')).join('') + '</section>';
  }
  function view() {
    return '<h1>身分與存取權</h1><p class="muted">管理操作者、企業群組與 Workspace 角色。所有指派及會話異動皆記入稽核。</p>' +
      '<div class="tabs" style="flex-wrap:wrap;margin:20px 0">' + tabs.map((label, i) =>
        action(label, 'projectAccess.selectTab(' + i + ')', tab === label ? 'on' : '')).join('') + '</div>' +
      [assignments, effective, matrix, sessions][tabs.indexOf(tab)]();
  }
  return { view, editor, revoke, endSessions, experience,
    selectTab(index) { tab = tabs[index]; render(); },
    pickPerson(id) { personId = id; render(); },
    pickWorkspace(id) { workspaceId = id; render(); }
  };
})();
identityView = projectAccess.view;
const accessBaseCanEdit = canEdit;
canEdit = function (key) {
  return key === 'identity' ? role === 'superadmin' : accessBaseCanEdit(key);
};

const accessBaseLogChange = logChange;
logChange = function (...args) {
  accessBaseLogChange(...args);
  if (accessPreview && db.audit[0]) db.audit[0].actor = accessPreview.name + ' · ' + role;
};
