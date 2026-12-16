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

import { buildReplicationControllerColumns } from './replication-controller-columns';

describe('buildReplicationControllerColumns', () => {
  it('returns the ReplicationController name and non-empty columns', () => {
    const cfg = buildReplicationControllerColumns({
      switchView: () => {},
      meshSyncResources: [],
      k8sConfig: {},
      connectionMetadataState: {},
      workloadType: 'ReplicationController',
      ping: () => {},
    });
    expect(cfg.name).toBe('ReplicationController');
    expect(cfg.columns.length).toBeGreaterThan(0);
  });

  const renderColumn = (label: string, val: unknown) => {
    const cfg = buildReplicationControllerColumns({
      switchView: () => {},
      meshSyncResources: [],
      k8sConfig: {},
      connectionMetadataState: {},
      workloadType: 'ReplicationController',
      ping: () => {},
    });
    const col = cfg.columns.find((c) => c.label === label);
    const { container } = render(<>{col?.options.customBodyRender?.(val)}</>);
    return container;
  };

  it('shows 0 for observed ReplicationController with omitted zero counters', () => {
    expect(
      renderColumn('Desired Replicas', JSON.stringify({ selector: { app: 'rc' } })).textContent,
    ).toBe('0');
    expect(
      renderColumn('Current Replicas', JSON.stringify({ observedGeneration: 1 })).textContent,
    ).toBe('0');
  });

  it('keeps missing ReplicationController status distinct and blank', () => {
    expect(renderColumn('Desired Replicas', '{}').textContent).toBe('');
    expect(renderColumn('Current Replicas', null).textContent).toBe('');
  });
});
