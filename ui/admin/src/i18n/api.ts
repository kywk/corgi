import { common, commonEn } from './common';
import { translator, type English } from './locale';

/** 管理 API 的錯誤與登入訊息。 */
const zh = {
  ...common,
  paramRequired: '請填寫 {name}',
  'status.400': '資料未通過檢查，請核對欄位後再試一次。',
  'status.401': '登入已失效，請重新登入。',
  'status.403': '你的角色沒有這項權限。請聯絡工作區管理員。',
  'status.404': '找不到這筆資料，可能已刪除或不在目前範圍。',
  'status.409': '資料已被更新。請重新整理，確認內容後再試一次。',
  'status.422': '資料未通過檢查，請核對欄位後再試一次。',
  'status.429': '請求太頻繁，請稍候再試。',
  'status.502': '管理服務暫時無法使用，請稍後再試。',
  'status.503': '管理服務暫時無法使用，請稍後再試。',
  'status.504': '管理服務沒有及時回應，請稍後再試。',
  serverError: '管理服務發生錯誤，請稍後再試。',
  withStatus: '{text}{detail}（HTTP {status}）',
  offline: '無法連線至管理服務，請檢查網路後再試一次。',
  'login.invalid': '帳號、密碼或管理權杖不正確，請再確認一次。',
  'login.tooMany': '登入失敗次數過多，請稍後再試。',
  'login.disabled': '這個環境尚未啟用此登入方式，請改用其他方式。',
  invalidId: '無效的識別碼',
  aborted: '請求已取消',
  requestFailed: '管理服務請求失敗',
  badResponse: '管理服務回應格式錯誤',
};

const en: English<typeof zh> = {
  ...commonEn,
  paramRequired: 'Enter {name}',
  'status.400': 'Check the fields and try again.',
  'status.401': 'Your session has expired. Sign in again.',
  'status.403': 'Your role does not have this permission. Contact your workspace admin.',
  'status.404': 'Item not found. It may have been deleted or may be outside the current scope.',
  'status.409': 'This item has changed. Refresh, review the content, and try again.',
  'status.422': 'Check the fields and try again.',
  'status.429': 'Too many requests. Try again shortly.',
  'status.502': 'The admin service is unavailable. Try again later.',
  'status.503': 'The admin service is unavailable. Try again later.',
  'status.504': 'The admin service did not respond in time. Try again later.',
  serverError: 'The admin service ran into an error. Try again later.',
  withStatus: '{text}{detail} (HTTP {status})',
  offline: 'Cannot reach the admin service. Check your network and try again.',
  'login.invalid': 'Incorrect account, password, or admin token. Check and try again.',
  'login.tooMany': 'Too many failed sign-ins. Try again later.',
  'login.disabled': 'This sign-in method is not enabled here. Use another method.',
  invalidId: 'Invalid ID',
  aborted: 'Request canceled',
  requestFailed: 'Admin service request failed',
  badResponse: 'The admin service returned an invalid response',
};

export const t = translator(zh, en);
