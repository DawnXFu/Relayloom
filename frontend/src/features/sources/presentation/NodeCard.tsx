import type { ReactNode } from 'react';
import { t } from '../../../shared/i18nCore';
import type { ProbeResultLike } from '../../../shared/presentation';
import { StatusPill } from '../../../ui/primitives';
import { splitNodeCardFields } from './nodeCardModel';
import type { NodeCardFieldInput } from './nodeCardModel';
import { ProbeResultBadge } from './ProbeBadge';

/**
 * Node card with strict 3-way metadata separation:
 * (1) Link protocol, (2) Encryption & transport layer, (3) Other parameters.
 * Never mixes node metadata into a flat row of identical tags.
 */
export function NodeCard({
  leading,
  title,
  fields: fieldInput,
  missing,
  probeResult,
  probeLoading,
  endpointName,
  actions,
  onClick,
}: {
  leading?: ReactNode;
  title: string;
  fields: NodeCardFieldInput;
  missing?: boolean;
  probeResult?: ProbeResultLike;
  probeLoading?: boolean;
  endpointName?: string;
  actions?: ReactNode;
  onClick?: () => void;
}) {
  const fields = splitNodeCardFields(fieldInput);
  const clickable = Boolean(onClick && !missing);

  return (
    <article
      className={[
        'rl-node-card',
        clickable ? 'rl-clickable' : '',
        missing ? 'rl-node-missing' : '',
      ].filter(Boolean).join(' ')}
      role={clickable ? 'button' : undefined}
      tabIndex={clickable ? 0 : undefined}
      onClick={clickable ? onClick : undefined}
      onKeyDown={clickable ? (event) => {
        if (event.key === 'Enter' || event.key === ' ') {
          event.preventDefault();
          onClick?.();
        }
      } : undefined}
    >
      <div className="rl-node-card-head">
        {leading}
        <span className="rl-node-card-title" title={title}>{title}</span>
        <div className="rl-node-card-status" onClick={(event) => event.stopPropagation()}>
          {missing ? (
            <StatusPill tone="warning" text={t('cfg.owned.missing')} />
          ) : (
            <ProbeResultBadge
              result={probeResult}
              loading={probeLoading}
              endpointName={probeResult ? endpointName : undefined}
            />
          )}
        </div>
      </div>

      <dl className="rl-node-facts">
        {fields.protocol !== '—' && (
          <div className="rl-node-fact">
            <dt>{t('src.node.field.protocol')}</dt>
            <dd className="rl-node-fact-protocol">{fields.protocol}</dd>
          </div>
        )}
        {fields.encryptionTransport !== '—' && (
          <div className="rl-node-fact">
            <dt>{t('src.node.field.transport')}</dt>
            <dd>{fields.encryptionTransport}</dd>
          </div>
        )}
        {fields.parameters !== '—' && (
          <div className="rl-node-fact">
            <dt>{t('src.node.field.params')}</dt>
            <dd>{fields.parameters}</dd>
          </div>
        )}
      </dl>

      {actions != null && (
        <div className="rl-node-card-footer" onClick={(event) => event.stopPropagation()}>
          <div className="rl-node-card-actions">{actions}</div>
        </div>
      )}
    </article>
  );
}
