import {
  ApartmentOutlined,
  BranchesOutlined,
  CloudOutlined,
  FileTextOutlined,
  GlobalOutlined,
  ProfileOutlined,
  SettingOutlined,
  UnorderedListOutlined,
} from '@ant-design/icons';

const icons = {
  configurations: ProfileOutlined,
  sources: CloudOutlined,
  groups: ApartmentOutlined,
  rulesets: UnorderedListOutlined,
  routing: BranchesOutlined,
  dns: GlobalOutlined,
  logs: FileTextOutlined,
  settings: SettingOutlined,
};

export type WorkbenchIconName = keyof typeof icons;

export function WorkbenchIcon({ name }: { name: WorkbenchIconName }) {
  const Icon = icons[name];
  return <Icon className="rl-workbench-icon" aria-hidden="true" />;
}
