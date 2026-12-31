import { useId, useRef, useState, type RefObject } from 'react';
import { Modal } from './components/Modal';
import type { NavigationPage as Page } from './pages';
import { navigate, pageLink, type Route } from './router';
import { scope } from './i18n';

const t = scope('shell');

interface Entry {
  id: string;
  title: string;
  detail: string;
  search: string;
  go: () => void;
}
const limit = 12;

type Project = { id: string; name: string };

function entriesFor(pages: Page[], route: Route, projects: Project[]): Entry[] {
  return [
    ...pages.map((page) => ({
      id: page.slug,
      title: page.title,
      detail: t('palette.page'),
      search: `${page.title} ${page.slug} ${page.keywords ?? ''}`,
      go: () => (location.hash = pageLink(page.slug, route)),
    })),
    ...projects.map((project) => ({
      id: project.id,
      title: project.name,
      detail: t('palette.switch'),
      search: `${project.name} ${project.id}`,
      go: () => navigate({ projectId: project.id, item: '', query: '', filter: '' }),
    })),
  ];
}

function search(entries: Entry[], query: string) {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  return entries.filter((entry) => words.every((word) => entry.search.toLowerCase().includes(word))).slice(0, limit);
}

function Results({
  list,
  base,
  matches,
  current,
  onActive,
  onChoose,
}: {
  list: RefObject<HTMLUListElement | null>;
  base: string;
  matches: Entry[];
  current: number;
  onActive: (index: number) => void;
  onChoose: (entry: Entry) => void;
}) {
  return (
    <ul ref={list} role="listbox" id={`${base}-list`} aria-label={t('palette.results')}>
      {matches.map((entry, i) => (
        <li
          key={entry.id}
          id={`${base}-${i}`}
          role="option"
          aria-selected={i === current}
          onPointerMove={() => onActive(i)}
          onClick={() => onChoose(entry)}
        >
          <span>{entry.title}</span>
          <small>{entry.detail}</small>
        </li>
      ))}
    </ul>
  );
}

export default function Palette({
  pages,
  route,
  projects,
  onClose,
}: {
  pages: Page[];
  route: Route;
  projects: Project[];
  onClose: () => void;
}) {
  const [query, setQuery] = useState('');
  const [active, setActive] = useState(0);
  const list = useRef<HTMLUListElement>(null);
  const base = useId();
  const matches = search(entriesFor(pages, route, projects), query);
  const current = Math.min(active, matches.length - 1);

  function choose(entry?: Entry) {
    if (!entry) return;
    onClose();
    entry.go();
  }
  function onKeyDown(event: React.KeyboardEvent) {
    // 注音等輸入法選字時的 Enter 與方向鍵屬於輸入法。
    if (event.nativeEvent.isComposing) return;
    const step = { ArrowDown: 1, ArrowUp: -1 }[event.key];
    if (step && matches.length) {
      event.preventDefault();
      const next = (current + step + matches.length) % matches.length;
      setActive(next);
      list.current?.children[next]?.scrollIntoView({ block: 'nearest' });
    } else if (event.key === 'Enter') {
      event.preventDefault();
      choose(matches[current]);
    }
  }

  return (
    <Modal title={t('palette.title')} onDismiss={onClose}>
      <div className="palette">
        <input
          type="search"
          role="combobox"
          aria-label={t('palette.label')}
          aria-expanded="true"
          aria-controls={`${base}-list`}
          aria-activedescendant={matches[current] && `${base}-${current}`}
          placeholder={t('palette.placeholder')}
          value={query}
          onChange={(e) => {
            setQuery(e.target.value);
            setActive(0);
          }}
          onKeyDown={onKeyDown}
        />
        <Results {...{ list, base, matches, current }} onActive={setActive} onChoose={choose} />
        {!matches.length && <p className="faint">{t('palette.empty', { query })}</p>}
      </div>
    </Modal>
  );
}
