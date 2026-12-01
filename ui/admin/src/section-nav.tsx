import { useEffect, useRef } from 'react';
import { NavIcon, type NavIconName } from './brand';

interface SectionLink {
  label: string;
  icon: NavIconName;
  href: string;
  current?: boolean;
}

export function SectionNav({ label, items }: { label: string; items: readonly SectionLink[] }) {
  const rail = useRef<HTMLElement>(null);
  const currentHref = items.find(item => item.current)?.href;
  useEffect(() => {
    const nav = rail.current;
    const link = nav?.querySelector<HTMLAnchorElement>('[aria-current="page"]');
    if (!nav || !link) return;
    const bounds = nav.getBoundingClientRect();
    const active = link.getBoundingClientRect();
    if (active.left < bounds.left) nav.scrollLeft += active.left - bounds.left;
    else if (active.right > bounds.right) nav.scrollLeft += active.right - bounds.right;
  }, [currentHref]);
  return <nav ref={rail} className="admin-tabs" aria-label={label}>
    {items.map(item => <a key={item.href} href={item.href} aria-current={item.current ? 'page' : undefined}>
      <NavIcon name={item.icon} />{item.label}
    </a>)}
  </nav>;
}
