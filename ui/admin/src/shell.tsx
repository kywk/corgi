import { Suspense, useEffect, useMemo, useState } from 'react';
import type { Client, Session } from './api';
import { Sidebar, useNavigation } from './sidebar';
import { Empty, ErrorNotice, SkeletonRows, Toast } from './components/feedback';
import { deferred, whenIdle } from './deferred';
import { Overview } from './overview';
import { pagesFor, type NavigationPage, type Page } from './pages';
import { Monitoring } from './monitoring/Monitoring';
import Palette from './palette';
import { Editor, ResourcePage } from './resource-page';
import { pageLink, useRoute } from './router';
import { useScope, type ActiveScope } from './scope';
import { Topbar } from './topbar';

const UpstreamAgentsPage = deferred(() => import('./upstream/UpstreamAgentsPage'));

function usePaletteShortcut(open: () => void) {
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (!(event.metaKey || event.ctrlKey) || event.key.toLowerCase() !== 'k' || document.querySelector('dialog[open]')) return;
      event.preventDefault();
      open();
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [open]);
}

function PageContent({ page, scope, client, actor }: { page?: NavigationPage; scope: ActiveScope; client: Client; actor: string }) {
  if (scope.error !== undefined && !scope.ready) return <ErrorNotice error={scope.error} retry={scope.retry} />;
  if (!scope.ready) return <section className="panel"><SkeletonRows /></section>;
  const { workspaceId, projectId } = scope;
  if (!page) return <Overview scope={{ workspaceId, projectId }} actor={actor} />;
  if (!('list' in page)) return <Monitoring key={JSON.stringify([page.slug, workspaceId, projectId])} page={page} scope={{ workspaceId, projectId }} />;
  if (page.scope !== 'global' && !workspaceId) return <Empty title="沒有可用的工作區">請聯絡平台管理員，將你的帳號加入工作區。</Empty>;
  if (page.scope === 'project' && !projectId) return <ChooseProject page={page} any={scope.projects.length > 0} />;
  const props = { page, client, actor, scope: { workspaceId, projectId } };
  const key = `${page.slug}:${workspaceId}:${projectId}`;
  if (page.slug !== 'agents') return <ResourcePage key={key} {...props} />;
  return (
    <Suspense fallback={<SkeletonRows />}>
      <UpstreamAgentsPage key={key} {...props} />
    </Suspense>
  );
}

function ChooseProject({ page, any }: { page: Page; any: boolean }) {
  const route = useRoute();
  return (
    <>
      <div className="ds-head">
        <h1 className="ds-title">{page.title}</h1>
      </div>
      <section className="panel">
        {any ? (
          <Empty title="請先選擇專案">{page.title}屬於單一專案。請從上方的專案選單選擇。</Empty>
        ) : (
          <Empty title="這個工作區還沒有專案" action={<a href={pageLink('projects', route)}>前往專案頁新增</a>} />
        )}
      </section>
    </>
  );
}

function focusMain(event: React.MouseEvent) {
  event.preventDefault();
  document.getElementById('main')?.focus();
}

export function Shell({ session, client, logout }: { session: Session; client: Client; logout: () => void }) {
  const route = useRoute();
  const navigation = useNavigation();
  const [searching, setSearching] = useState(false);
  const pages = useMemo(() => pagesFor(session), [session]);
  const page = pages.find((item) => item.slug === route.page);
  const monitoring = !route.page || (page && !('list' in page));
  const scope = useScope(route, monitoring && session.assignments.some(({ role }) => role === 'superadmin'));
  const title = page?.title ?? '總覽';
  useEffect(
    () =>
      whenIdle(() => {
        // 失敗時等使用者開啟再重試。
        Promise.all([UpstreamAgentsPage.preload(), Editor.preload()]).catch(() => {});
      }),
    [],
  );
  usePaletteShortcut(() => setSearching(true));
  useEffect(() => {
    document.title = `${title} · Corgi 管理台`;
  }, [title]);

  return (
    <div className={navigation.compact ? 'shell compact' : 'shell'}>
      <a className="skip" href="#main" onClick={focusMain}>
        跳到主要內容
      </a>
      <Sidebar route={route} pages={pages} page={page} navigation={navigation} actor={session.actor.id} client={client} logout={logout} />
      <div className="content">
        <Topbar scope={scope} navigation={navigation} onSearch={() => setSearching(true)} />
        <main id="main" tabIndex={-1}>
          <PageContent page={page} scope={scope} client={client} actor={session.actor.id} />
        </main>
      </div>
      {searching && (
        <Palette pages={pages} route={{ ...route, projectId: scope.projectId }} projects={scope.projects} onClose={() => setSearching(false)} />
      )}
      <Toast />
    </div>
  );
}
