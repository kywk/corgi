import type { Message, Pack } from './dogstack-i18n';
import manifest from '../../locales/manifest.json';

type Entries = Record<string, Message>;

// 預設語言打包進主程式，載入其他語言失敗時仍有文字可用。其他語言各自成一個檔案，選用時才下載。
const bundled = import.meta.glob<Entries>('../../locales/zh-TW/*.json', { eager: true, import: 'default' });
export const files: Record<string, () => Promise<Entries>> = import.meta.glob<Entries>(
  ['../../locales/*/*.json', '!../../locales/zh-TW/*.json'],
  { import: 'default' },
);

const namespace = (path: string) => path.slice(path.lastIndexOf('/') + 1, -'.json'.length);

export const initial = {
  tag: manifest.default,
  pack: Object.fromEntries(Object.entries(bundled).map(([path, entries]) => [namespace(path), entries])) as Pack,
};

export async function load(tag: string): Promise<Pack> {
  const own = Object.entries(files).filter(([path]) => path.includes(`/locales/${tag}/`));
  return Object.fromEntries(await Promise.all(own.map(async ([path, read]) => [namespace(path), await read()])));
}
