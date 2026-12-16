import { describe, expect, it, vi } from 'vitest';
import { render, screen } from '@testing-library/react';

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

import { buildStatefulSetColumns } from './statefulset-columns';

describe('buildStatefulSetColumns', () => {
  it('returns the StatefulSet name and non-empty columns', () => {
    const cfg = buildStatefulSetColumns({
      switchView: () => {},
      meshSyncResources: [],
      k8sConfig: {},
      connectionMetadataState: {},
      workloadType: 'StatefulSet',
      ping: () => {},
    });
    expect(cfg.name).toBe('StatefulSet');
    expect(cfg.columns.length).toBeGreaterThan(0);
  });

  const renderColumn = (label: string, val: unknown) => {
    const cfg = buildStatefulSetColumns({
      switchView: () => {},
      meshSyncResources: [],
      k8sConfig: {},
      connectionMetadataState: {},
      workloadType: 'StatefulSet',
      ping: () => {},
    });
    const col = cfg.columns.find((c) => c.label === label);
    const { container } = render(<>{col?.options.customBodyRender?.(val)}</>);
    return container;
  };

  it('shows 0 / 0 Pods and 0 Replicas for an observed scaled-down StatefulSet', () => {
    renderColumn('Pods', JSON.stringify({ observedGeneration: 1 }));
    expect(screen.getByText('0 / 0')).toBeTruthy();

    renderColumn('Replicas', JSON.stringify({ observedGeneration: 1 }));
    expect(screen.getByText('0')).toBeTruthy();
  });

  it('keeps missing StatefulSet status distinct and blank', () => {
    expect(renderColumn('Pods', '{}').textContent).toBe('');
    expect(renderColumn('Replicas', null).textContent).toBe('');
  });
});
