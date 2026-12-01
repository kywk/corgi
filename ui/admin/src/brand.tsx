export function CorgiMark() {
  return <svg className="corgi-mark" viewBox="0 0 48 48" aria-hidden="true">
    <rect width="48" height="48" rx="12" fill="#E5AD68"/>
    <path d="M9 27 8 8q6 0 12 9 4-2 8 0 6-9 12-9l-1 19q0 11-15 15Q9 38 9 27Z" fill="#FFF4D9"/>
    <path d="m10 11 8 8-6 4Zm28 0-2 12-6-4Z" fill="#94592F"/>
    <path d="M11 24q4-8 10-6l3 8 3-8q6-2 10 6l-5 6-8 6-8-6Z" fill="#CE864A"/>
    <g fill="#193F35"><circle cx="16.5" cy="25" r="1.7"/><circle cx="31.5" cy="25" r="1.7"/><path d="M20 31q4-3 8 0l-4 4Z"/></g>
  </svg>;
}

const paths = {
  key: 'M14 4a5 5 0 1 1-2 9l-7 7H2v-3l8-8a5 5 0 0 1 4-5z M16 7h.01',
  model: 'm12 2 9 5v10l-9 5-9-5V7z M3 7l9 5 9-5 M12 12v10',
  lock: 'M6 10h12v10H6z M9 10V7a3 3 0 0 1 6 0v3 M12 14v2',
  shield: 'M12 3l7 3v5c0 4-3 7-7 10-4-3-7-6-7-10V6z M9 12l2 2 4-4',
  back: 'M19 12H5m7-7-7 7 7 7',
  overview: 'M3 3h8v8H3z M15 3h6v8h-6z M3 15h8v6H3z M15 15h6v6h-6z',
  projects: 'M3 7h6l2 2h10v10H3z M3 7V5h7l2 2h8v2',
  'company-agents': 'M4 4h7v7H4z M15 5h5 M15 10h5 M4 15h7v5H4z M15 15h5 M15 20h5',
  'agent-resources': 'M4 4h4v16H4z M10 4h4v16h-4z M16 5l4-1 3 15-4 1z',
  'release-inbox': 'M3 14l3-9h12l3 9v5H3z M3 14h6l1 2h4l1-2h6',
  nodes: 'M9 3h6v6H9z M3 15h6v6H3z M15 15h6v6h-6z M12 9v3 M6 15v-3h12v3',
  tasks: 'M2 12h5l3-8 4 16 3-8h5',
  workflows: 'M4 4h6v6H4z M14 14h6v6h-6z M7 10v7h7',
  audit: 'M5 3h14v18H5z M9 8h6 M9 12h6 M9 16h4',
  costs: 'M3 20h18 M6 17v-5 M12 17V8 M18 17V4',
};

export type NavIconName = keyof typeof paths;

export function NavIcon({ name }: { name: NavIconName }) {
  return <svg width="19" height="19" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" strokeWidth="1.65" strokeLinecap="round" strokeLinejoin="round"><path d={paths[name]} /></svg>;
}
