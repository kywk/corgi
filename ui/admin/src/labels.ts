import { scope } from './i18n';

const labels = scope('labels');

/** 欄位名稱的單一來源。沒有收錄的欄位顯示原名。 */
export const label = (name: string) => labels.find(name) ?? name;
