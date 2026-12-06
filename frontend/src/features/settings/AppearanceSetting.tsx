import { Select } from 'antd';
import { t } from '../../shared/i18n';
import { useAppearance } from '../../ui/foundation/appearance';
import type { ThemePreference } from '../../ui/foundation/appearance';
import { SettingRow } from './SettingsSections';

export function AppearanceSetting() {
  const { preference, setPreference } = useAppearance();
  return (
    <SettingRow label={t('settings.appearance.label')} description={t('settings.appearance.description')}>
      <Select<ThemePreference>
        aria-label={t('settings.appearance.label')}
        className="minw-180"
        value={preference}
        options={[
          { value: 'system', label: t('settings.appearance.system') },
          { value: 'light', label: t('settings.appearance.light') },
          { value: 'dark', label: t('settings.appearance.dark') },
        ]}
        onChange={setPreference}
      />
    </SettingRow>
  );
}
