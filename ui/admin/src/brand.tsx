export function CorgiMark() {
  return <img className="corgi-mark" src={`${import.meta.env.BASE_URL}brand/mark.svg`} width={38} height={38} alt="" />;
}

const panelPaths = {
  'panel-close': 'M3 5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2ZM9 3v18m6-12-3 3 3 3',
  'panel-open': 'M3 5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2ZM9 3v18m4-12 3 3-3 3',
};

export function SidebarIcon({ expanded }: { expanded: boolean }) {
  return (
    <svg aria-hidden="true" width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor"
      strokeWidth="1.8" strokeLinejoin="round" strokeLinecap="round">
      <path d={panelPaths[expanded ? 'panel-close' : 'panel-open']} />
    </svg>
  );
}

const keyPath = 'M14 4a5 5 0 1 1-2 9l-7 7H2v-3l8-8a5 5 0 0 1 4-5z M16 7h.01';
const paths = {
  members: 'M13 8a4 4 0 1 1-8 0 4 4 0 1 1 8 0M2 20q0-6 7-6t7 6M16 4q6 4 0 8M18 15q4 1 4 5',
  home: 'M3 10 12 3l9 7v11h-6v-7H9v7H3z',
  menu: 'M3 6h18M3 12h18M3 18h18',
  more: 'M5 12h.1M12 12h.1M19 12h.1',
  settings: 'M3 7h9m6 0h3M3 17h3m6 0h9M18 7a3 3 0 1 1-6 0 3 3 0 1 1 6 0M12 17a3 3 0 1 1-6 0 3 3 0 1 1 6 0',
  user: 'M16 7a4 4 0 1 1-8 0 4 4 0 1 1 8 0M4 21q0-7 8-7t8 7',
  arrow: 'M4 12h16m-6-6 6 6-6 6',
  search: 'M17 10a7 7 0 1 1-14 0 7 7 0 1 1 14 0M15 15l6 6',
  logout: 'M10 3H4v18h6M9 12h12m-5-5 5 5-5 5',
  close: 'M6 6l12 12M18 6 6 18',
  key: keyPath,
  'api-keys': keyPath,
  model: 'm12 2 9 5v10l-9 5-9-5V7z M3 7l9 5 9-5 M12 12v10',
  lock: 'M6 10h12v10H6z M9 10V7a3 3 0 0 1 6 0v3 M12 14v2',
  overview: 'M3 3h8v8H3z M15 3h6v8h-6z M3 15h8v6H3z M15 15h6v6h-6z',
  projects: 'M3 7h6l2 2h10v10H3z M3 7V5h7l2 2h8v2',
  workbench: 'M3 5h18v14H3z M3 10h18 M9 10v9',
  access: 'M12 3l7 3v5c0 4-3 7-7 10-4-3-7-6-7-10V6z M9 12l2 2 4-4',
  'company-agents': 'M4 4h7v7H4z M15 5h5 M15 10h5 M4 15h7v5H4z M15 15h5 M15 20h5',
  'agent-resources': 'M4 4h4v16H4z M10 4h4v16h-4z M16 5l4-1 3 15-4 1z',
  'release-inbox': 'M3 14l3-9h12l3 9v5H3z M3 14h6l1 2h4l1-2h6',
  nodes: 'M9 3h6v6H9z M3 15h6v6H3z M15 15h6v6h-6z M12 9v3 M6 15v-3h12v3',
  tasks: 'M2 12h5l3-8 4 16 3-8h5',
  audit: 'M5 3h14v18H5z M9 8h6 M9 12h6 M9 16h4',
  costs: 'M21 12a9 9 0 1 1-18 0 9 9 0 1 1 18 0 M15 9q-1-2-3-2-3 0-3 2.5t3 2.5 3 2.5-3 2.5q-2 0-3-2 M12 5v14',
  usage: 'M3 20h18 M6 17v-5 M12 17V8 M18 17V4',
  history: 'M3 12a9 9 0 1 0 3-6.7L3 8 M3 3v5h5 M12 7v5l3 2',
  budget: 'M3 6h15v3 M3 6v13h18V9H3 M16 14h2',
  'event-subscriptions': 'M3 10h4l3-5 4 14 3-5h4',
};

export type NavIconName = keyof typeof paths;

export function NavIcon({ name }: { name: NavIconName }) {
  return <svg width="20" height="20" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" strokeWidth="1.65" strokeLinecap="round" strokeLinejoin="round"><path d={paths[name]} /></svg>;
}
