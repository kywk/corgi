import type { Query } from './types';
export const presets = {
  recent: '近 24 小時',
  today: '今天',
  yesterday: '昨天',
  week: '本週',
  seven: '近 7 天',
  month: '近 30 天',
  custom: '自訂期間',
};
const day = 86400000;
const iso = (time: number) => new Date(time).toISOString();
// 用 UTC 的欄位存放工作區牆鐘時間，再依目標日期的時差轉回實際時間。
export function range(values: Query, zone: string, now: number): Query {
  if (!values.period || !Object.hasOwn(presets, values.period) || values.period === 'recent') {
    return { from: iso(now - day), before: iso(now), previousFrom: iso(now - 2 * day), previousBefore: iso(now - day) };
  }
  const fmt = new Intl.DateTimeFormat('sv-SE', { timeZone: zone, dateStyle: 'short', timeStyle: 'medium' });
  const wall = (time: number) => Date.parse(fmt.format(time).replace(' ', 'T') + 'Z');
  const instant = (t: number) => {
    let guess = t;
    for (let i = 0; i < 3; i++) guess += t - wall(guess);
    return guess;
  };
  const end = wall(now),
    today = Math.floor(end / day) * day;
  let from: number,
    before = end,
    offset: number;
  switch (values.period) {
    case 'today':
      from = today;
      offset = day;
      break;
    case 'yesterday':
      from = today - day;
      before = today;
      offset = day;
      break;
    case 'week':
      from = today - ((new Date(today).getUTCDay() + 6) % 7) * day;
      offset = 7 * day;
      break;
    case 'seven':
    case 'month':
      offset = (values.period === 'seven' ? 7 : 30) * day;
      from = end - offset;
      break;
    case 'custom':
      from = Date.parse(values.start + 'T00:00:00Z');
      before = Date.parse(values.end + 'T00:00:00Z') + day;
      if (!(before > from)) return {};
      offset = before - from;
      break;
    default:
      return {};
  }
  return {
    from: iso(instant(from)),
    before: iso(instant(before)),
    previousFrom: iso(instant(from - offset)),
    previousBefore: iso(instant(before - offset)),
  };
}
