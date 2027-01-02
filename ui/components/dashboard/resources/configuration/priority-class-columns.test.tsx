import { describe, expect, it, vi } from 'vitest';

vi.mock('../../../../utils/k8s-utils', () => ({ timeAgo: (v: string) => `AGO:${v}` }));
vi.mock('../../../../utils/multi-ctx', () => ({
  getK8sContextFromClusterId: () => ({ name: 'ctx' }),
}));
vi.mock('../../../connections/ConnectionChip', () => ({
  TooltipWrappedConnectionChip: () => null,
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
vi.mock('@/components/data-formatter', () => ({ FormatId: () => null }));
vi.mock('../../view', () => ({ Title: () => null }));
vi.mock('../config', () => ({ SINGLE_VIEW: 'single' }));

import { buildPriorityClassColumns } from './priority-class-columns';

describe('buildPriorityClassColumns', () => {
  it('returns the PriorityClass name and non-empty columns', () => {
    const cfg = buildPriorityClassColumns({
      switchView: () => {},
      meshSyncResources: [],
      k8sConfig: {},
      connectionMetadataState: {},
      workloadType: 'PriorityClass',
      ping: () => {},
    });
    expect(cfg.name).toBe('PriorityClass');
    expect(cfg.columns.length).toBeGreaterThan(0);
  });
  // Oracle: PriorityClass (scheduling.k8s.io/v1) is a cluster-scoped Kubernetes resource, so
  // metadata.namespace is never set and a Namespace column could only ever be blank.
  it('has no Namespace column for the cluster-scoped PriorityClass kind', () => {
    const cfg = buildPriorityClassColumns({
      switchView: () => {},
      meshSyncResources: [],
      k8sConfig: {},
      connectionMetadataState: {},
      workloadType: 'PriorityClass',
      ping: () => {},
    });
    const columnNames = cfg.columns.map((c: { name: string }) => c.name);
    const viewNames = cfg.colViews.map(([name]: [string, string]) => name);

    expect(columnNames).not.toContain('metadata.namespace');
    expect(viewNames).not.toContain('metadata.namespace');
    // Every configured view maps to a real column, and the useful columns remain.
    for (const name of viewNames) expect(columnNames).toContain(name);
    expect(columnNames).toEqual(
      expect.arrayContaining(['metadata.name', 'cluster_id', 'metadata.creationTimestamp']),
    );
  });
});
