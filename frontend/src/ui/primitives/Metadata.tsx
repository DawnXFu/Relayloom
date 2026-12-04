import { Fragment } from 'react';
import type { ReactNode } from 'react';

/**
 * Low-noise inline metadata line separated by middot or custom divider.
 * Replaces stacked pill clutter for secondary counts and attributes.
 */
export function Metadata({
  items,
  separator = '·',
  className,
}: {
  items: Array<ReactNode | false | null | undefined>;
  separator?: string;
  className?: string;
}) {
  const visible = items.filter((item): item is ReactNode => item !== false && item != null && item !== '');
  if (!visible.length) return null;
  return (
    <div className={['rl-metadata', className].filter(Boolean).join(' ')}>
      {visible.map((item, index) => (
        <Fragment key={index}>
          {index > 0 && <span className="rl-metadata-sep" aria-hidden="true">{separator}</span>}
          <span className="rl-metadata-item">{item}</span>
        </Fragment>
      ))}
    </div>
  );
}
