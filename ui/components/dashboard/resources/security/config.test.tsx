import { describe, expect, it, vi } from 'vitest';

vi.mock('../../../../utils/k8s-utils', () => ({
  timeAgo: (val: string) => `AGO:${val}`,
}));
vi.mock('../../../../utils/multi-ctx', () => ({
  getK8sContextFromClusterId: (id: string) => ({ name: `ctx-${id}` }),
}));
vi.mock('../../../connections/ConnectionChip', () => ({
  TooltipWrappedConnectionChip: ({ title }: any) => <div>{title}</div>,
}));
vi.mock('@/utils/hooks/useKubernetesHook', () => ({
  default: () => () => undefined,
}));
vi.mock('../sortable-table-cell', () => ({
  DefaultTableCell: () => null,
  SortableTableCell: () => null,
}));
vi.mock('../../../../utils/Enum', () => ({
  CoreConnectionKinds: {
    meshery: 'meshery',
    kubernetes: 'kubernetes',
    prometheus: 'prometheus',
    grafana: 'grafana',
    github: 'github',
  },
}));
vi.mock('@/components/data-formatter', () => ({
  FormatId: ({ id }: any) => id,
}));
vi.mock('../../view', () => ({
  Title: ({ value }: any) => value,
}));
vi.mock('../config', () => ({ SINGLE_VIEW: 'single' }));

import { useSecurityTypesConfig } from './config';

describe('useSecurityTypesConfig', () => {
  const config = useSecurityTypesConfig(vi.fn(), [], {}, {}, 'ServiceAccount');

  it('exposes the documented security resource kinds', () => {
    expect(Object.keys(config)).toEqual([
      'ServiceAccount',
      'ClusterRole',
      'Role',
      'ClusterRoleBinding',
      'RoleBinding',
    ]);
  });

  it('each kind has a name and columns array', () => {
    for (const [key, cfg] of Object.entries(config)) {
      expect(cfg.name).toBe(key);
      expect(Array.isArray(cfg.columns)).toBe(true);
      expect(cfg.columns.length).toBeGreaterThan(0);
    }
  });

  const columnNames = (kind: string) => config[kind].columns.map((c: any) => c.name);
  const viewNames = (kind: string) => config[kind].colViews.map(([name]: [string, string]) => name);

  // ServiceAccount, Role and RoleBinding are namespaced in Kubernetes, so rows that
  // share a name (every namespace has a "default" ServiceAccount) differ only here.
  it.each(['ServiceAccount', 'Role', 'RoleBinding'])(
    'shows the namespace of the namespaced %s kind',
    (kind) => {
      expect(columnNames(kind)).toEqual([
        'id',
        'metadata.name',
        'apiVersion',
        'metadata.namespace',
        'cluster_id',
        'metadata.creationTimestamp',
      ]);
      expect(viewNames(kind)).toEqual(columnNames(kind));
    },
  );

  // ClusterRole and ClusterRoleBinding are cluster-scoped, so metadata.namespace is never set.
  it.each(['ClusterRole', 'ClusterRoleBinding'])(
    'has no Namespace column for the cluster-scoped %s kind',
    (kind) => {
      expect(columnNames(kind)).toEqual([
        'id',
        'metadata.name',
        'apiVersion',
        'cluster_id',
        'metadata.creationTimestamp',
      ]);
      expect(viewNames(kind)).toEqual(columnNames(kind));
    },
  );
});
