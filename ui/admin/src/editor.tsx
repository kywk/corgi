import { useCallback, useEffect, useState } from 'react';
import { rules } from './action-rules';
import type { Client, Fields } from './api';
import { CopyLine, ErrorNotice, SkeletonRows, toast } from './components/feedback';
import { FormFooter } from './components/FormFooter';
import { Modal } from './components/Modal';
import { FieldList, RawJson } from './details';
import { FormFields } from './form';
import { parseForm } from './form-read';
import { routes } from './generated/admin-routes';
import { MountChanges, type MountChange } from './mount-changes';
import type { Action } from './pages';
import { useResources } from './resources';
import { useLeaveGuard } from './unsaved-changes';
import { scope } from './i18n';

const t = scope('form');

const secretOf = (result: unknown) => {
  const { token, secret } = (result ?? {}) as Fields;
  return typeof token === 'string' ? token : typeof secret === 'string' ? secret : undefined;
};

/** 明文只回傳一次，因此不接受 Esc 或點擊背景關閉。 */
function OneTimeSecret({ title, secret, onClose }: { title: string; secret: string; onClose: () => void }) {
  return (
    <Modal title={t('finished', { title })} locked onDismiss={onClose}>
      <div className="modal-body">
        <p>{t('copySecret')}</p>
        <CopyLine label={t('credential')} value={secret} />
      </div>
      <footer className="modal-foot">
        <button type="button" className="primary" onClick={onClose}>
          {t('savedClose')}
        </button>
      </footer>
    </Modal>
  );
}

function usePrepared(action: Action, initial: Fields, client: Client) {
  const prepare = rules[action[0]]?.prepare;
  const [state, setState] = useState<{ initial?: Fields; error?: unknown }>(prepare ? {} : { initial });
  const load = useCallback(() => {
    if (!prepare) return;
    setState({});
    prepare(client, initial).then(
      (more) => setState({ initial: { ...initial, ...more } }),
      (error) => setState({ error }),
    );
  }, [prepare, client, initial]);
  useEffect(load, [load]);
  return { ...state, load };
}

interface EditorProps {
  action: Action;
  subject?: string;
  initial: Fields;
  scope: Fields;
  client: Client;
  onClose: () => void;
}

/** 送出表單：一次性憑證與查詢結果留在畫面，其餘完成後關閉。 */
function useSubmit({ action: [id, title], client, onClose }: EditorProps, prepared: Fields | undefined) {
  const rule = rules[id];
  const resources = useResources();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const [result, setResult] = useState<unknown>();
  const guard = useLeaveGuard(busy, onClose);
  const reading = routes[id].method === 'GET';

  async function send(form: HTMLFormElement) {
    const request = parseForm(id, new FormData(form));
    await rule?.finish?.(request, prepared ?? {}, client);
    const response = await client.execute(id, request.values, request.body);
    guard.setDirty(false);
    if (!reading) resources.invalidate();
    if (reading || secretOf(response)) return setResult(response);
    toast(rule?.done ?? t('finished', { title }));
    onClose();
  }
  async function submit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy) return;
    setBusy(true);
    setError(undefined);
    try {
      await send(event.currentTarget);
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  }
  return { busy, error, result, guard, reading, submit };
}

function QueryResult({ value }: { value: unknown }) {
  if (value === undefined) return null;
  return (
    <section className="result" aria-label={t('queryResult')}>
      <FieldList value={value as Fields} />
      <RawJson value={value} />
    </section>
  );
}

export default function Editor(props: EditorProps) {
  const { action, subject, scope, client, onClose } = props;
  const [id] = action;
  const title = rules[id]?.title ?? action[1];
  const rule = rules[id];
  const prepared = usePrepared(action, props.initial, client);
  const { busy, error, result, guard, reading, submit } = useSubmit(props, prepared.initial);
  const secret = secretOf(result);
  if (secret) return <OneTimeSecret title={title} secret={secret} onClose={onClose} />;

  return (
    <Modal title={title} subtitle={subject} onDismiss={guard.dismiss}>
      {!prepared.initial ? (
        <div className="modal-body">
          {prepared.error === undefined ? <SkeletonRows rows={4} /> : <ErrorNotice error={prepared.error} retry={prepared.load} />}
        </div>
      ) : (
        <form onSubmit={submit} onInput={() => guard.setDirty(!reading)}>
          <div className="modal-body">
            {rule?.note && <p className={rule.danger ? 'consequence' : undefined}>{rule.note}</p>}
            {id === 'approveReleaseReview' && <MountChanges changes={(prepared.initial.mounts ?? []) as MountChange[]} />}
            <FormFields id={id} initial={prepared.initial} client={client} scope={scope} />
            <QueryResult value={result} />
            {error !== undefined && <ErrorNotice error={error} />}
          </div>
          <FormFooter
            guard={guard}
            busy={busy}
            submit={action[2] ?? title}
            cancel={reading ? t('close') : t('cancel')}
            danger={rule?.danger}
            onLeave={onClose}
          />
        </form>
      )}
    </Modal>
  );
}
