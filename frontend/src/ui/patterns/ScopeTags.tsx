import { Space, Tag } from 'antd';
import { t } from '../../shared/i18nCore';

export function ScopeTags({
  items,
  emptyText = t('common.none'),
}: {
  items: string[];
  emptyText?: string;
}) {
  return items.length ? (
    <Space wrap>
      {items.map((value, idx) => <Tag key={`${value}-${idx}`}>{value}</Tag>)}
    </Space>
  ) : (
    <span className="muted rl-muted">{emptyText}</span>
  );
}
