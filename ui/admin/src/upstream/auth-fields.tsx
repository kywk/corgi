import { Labelled } from '../form-controls';
import { term } from '../format';
import type { UpstreamAuthConfig, UpstreamAuthType } from './helpers';
import { scope } from '../i18n';

const t = scope('upstream');

const authTypes: UpstreamAuthType[] = ['none', 'bearer', 'api_key_header', 'oauth2_client_credentials'];

export interface AuthValues {
  authType: UpstreamAuthType;
  headerName: string;
  tokenUrl: string;
  clientId: string;
  scopes: string;
}
export type AgentPath = { workspaceId: string; projectId: string };

export function authValues(authType: UpstreamAuthType = 'none', config: UpstreamAuthConfig = {}): AuthValues {
  return {
    authType,
    headerName: config.headerName ?? '',
    tokenUrl: config.tokenUrl ?? '',
    clientId: config.clientId ?? '',
    scopes: (config.scopes ?? []).join(', '),
  };
}

/** 只送出目前認證方式用得到的欄位。 */
export function authConfig({ authType, headerName, tokenUrl, clientId, scopes }: AuthValues): UpstreamAuthConfig {
  const text = (value: string) => value.trim() || undefined;
  if (authType === 'api_key_header') return { headerName: text(headerName) };
  if (authType !== 'oauth2_client_credentials') return {};
  const list = scopes.split(/[,\s]+/).filter(Boolean);
  return { tokenUrl: text(tokenUrl), clientId: text(clientId), scopes: list.length ? list : undefined };
}

export function AuthFields({ value, onChange }: { value: AuthValues; onChange: (value: AuthValues) => void }) {
  const set = (change: Partial<AuthValues>) => onChange({ ...value, ...change });
  return (
    <>
      <Labelled title={t('auth.type')} required>
        <select value={value.authType} onChange={(e) => set({ authType: e.target.value as UpstreamAuthType })}>
          {authTypes.map((key) => (
            <option key={key} value={key}>
              {key === 'none' ? t('auth.none') : term(key)}
            </option>
          ))}
        </select>
      </Labelled>
      {value.authType === 'api_key_header' && (
        <Labelled title={t('auth.header')} required>
          <input required value={value.headerName} placeholder="X-API-Key" onChange={(e) => set({ headerName: e.target.value })} />
        </Labelled>
      )}
      {value.authType === 'oauth2_client_credentials' && (
        <>
          <Labelled title={t('auth.tokenUrl')} required>
            <input
              type="url"
              required
              value={value.tokenUrl}
              placeholder="https://auth.example/oauth/token"
              onChange={(e) => set({ tokenUrl: e.target.value })}
            />
          </Labelled>
          <Labelled title="Client ID" required>
            <input required value={value.clientId} onChange={(e) => set({ clientId: e.target.value })} />
          </Labelled>
          <Labelled title={t('auth.scopes')} help={t('auth.scopes.help')}>
            <input value={value.scopes} onChange={(e) => set({ scopes: e.target.value })} />
          </Labelled>
        </>
      )}
    </>
  );
}
