import { createContext, useContext } from 'react';
import type { Role } from './pages';

export interface DemoIdentity {
  id: string;
  label: string;
  role: Extract<Role, 'superadmin' | 'workspace admin' | 'audit' | 'member'>;
  description?: string;
}

/** Gateway 在執行時提供的部署設定，同一份建置可用於不同環境。 */
export interface Deployment {
  publicUrl: string;
  tokenLogin: boolean;
  accountLogin: boolean;
  demoIdentities?: readonly DemoIdentity[];
}
/** 讀不到設定時兩種登入都顯示，實際能否登入由 Gateway 決定。 */
export const unknownDeployment: Deployment = { publicUrl: '', tokenLogin: true, accountLogin: true };

export async function loadDeployment(): Promise<Deployment> {
  try {
    const response = await fetch('./config.json', { cache: 'no-store' });
    if (!response.ok) return unknownDeployment;
    const raw = (await response.json()) as Partial<Deployment>;
    return {
      publicUrl: typeof raw.publicUrl === 'string' ? raw.publicUrl : '',
      tokenLogin: raw.tokenLogin !== false,
      accountLogin: raw.accountLogin !== false,
      ...(import.meta.env.VITE_DEMO_MODE === '1' && Array.isArray(raw.demoIdentities)
        ? { demoIdentities: raw.demoIdentities }
        : {}),
    };
  } catch {
    return unknownDeployment;
  }
}

export const DeploymentContext = createContext(unknownDeployment);

/** 用戶端與 Agent 連到 Gateway 的網址，沒有設定時使用瀏覽器目前的來源。 */
export function useGatewayUrl(): string {
  const { publicUrl } = useContext(DeploymentContext);
  const origin = typeof location === 'undefined' ? 'https://gateway.example' : location.origin;
  return (publicUrl || origin).replace(/\/+$/, '');
}
