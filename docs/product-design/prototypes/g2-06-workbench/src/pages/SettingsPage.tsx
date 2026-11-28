import React from 'react';
import { Select, Switch, Typography } from 'antd';
import { useAppState } from '../state/AppStateContext';
import { KvGrid, PageHeader } from '../components/CommonUI';

export const SettingsPage: React.FC = () => {
  const { db, updateSettings } = useAppState();

  return (
    <div>
      <PageHeader
        title="设置"
        description="本地应用的通用、数据与安全相关信息（严格遵循已批准首版范围）。"
      />

      <div className="rl-panel">
        <div className="rl-panel-head">
          <h2>通用</h2>
        </div>
        <div className="rl-panel-pad" style={{ display: 'grid', gap: 16, maxWidth: 520 }}>
          <div>
            <label htmlFor="set-close" style={{ display: 'block', fontWeight: 500, marginBottom: 4 }}>
              关闭窗口行为
            </label>
            <Select
              id="set-close"
              style={{ width: '100%' }}
              value={db.settings.closeAction}
              onChange={(closeAction) => updateSettings({ closeAction })}
              options={[
                { value: 'ask', label: '询问' },
                { value: 'tray', label: '隐藏到托盘' },
                { value: 'exit', label: '退出应用' },
              ]}
            />
          </div>

          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 12 }}>
            <div>
              <Typography.Text strong style={{ display: 'block' }}>
                默认脱敏显示订阅地址与原始凭据
              </Typography.Text>
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                防止在工作区浏览时直接暴露完整凭据或访问令牌
              </Typography.Text>
            </div>
            <Switch
              checked={db.settings.maskSensitive}
              onChange={(maskSensitive) => updateSettings({ maskSensitive })}
            />
          </div>
        </div>
      </div>

      <div className="rl-panel">
        <div className="rl-panel-head">
          <h2>数据与安全</h2>
        </div>
        <div className="rl-panel-pad">
          <KvGrid
            items={[
              { label: '数据位置', value: '本地独立工作空间（原型模拟，不写入真实用户数据）' },
              { label: '订阅访问', value: '仅本机 · 各目标独立启停' },
              { label: '敏感内容', value: db.settings.maskSensitive ? '默认脱敏' : '已临时显示' },
              { label: '主题', value: '澄湖蓝（浅色默认主题）' },
            ]}
          />
        </div>
      </div>

      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
        按 G2-06.3 范围约束：不加入皮肤管理、高级备份 UI 或客户端运行内核控制。
      </Typography.Text>
    </div>
  );
};
