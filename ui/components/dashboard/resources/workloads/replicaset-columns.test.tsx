import { describe, expect, it, vi } from 'vitest';
import { render } from '@testing-library/react';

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

import { buildReplicaSetColumns } from './replicaset-columns';

describe('buildReplicaSetColumns', () => {
  it('returns the ReplicaSet name and non-empty columns', () => {
    const cfg = buildReplicaSetColumns({
      switchView: () => {},
      meshSyncResources: [],
      k8sConfig: {},
      connectionMetadataState: {},
      workloadType: 'ReplicaSet',
      ping: () => {},
    });
    expect(cfg.name).toBe('ReplicaSet');
    expect(cfg.columns.length).toBeGreaterThan(0);
  });

  const renderColumn = (label: string, val: unknown) => {
    const cfg = buildReplicaSetColumns({
      switchView: () => {},
      meshSyncResources: [],
      k8sConfig: {},
      connectionMetadataState: {},
      workloadType: 'ReplicaSet',
      ping: () => {},
    });
    const col = cfg.columns.find((c) => c.label === label);
    const { container } = render(<>{col?.options.customBodyRender?.(val)}</>);
    return container;
  };

  it('shows 0 Ready Replicas when ReplicaSet has replicas but omitted readyReplicas', () => {
    expect(renderColumn('Current Replicas', JSON.stringify({ replicas: 3 })).textContent).toBe('3');
    expect(renderColumn('Ready Replicas', JSON.stringify({ replicas: 3 })).textContent).toBe('0');
  });

  it('shows 0 Desired Replicas when spec omits zero-valued replicas', () => {
    expect(
      renderColumn(
        'Desired Replicas',
        JSON.stringify({ selector: { matchLabels: { app: 'web' } } }),
      ).textContent,
    ).toBe('0');
  });

  it('keeps missing ReplicaSet status distinct and blank', () => {
    expect(renderColumn('Ready Replicas', '{}').textContent).toBe('');
    expect(renderColumn('Current Replicas', null).textContent).toBe('');
  });
});
