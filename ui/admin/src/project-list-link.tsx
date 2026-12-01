import { createContext, useCallback, useContext } from 'react';
import type { RefObject } from 'react';

export const ProjectListFocus = createContext<RefObject<string | null> | null>(null);

export function ProjectListLink({ id, name, href }: { id: string; name: string; href: string }) {
  const selected = useContext(ProjectListFocus);
  const restore = useCallback((link: HTMLAnchorElement | null) => {
    if (link && selected?.current === id) {
      selected.current = null;
      link.focus();
    }
  }, [id, selected]);
  return <a className="admin-row-link" href={href} ref={restore} onClick={event => {
    if (selected && !event.metaKey && !event.ctrlKey && !event.altKey && !event.shiftKey) selected.current = id;
  }}>{name}</a>;
}
