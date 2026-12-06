import { Space } from 'antd';
import { CopyOutlined, DeleteOutlined, EditOutlined } from '@ant-design/icons';
import type { RuleSet } from '../../bindings/relayloom/internal/domain/resources/models';
import { t } from '../../shared/i18nCore';
import { InsetRegion, SectionGroup, UsageList } from '../../ui/patterns';
import type { UsageListItem } from '../../ui/patterns';
import { Button, Metadata, Pill } from '../../ui/primitives';
import { ObjectDetailPage } from '../../ui/templates';
import type { RuleSetCatalogItem, RuleSetUsage } from './presentation/ruleSetViewModels';

/** Detail view for one rule set: content preview plus its routing/DNS/config usage. */
export function RuleSetDetail({
  item,
  usage,
  backLabel,
  busy,
  notice,
  onBack,
  onEdit,
  onCopy,
  onDelete,
}: {
  item: RuleSetCatalogItem;
  usage?: RuleSetUsage;
  backLabel: string;
  busy: boolean;
  notice: React.ReactNode;
  onBack: () => void;
  onEdit: (ruleSet: RuleSet) => void;
  onCopy: (ruleSet: RuleSet) => void;
  onDelete: (ruleSet: RuleSet) => void;
}) {
  const usageItems: UsageListItem[] = [
    ...(usage?.routing ?? []).map((policy) => ({
      id: `routing-${policy.id}`,
      title: t('rs.usage.routingPolicy', { name: policy.name }),
      subtitle: policy.ruleNames.join(t('common.listSeparator')),
    })),
    ...(usage?.dns ?? []).map((policy) => ({
      id: `dns-${policy.id}`,
      title: t('rs.usage.dnsPolicy', { name: policy.name }),
      subtitle: t('rs.usage.dns', { count: policy.matchCount }),
    })),
    ...(usage?.configurations ?? []).map((config) => ({
      id: `config-${config.id}`,
      title: t('rs.usage.config', { name: config.name }),
    })),
  ];

  return (
    <ObjectDetailPage
      title={item.name}
      description={t('rs.detail.workspace')}
      status={
        <Space size={6} wrap>
          <Pill tone="accent">{item.sourceKindLabel}</Pill>
          {item.category && <Pill tone="muted">{item.category}</Pill>}
        </Space>
      }
      back={{ label: backLabel, onClick: onBack }}
      actions={
        <Space wrap>
          <Button
            size="sm"
            variant="primary"
            icon={<EditOutlined />}
            disabled={busy}
            onClick={() => onEdit(item.ruleSet)}
          >
            {t('rs.detail.editContent')}
          </Button>
          <Button size="sm" icon={<CopyOutlined />} disabled={busy} onClick={() => onCopy(item.ruleSet)}>
            {t('res.copy')}
          </Button>
          <Button
            size="sm"
            variant="danger"
            icon={<DeleteOutlined />}
            disabled={busy}
            onClick={() => onDelete(item.ruleSet)}
          >
            {t('common.delete')}
          </Button>
        </Space>
      }
      notice={notice}
    >
      <SectionGroup title={t('rs.detail.summarySection')} surface="card">
        <Metadata
          items={[
            `${t('rs.detail.sourceKind')}: ${item.sourceKindLabel}`,
            `${t('rs.detail.category')}: ${item.category || t('rs.category.uncategorized')}`,
            item.summary,
            t('rs.usage.count', { count: item.referenceCount }),
          ]}
        />
        <InsetRegion>
          {item.previewLines.length === 0 ? (
            <span className="muted">{t('res.rule.noPreview')}</span>
          ) : (
            <>
              <pre className="rl-ruleset-preview">{item.previewLines.join('\n')}</pre>
              {item.totalAtoms > item.previewLines.length && (
                <span className="muted">
                  {t('rs.detail.atomsTotal', { shown: item.previewLines.length, total: item.totalAtoms })}
                </span>
              )}
            </>
          )}
        </InsetRegion>
      </SectionGroup>

      <SectionGroup title={t('rs.detail.usageSection')} surface="card">
        <UsageList items={usageItems} emptyText={t('rs.usage.unused')} />
      </SectionGroup>
    </ObjectDetailPage>
  );
}
