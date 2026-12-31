import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { message, type Client } from './api';
import { CorgiMark, NavIcon } from './brand';
import type { NavigationPage as Page } from './pages';
import { Preferences } from './preferences';
import { pageLink, type Route } from './router';
import { scope } from './i18n';

const t = scope('shell');

const preference = 'corgi.sidebar';
function readPreference() {
  try {
    return localStorage.getItem(preference);
  } catch {
    return null;
  }
}

function useMedia(query: string) {
  const [matches, setMatches] = useState(() => matchMedia(query).matches);
  useEffect(() => {
    const media = matchMedia(query);
    const update = () => setMatches(media.matches);
    media.addEventListener('change', update);
    update();
    return () => media.removeEventListener('change', update);
  }, [query]);
  return matches;
}

export function useNavigation() {
  const mobile = useMedia('(max-width: 960px)');
  const wide = useMedia('(min-width: 1280px)');
  const [mode, setMode] = useState(readPreference);
  const [drawer, setDrawer] = useState(false);
  const compact = !mobile && (mode ? mode === 'compact' : !wide);
  useEffect(() => setDrawer(false), [mobile]);

  function toggle() {
    if (mobile) return setDrawer(!drawer);
    const next = compact ? 'expanded' : 'compact';
    setMode(next);
    try {
      localStorage.setItem(preference, next);
    } catch {
      // 禁用儲存時保留本次頁面的選擇。
    }
  }
  return { mobile, compact, expanded: mobile ? drawer : !compact, toggle, close: () => setDrawer(false) };
}

export type Navigation = ReturnType<typeof useNavigation>;
type Props = {
  navigation: Navigation;
  pages: Page[];
  page?: Page;
  route: Route;
  actor: string;
  client: Client;
  logout: () => void;
};

function useLogout({ client, logout }: Pick<Props, 'client' | 'logout'>) {
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<unknown>();
  async function leave() {
    if (pending) return;
    setPending(true);
    setError(undefined);
    try {
      await client.call('logoutAdminSession', {});
      logout();
    } catch (err) {
      setPending(false);
      setError(err);
    }
  }
  return { pending, error, leave };
}

type AccountProps = { actor: string; signOut: ReturnType<typeof useLogout> };

function Account({ actor, signOut: { pending, error, leave } }: AccountProps) {
  return (
    <>
      <small>{t('personal')}</small>
      <div className="identity"><NavIcon name="user" />{actor}</div>
      {error !== undefined && <p role="alert" className="alert">{message(error)}</p>}
      <button type="button" className="danger" aria-disabled={pending} onClick={leave}>
        <NavIcon name="logout" />{pending ? t('signingOut') : t('signOut')}
      </button>
    </>
  );
}

type MoreProps = Pick<Props, 'pages' | 'route' | 'navigation'> & AccountProps;

function More({ pages, route, navigation, actor, signOut }: MoreProps) {
  const [open, setOpen] = useState(false);
  const root = useRef<HTMLDivElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  function dismiss() {
    setOpen(false);
    trigger.current?.focus();
  }
  useEffect(() => {
    if (!open) return;
    const outside = (event: PointerEvent) => {
      if (!root.current?.contains(event.target as Node)) dismiss();
    };
    document.addEventListener('pointerdown', outside);
    return () => document.removeEventListener('pointerdown', outside);
  }, [open]);

  return (
    <div className="more" ref={root} onBlur={(event) => {
      if (event.relatedTarget && !event.currentTarget.contains(event.relatedTarget)) setOpen(false);
    }} onKeyDown={(event) => {
      if (open && event.key === 'Escape') {
        event.preventDefault();
        dismiss();
      }
    }}>
      <button ref={trigger} type="button" aria-expanded={open} aria-label={t('more')} onClick={() => { trigger.current?.focus(); setOpen(!open); }}>
        <NavIcon name="more" /><span>{t('more')}</span>
      </button>
      {open && (
        <div className="utilities">
          <Shortcuts pages={pages} route={route} onSelect={() => { dismiss(); navigation.close(); }} />
          <section><Preferences /></section>
          <Account actor={actor} signOut={signOut} />
        </div>
      )}
    </div>
  );
}

const groups = [
  { get title() { return t('workspace'); }, slugs: ['workspaces', 'projects'] },
  { get title() { return t('manage'); }, slugs: ['members', 'users', 'audit'] },
];

function Shortcuts({ pages, route, onSelect }: Pick<Props, 'pages' | 'route'> & { onSelect: () => void }) {
  return groups.map(({ title, slugs }) => {
    const links = pages.filter((item) => slugs.includes(item.slug));
    if (!links.length) return null;
    return (
      <section key={title}>
        <small>{title}</small>
        {links.map((item) => (
          <a key={item.slug} href={pageLink(item.slug, route)} onClick={onSelect}>
            <NavIcon name={item.icon} />{item.title}
          </a>
        ))}
      </section>
    );
  });
}

function Links({ route, page, pages, navigation }: Props) {
  const nav = useRef<HTMLElement>(null);
  const current = page?.slug ?? '';
  // 導覽比視窗長時，直接開啟的頁面可能不在可視範圍內。
  useLayoutEffect(() => {
    nav.current?.querySelector('[aria-current]')?.scrollIntoView({ block: 'nearest' });
  }, [current]);
  const home = { slug: '', title: t('overview'), icon: 'home' as const, section: '' };
  return (
    <nav ref={nav} aria-label={t('mainNav')}>
      {[home, ...pages].map((item) => (
        <div key={item.slug}>
          {item.section && <small>{item.section}</small>}
          <a href={pageLink(item.slug, route)} aria-label={item.title} onClick={navigation.close}
            aria-current={current === item.slug ? 'page' : undefined}>
            <NavIcon name={item.icon} /><span>{item.title}</span>
          </a>
        </div>
      ))}
    </nav>
  );
}

export function Sidebar(props: Props) {
  const { mobile, expanded, close } = props.navigation;
  const signOut = useLogout(props);
  const dialog = useRef<HTMLDialogElement>(null);
  useLayoutEffect(() => {
    const el = dialog.current;
    if (!el || !expanded) return;
    el.showModal();
    return () => el.close();
  }, [mobile, expanded]);
  const body = (
    <>
      <div className="brand-row">
        <a className="brand" aria-label={t('home')} href={pageLink('', props.route)} onClick={close}>
          <CorgiMark /><span>Corgi</span>
        </a>
        {mobile && <button className="icon-button" aria-label={t('closeNav')} onClick={close}><NavIcon name="close" /></button>}
      </div>
      <Links {...props} />
      <More {...props} signOut={signOut} />
    </>
  );
  if (!mobile) return <aside id="sidebar">{body}</aside>;
  return (
    <dialog id="sidebar" ref={dialog} aria-label={t('nav')} onCancel={close}
      onClick={(event) => { if (event.clientX > event.currentTarget.getBoundingClientRect().right) close(); }}>
      {expanded && body}
    </dialog>
  );
}
