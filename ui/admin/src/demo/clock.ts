const now = Date.now();
/** 以載入 Demo 的時間為準，讓合成資料看起來一直是最近發生的。 */
export const iso = (offsetMs: number) => new Date(now + offsetMs).toISOString();
