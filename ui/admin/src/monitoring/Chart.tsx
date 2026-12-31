import { useState, type PointerEvent } from 'react';
import { scope } from '../i18n';

const t = scope('monitoring');

type Values = (number | null)[];
const width = 300;
/** 上方留白，最大值不會貼齊邊框。 */
const top = 8;
const bottom = 62;

export const position = (index: number, count: number) => (count === 1 ? width / 2 : 2 + (index * (width - 4)) / (count - 1));
/** 指標所在比例（0–1）對應的時間桶。 */
export const nearest = (ratio: number, count: number) => Math.round(Math.min(1, Math.max(0, ratio)) * (count - 1));

function Line({ values, max, prior }: { values: Values; max: number; prior?: boolean }) {
  const x = (i: number) => position(i, values.length);
  const y = (v: number) => bottom - (v * (bottom - top)) / (max || 1);
  const path = values.map((v, i) => (v == null ? '' : (values[i - 1] == null ? 'M' : 'L') + x(i) + ',' + y(v))).join(' ');
  return (
    <g stroke={prior ? 'var(--ink-soft)' : 'var(--action)'} strokeWidth="2" fill="none">
      <path d={path} strokeDasharray={prior ? '5 4' : undefined} vectorEffect="non-scaling-stroke" />
      {values.map((v, i) =>
        v != null && values[i - 1] == null && values[i + 1] == null ? <circle key={i} cx={x(i)} cy={y(v)} r={1} /> : null,
      )}
    </g>
  );
}

type Props = {
  name: string;
  values: Values;
  prior?: Values;
  max: number;
  /** 各時間桶的起點，與 values 對齊。 */
  times: string[];
  format: (value?: number | null) => string;
};
/** 單一系列的小圖。指向圖面可讀該時段數值，鍵盤與讀屏使用下方資料表。 */
export function Chart({ name, values, prior, max, times, format }: Props) {
  const [at, point] = useState<number>();
  const count = values.length;
  function track(event: PointerEvent<SVGSVGElement>) {
    const box = event.currentTarget.getBoundingClientRect();
    point(nearest((event.clientX - box.left) / box.width, count));
  }
  return (
    <div>
      <span>
        {at == null ? t('latestValue', { name, value: format(values.at(-1)) }) : `${times[at]} · ${format(values[at])}`}
        {at != null && prior && <small> {t('previousValue', { value: format(prior[at]) })}</small>}
      </span>
      <svg
        viewBox={`0 0 ${width} 64`}
        preserveAspectRatio="none"
        aria-hidden="true"
        onPointerMove={track}
        onPointerDown={track}
        onPointerLeave={() => point(undefined)}
      >
        {at != null && (
          <line x1={position(at, count)} x2={position(at, count)} y1="0" y2="64" stroke="var(--control)" vectorEffect="non-scaling-stroke" />
        )}
        {prior && <Line values={prior} max={max} prior />}
        <Line values={values} max={max} />
      </svg>
    </div>
  );
}
