import { Button } from '@agent-gateway/ui';
import { isIdentifier, TextAreaField, TextField } from '../components';
import type { PublicationBinding, PublicationContract, PublicationSettings, PublicationTarget } from '../workbench/workbench-api';

type BindingInput = { alias: string; tool_name: string; contract: string };
export type ContractInputs = Record<string, Partial<BindingInput>>;

const pretty = (value: unknown) => JSON.stringify(value, null, 2);
const targetKey = (target: PublicationTarget) => `${target.type}:${target.id}`;

export function initialContracts(settings: PublicationSettings): ContractInputs {
  return Object.fromEntries([
    ...Object.entries(settings.agents).map(([id, pin]) => [`member:${id}`, { contract: pretty(pin.contract) }]),
    ...(settings.aliases ?? []).map(binding => [targetKey(binding.target), {
      alias: binding.alias, tool_name: binding.tool_name, contract: pretty(binding.contract),
    }]),
  ]);
}

function positive(value: number) {
  return Number.isSafeInteger(value) && value > 0;
}

function parseContract(text?: string): PublicationContract | string {
  if (!text?.trim()) return '請填寫契約。';
  let value: PublicationContract;
  try { value = JSON.parse(text); } catch { return '請檢查契約的 JSON 格式。'; }
  if (![value?.contract_id, value?.semantics?.capability, value?.side_effects, value?.idempotency]
    .every(item => typeof item === 'string' && isIdentifier(item)))
    return '請檢查契約 ID、semantics.capability、副作用與冪等代碼。';
  if (!positive(value.version) || !positive(value.timeout_seconds) || value.timeout_seconds > 2147483647)
    return '版本與逾時秒數須為正整數，逾時不得超過 2147483647 秒。';
  if (value.input_schema?.type !== 'object' || value.output_schema?.type !== 'object')
    return '輸入與輸出 Schema 的根型別須為 object。';
  const features = value.capabilities;
  if (!features || Object.keys(features).length !== 4 ||
      !(['streaming', 'multi_turn', 'input_required', 'cancel'] as const).every(key => typeof features[key] === 'boolean'))
    return '請用布林值指定串流、多輪、補件與取消能力。';
  if (!['metadata_only', 'persistent', 'timed'].includes(value.retention?.mode) ||
      (value.retention.mode === 'timed' && !positive(value.retention.seconds!)))
    return '保存模式請填 metadata_only、persistent 或 timed，限時保存須提供正整數 seconds。';
  return value;
}

export function configureContracts(settings: PublicationSettings, inputs: ContractInputs, formal: boolean) {
  const aliases: PublicationBinding[] = [];
  const agents = { ...settings.agents };
  for (const [id, pin] of Object.entries(agents)) {
    const { contract: previous, ...version } = pin;
    if (!formal) {
      agents[id] = version;
      continue;
    }
    const contract = parseContract(inputs[`member:${id}`]?.contract);
    if (typeof contract === 'string') return `Agent ${id} · ${contract}`;
    agents[id] = { ...version, contract };
  }
  if (!formal) return { ...settings, agents };
  const targets: PublicationTarget[] = [
    ...settings.direct_agent_ids.map(id => ({ type: 'agent' as const, id })),
    ...Object.keys(settings.groups).map(id => ({ type: 'group' as const, id })),
  ];
  for (const target of targets) {
    const key = targetKey(target);
    const { alias = '', tool_name = '', contract: text } = inputs[key] ?? {};
    if (!/^[a-z0-9][a-z0-9_-]{0,127}$/.test(alias) || !/^[a-zA-Z0-9_.-]{1,128}$/.test(tool_name))
      return `${key} · 請檢查發布別名與工具名稱。`;
    if (aliases.some(item => item.alias === alias || item.tool_name === tool_name))
      return `${key} · 發布別名或工具名稱重複。`;
    const first = target.type === 'agent' ? target.id : settings.groups[target.id].agent_ids[0];
    const contract = text?.trim() ? parseContract(text) : agents[first]?.contract;
    if (!contract || typeof contract === 'string') return `${key} · ${contract || '請先加入成員。'}`;
    aliases.push({ target, alias, tool_name, contract });
  }
  return { ...settings, agents, aliases };
}

export function ContractFields({ name, inputs, update, capability, target, remote }: {
  name: string; inputs: ContractInputs; update: (inputs: ContractInputs) => void;
  capability?: string; target?: PublicationTarget; remote?: boolean;
}) {
  const key = target ? targetKey(target) : `member:${name}`;
  const input = inputs[key] ?? {};
  const change = (patch: Partial<BindingInput>) => update({ ...inputs, [key]: { ...input, ...patch } });
  const text = input.contract ?? '';
  const result = text.trim() && parseContract(text);
  return <div className="ag-stack">
    {target && <div className="admin-filter-bar">
      <TextField label="發布別名" required maxLength={128} autoCapitalize="none" spellCheck={false}
        value={input.alias ?? ''} onChange={event => change({ alias: event.target.value })} />
      <TextField label="MCP 工具名稱" required maxLength={128} autoCapitalize="none" spellCheck={false}
        value={input.tool_name ?? ''} onChange={event => change({ tool_name: event.target.value })} />
    </div>}
    <TextAreaField label={target ? '對外契約（JSON）' : '成員契約（JSON）'} required={!target}
      hint={target ? (target.type === 'agent' ? '留白沿用此 Agent 的契約。' : '留白沿用第一位成員的契約，所有成員都須能履行。')
        : remote ? '貼上此遠端版本已核准的完整契約。' : `能力代碼須符合公司版本${capability ? ' · ' + capability : ''}。`}
      rows={text ? 10 : 3} spellCheck={false} autoCapitalize="none" value={text}
      onChange={event => change({ contract: event.target.value })} />
    {result && typeof result === 'string' && <p role="alert">{result}</p>}
    {!target && !remote && !text && <div><Button compact onClick={() => change({ contract: pretty({
      contract_id: '', version: 1, input_schema: { type: 'object' }, output_schema: { type: 'object' },
      semantics: { capability: capability ?? '' },
      capabilities: { streaming: false, multi_turn: false, input_required: false, cancel: false },
      side_effects: 'none', idempotency: 'required', timeout_seconds: 30, retention: { mode: 'metadata_only' },
    }) })}>插入契約範本</Button></div>}
  </div>;
}
