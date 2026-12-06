export type ConfigRefLike = { kind: string; id: string };

export type ConfigGroupLike = {
  id: string;
  name: string;
  mode: string;
  members?: ConfigRefLike[] | null;
  selected?: ConfigRefLike | null;
};

export type ConfigTreeMemberLike = {
  groupId: string;
  target: ConfigRefLike;
  invalidatedAt?: string;
};
