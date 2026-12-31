import { Suspense, useEffect, useMemo, useState } from 'react';
import type { Client, Session } from './api';
import { Sidebar, useNavigation } from './sidebar';
import { t } from './i18n/shell';
import { Empty, ErrorNotice, SkeletonRows, Toast } from './components/feedback';
import { deferred, whenIdle } from './deferred';
import { Overview } from './overview';
import { inline, useLocale } from './i18n/locale';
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
  if (page.scope !== 'global' && !workspaceId) return <Empty title={t('noWorkspace')}>{t('noWorkspace.help')}</Empty>;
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
          <Empty title={t('chooseProject')}>{t('chooseProject.help', { name: inline(page.title) })}</Empty>
        ) : (
          <Empty title={t('noProject')} action={<a href={pageLink('projects', route)}>{t('noProject.action')}</a>} />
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
  const language = useLocale();
  const navigation = useNavigation();
  const [searching, setSearching] = useState(false);
  const pages = useMemo(() => pagesFor(session), [session, language]);
  const page = pages.find((item) => item.slug === route.page);
  const monitoring = !route.page || (page && !('list' in page));
  const scope = useScope(route, monitoring && session.assignments.some(({ role }) => role === 'superadmin'));
  const documentTitle = t('documentTitle', { page: page?.title ?? t('overview') });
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
    document.title = documentTitle;
  }, [documentTitle]);

  return (
    <div className={navigation.compact ? 'shell compact' : 'shell'}>
      <a className="skip" href="#main" onClick={focusMain}>
        {t('skip')}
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
