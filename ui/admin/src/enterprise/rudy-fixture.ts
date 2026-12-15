import { AdminError } from '../api';
import type { AdminScope, AdminSession } from '../api';
import type { RudyChatRequest, RudyChatState, RudyChatTurn } from '../rudy/rudy-chat-api';
import { rudyScopeAllowed } from '../rudy/rudy-context';
import type { RudyConversationDetail, RudyEvidenceRef } from '../rudy/rudy-history-api';

function guide(question: string, page?: string) {
  if (/模型|provider|gateway/i.test(question)) return '先確認 Provider 已啟用並授權給目前的 Workspace，再到 Project 的「政策與設定」核對允許使用的模型。';
  if (/任務|失敗|排錯|錯誤|卡住/.test(question)) return '到「Agent 任務」篩選狀態，點選任務 ID 查看最近一次嘗試的原因碼，再核對模型與派工上限。';
  if (/成本|預算|費用|用量/.test(question)) return '開啟「成本與預算」，先核對查詢期間與幣別，再查看模型用量和待對帳金額。';
  if (/權限|角色/.test(question)) return '到「身分與存取權」核對角色指派的 Workspace 與 Project。若沒有管理權限，請洽平台管理者。';
  if (/workspace|工作區|工作空間/i.test(question)) return '在「Projects」選擇「新增 Workspace」，填入唯一的 ID 和名稱。建立後，就能在該 Workspace 新增 Project。';
  if (/專案|project|key/i.test(question) || page === 'projects') return '選擇 Workspace，再開啟要管理的 Project。可在Workspace 的「API Key」管理金鑰，在「政策與設定」調整派工上限。';
  return '目前使用本機示範資料。你可以試著問「如何排查失敗任務？」或「在哪裡查看成本？」。';
}

// One store per preview identity. No messages leave this tab.
export function createRudyFixture() {
  const conversations = new Map<string, RudyConversationDetail>();
  const evidence = new Map<string, RudyEvidenceRef>();
  const latest = new Map<string, RudyChatTurn>();
  const key = (scope: AdminScope, id?: string) => JSON.stringify([scope.workspace_id, scope.project_id, id]);
  return (session: AdminSession, url: URL, options: RequestInit) => {
    const history = url.pathname.match(/^\/workspaces\/([^/]+)\/rudy\/conversations(?:\/([^/]+)(\/evidence)?)?$/);
    const ask = url.pathname === '/rudy/chat/turns' && options.method === 'POST';
    const body: RudyChatRequest | undefined = ask ? JSON.parse(String(options.body)) : undefined;
    const scope: AdminScope = body?.scope ?? {
      workspace_id: history ? decodeURIComponent(history[1]) : url.searchParams.get('workspace_id') || undefined,
      project_id: url.searchParams.get('project_id') || undefined,
    };
    if (scope.project_id && !scope.workspace_id || !rudyScopeAllowed(session, scope)) throw new AdminError(403, 'forbidden');
    const id = body?.conversation_id ?? history?.[2] ?? (url.searchParams.get('conversation_id') || undefined);
    const conversation = id ? conversations.get(id) : undefined;
    if (id && (!conversation || key(conversation) !== key(scope))) throw new AdminError(404, 'rudy_conversation_unavailable');
    const now = new Date().toISOString();
    if (history && scope.workspace_id) {
      if (conversation && id) {
        if (history[3]) {
          if (!evidence.has(id)) throw new AdminError(404, 'not_found');
          return { evidence: evidence.get(id), checked: [], results: [], pending: ['本機預覽未連線至 Gateway。'] };
        }
        if (options.method === 'DELETE') {
          conversations.delete(id);
          evidence.delete(id);
          latest.delete(key(scope, id));
          return;
        }
        return conversation;
      }
      if (options.method === 'POST') {
        const ref: RudyEvidenceRef | undefined = JSON.parse(String(options.body)).evidence;
        const conversation_id = crypto.randomUUID();
        const item = { ...scope, workspace_id: scope.workspace_id, conversation_id, has_evidence: Boolean(ref),
          created_at: now, updated_at: now, exchanges: [] };
        conversations.set(conversation_id, item);
        if (ref) evidence.set(conversation_id, ref);
        return item;
      }
      return { conversations: [...conversations.values()].filter(item => key(item) === key(scope))
        .sort((a, b) => b.updated_at.localeCompare(a.updated_at)) };
    }
    if (body) {
      const answer = '模擬回覆｜' + guide(body.question, body.context.page);
      const work_id = crypto.randomUUID();
      const turn: RudyChatTurn = {
        work_id, scope, conversation_id: id, settings_version: 1, status: 'answered', question: body.question, answer,
        references: { page: body.context.page }, attempts: [], started_at: now, finished_at: now,
        usage: { pool: 'platform_support', status: 'not_sent', input_tokens: null, output_tokens: null, accounted_tokens: 0, hard_limit_tokens: 0 },
      };
      if (conversation) {
        conversation.updated_at = now;
        conversation.exchanges.push({ work_id, question: body.question, answer, created_at: now });
      }
      latest.set(key(scope, id), turn);
      return turn;
    }
    if (url.pathname === '/rudy/chat') return {
      scope, can_ask: true, max_question_bytes: 4096, latest_turn: latest.get(key(scope, id)),
      quota: { pool: 'platform_support', remaining_tokens: 0, limit_tokens: 0, resets_at: now },
      plan: { hard_limit_tokens: 0, input_limit_tokens: 0, output_limit_tokens: 0, estimated_input_tokens: 0 },
    } satisfies RudyChatState;
    throw new AdminError(404, 'not_found');
  };
}
