import { useMemo, useState } from 'react';
import { Input, Modal, Select, Space } from 'antd';
import { CheckOutlined, CloseOutlined, DeleteOutlined, EditOutlined, PlusOutlined } from '@ant-design/icons';
import type { RuleSet } from '../../bindings/relayloom/internal/domain/resources/models';
import { t } from '../../shared/i18nCore';
import { Button, Field, IconButton, Notice, Pill } from '../../ui/primitives';

export function RuleSetCategoryModal({
  ruleSets,
  categories,
  busy,
  onCreateCategory,
  onRenameCategory,
  onDeleteCategory,
  onUpdateCategoryMembers,
  close,
}: {
  ruleSets: RuleSet[];
  categories: string[];
  busy: boolean;
  onCreateCategory: (name: string, ruleSetIds: string[]) => Promise<void>;
  onRenameCategory: (oldName: string, newName: string) => Promise<void>;
  onDeleteCategory: (name: string) => Promise<void>;
  onUpdateCategoryMembers: (name: string, nextRuleSetIds: string[]) => Promise<void>;
  close: () => void;
}) {
  const [newName, setNewName] = useState('');
  const [newMemberIds, setNewMemberIds] = useState<string[]>([]);
  const [renaming, setRenaming] = useState<string>();
  const [renameValue, setRenameValue] = useState('');
  const [expanded, setExpanded] = useState<string>();
  const [memberDraft, setMemberDraft] = useState<string[]>([]);
  const [working, setWorking] = useState(false);
  const [error, setError] = useState('');

  const membersByCategory = useMemo(() => {
    const map = new Map<string, string[]>();
    for (const rs of ruleSets) {
      const cat = (rs.category ?? '').trim();
      if (!cat) continue;
      const list = map.get(cat) ?? [];
      list.push(rs.id);
      map.set(cat, list);
    }
    return map;
  }, [ruleSets]);

  const ruleSetOptions = useMemo(
    () => ruleSets.map((rs) => ({
      value: rs.id,
      label: rs.category?.trim()
        ? `${rs.name} (${rs.category.trim()})`
        : rs.name,
    })),
    [ruleSets],
  );

  const disabled = busy || working;

  async function runTask(fn: () => Promise<void>) {
    setError('');
    setWorking(true);
    try {
      await fn();
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setWorking(false);
    }
  }

  function handleCreate() {
    const trimmed = newName.trim();
    if (!trimmed) {
      setError(t('rs.category.error.nameRequired'));
      return;
    }
    if (categories.includes(trimmed)) {
      setError(t('rs.category.error.duplicate'));
      return;
    }
    void runTask(async () => {
      await onCreateCategory(trimmed, newMemberIds);
      setNewName('');
      setNewMemberIds([]);
    });
  }

  function startRename(category: string) {
    setError('');
    setRenaming(category);
    setRenameValue(category);
  }

  function commitRename(oldName: string) {
    const trimmed = renameValue.trim();
    if (!trimmed) {
      setError(t('rs.category.error.nameRequired'));
      return;
    }
    if (trimmed === oldName) {
      setRenaming(undefined);
      return;
    }
    void runTask(async () => {
      await onRenameCategory(oldName, trimmed);
      setRenaming(undefined);
      if (expanded === oldName) setExpanded(trimmed);
    });
  }

  function toggleMembers(category: string) {
    if (expanded === category) {
      setExpanded(undefined);
      return;
    }
    setExpanded(category);
    setMemberDraft(membersByCategory.get(category) ?? []);
  }

  function commitMembers(category: string) {
    void runTask(async () => {
      await onUpdateCategoryMembers(category, memberDraft);
      setExpanded(undefined);
    });
  }

  function handleDelete(category: string) {
    void runTask(async () => {
      await onDeleteCategory(category);
      if (expanded === category) setExpanded(undefined);
      if (renaming === category) setRenaming(undefined);
    });
  }

  return (
    <Modal
      open
      width={620}
      title={t('rs.category.modalTitle')}
      onCancel={close}
      footer={
        <Button onClick={close} disabled={disabled}>
          {t('common.close')}
        </Button>
      }
    >
      <div className="rl-cat-modal-body">
        {error && <Notice tone="error" title={error} closable onClose={() => setError('')} />}

        <div className="rl-cat-create-box">
          <div className="rl-cat-create-row">
            <Field label={t('rs.category.newLabel')} className="rl-cat-name-field">
              <Input
                value={newName}
                maxLength={80}
                disabled={disabled}
                placeholder={t('rs.category.namePlaceholder')}
                onChange={(e) => setNewName(e.target.value)}
                onPressEnter={handleCreate}
              />
            </Field>
            <Button
              variant="primary"
              icon={<PlusOutlined />}
              disabled={disabled || !newName.trim()}
              onClick={handleCreate}
            >
              {t('rs.category.create')}
            </Button>
          </div>
          {ruleSets.length > 0 && (
            <Field label={t('rs.category.assignOptional')}>
              <Select
                mode="multiple"
                allowClear
                showSearch
                optionFilterProp="label"
                value={newMemberIds}
                disabled={disabled}
                placeholder={t('rs.category.assignPlaceholder')}
                options={ruleSetOptions}
                onChange={setNewMemberIds}
              />
            </Field>
          )}
        </div>

        <div className="rl-cat-list">
          {categories.length === 0 ? (
            <span className="muted">{t('rs.category.empty')}</span>
          ) : (
            categories.map((category) => {
              const members = membersByCategory.get(category) ?? [];
              const isRenaming = renaming === category;
              const isExpanded = expanded === category;
              return (
                <div className="rl-cat-row" key={category}>
                  <div className="rl-cat-row-main">
                    {isRenaming ? (
                      <div className="rl-cat-rename-row">
                        <Input
                          size="small"
                          value={renameValue}
                          maxLength={80}
                          disabled={disabled}
                          onChange={(e) => setRenameValue(e.target.value)}
                          onPressEnter={() => commitRename(category)}
                        />
                        <IconButton
                          title={t('common.save')}
                          icon={<CheckOutlined />}
                          disabled={disabled || !renameValue.trim()}
                          onClick={() => commitRename(category)}
                        />
                        <IconButton
                          title={t('common.cancel')}
                          icon={<CloseOutlined />}
                          disabled={disabled}
                          onClick={() => setRenaming(undefined)}
                        />
                      </div>
                    ) : (
                      <>
                        <Space size={8} wrap>
                          <strong>{category}</strong>
                          <Pill tone="muted">{t('rs.category.memberCount', { count: members.length })}</Pill>
                        </Space>
                        <Space size={4}>
                          {ruleSets.length > 0 && (
                            <Button
                              size="sm"
                              disabled={disabled}
                              onClick={() => toggleMembers(category)}
                            >
                              {isExpanded ? t('rs.category.collapseMembers') : t('rs.category.assignMembers')}
                            </Button>
                          )}
                          <IconButton
                            title={t('rs.category.rename')}
                            icon={<EditOutlined />}
                            disabled={disabled}
                            onClick={() => startRename(category)}
                          />
                          <IconButton
                            title={t('rs.category.delete')}
                            danger
                            icon={<DeleteOutlined />}
                            disabled={disabled}
                            onClick={() => handleDelete(category)}
                          />
                        </Space>
                      </>
                    )}
                  </div>
                  {isExpanded && (
                    <div className="rl-cat-row-members">
                      <Select
                        mode="multiple"
                        allowClear
                        showSearch
                        optionFilterProp="label"
                        value={memberDraft}
                        disabled={disabled}
                        placeholder={t('rs.category.assignPlaceholder')}
                        options={ruleSetOptions}
                        onChange={setMemberDraft}
                      />
                      <div className="rl-cat-row-members-actions">
                        <Button size="sm" variant="primary" disabled={disabled} onClick={() => commitMembers(category)}>
                          {t('rs.category.applyMembers')}
                        </Button>
                      </div>
                    </div>
                  )}
                </div>
              );
            })
          )}
        </div>

        <span className="muted">{t('rs.category.deleteHint')}</span>
      </div>
    </Modal>
  );
}
