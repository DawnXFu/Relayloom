import { OrderRow } from '../ui/patterns';
import { RuleSetSelect } from './RuleSetSelect';
import type { RuleSetOptionItem } from './ruleSetOptions';

export type OrderedRuleSetListProps = {
  ruleSetIds: readonly string[];
  availableRuleSets: readonly RuleSetOptionItem[];
  ruleSetById: ReadonlyMap<string, string>;
  disabled?: boolean;
  emptyText: string;
  addPlaceholder: string;
  missingLabel: (id: string) => string;
  onAdd: (ids: string[]) => void;
  onMove: (from: number, to: number) => void;
  onRemove: (id: string) => void;
};

/**
 * Ordered rule-set picker shared by routing rules and DNS matches.
 * Displays selected sets in priority order with up/down/remove controls and
 * appends newly picked sets at the end.
 */
export function OrderedRuleSetList({
  ruleSetIds,
  availableRuleSets,
  ruleSetById,
  disabled = false,
  emptyText,
  addPlaceholder,
  missingLabel,
  onAdd,
  onMove,
  onRemove,
}: OrderedRuleSetListProps) {
  const remaining = availableRuleSets.filter((set) => !ruleSetIds.includes(set.id));

  return (
    <div className="rule-set-order">
      {ruleSetIds.length === 0 ? (
        <span className="muted">{emptyText}</span>
      ) : (
        ruleSetIds.map((ruleSetId, orderIndex) => (
          <OrderRow
            key={`${ruleSetId}-${orderIndex}`}
            index={orderIndex}
            count={ruleSetIds.length}
            disabled={disabled}
            onMove={(to) => onMove(orderIndex, to)}
            onRemove={() => onRemove(ruleSetId)}
            leading={<span className="muted">{orderIndex + 1}</span>}
          >
            <span className={ruleSetById.has(ruleSetId) ? 'rule-set-order-name' : 'rule-set-order-name muted'}>
              {ruleSetById.get(ruleSetId) ?? missingLabel(ruleSetId)}
            </span>
          </OrderRow>
        ))
      )}
      <RuleSetSelect
        ruleSets={remaining}
        value={null}
        disabled={disabled || remaining.length === 0}
        placeholder={addPlaceholder}
        onChange={(ids) => {
          const picked = Array.isArray(ids) ? ids : (ids ? [ids] : []);
          if (picked.length > 0) onAdd(picked);
        }}
      />
    </div>
  );
}
