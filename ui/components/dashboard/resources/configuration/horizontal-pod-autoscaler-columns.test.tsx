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

import { buildHorizontalPodAutoscalerColumns } from './horizontal-pod-autoscaler-columns';

describe('buildHorizontalPodAutoscalerColumns', () => {
  it('returns the HorizontalPodAutoscaler name and non-empty columns', () => {
    const cfg = buildHorizontalPodAutoscalerColumns({
      switchView: () => {},
      meshSyncResources: [],
      k8sConfig: {},
      connectionMetadataState: {},
      workloadType: 'HorizontalPodAutoscaler',
      ping: () => {},
    });
    expect(cfg.name).toBe('HorizontalPodAutoscaler');
    expect(cfg.columns.length).toBeGreaterThan(0);
  });

  it('does not throw when spec or status contains malformed JSON', () => {
    const cfg = buildHorizontalPodAutoscalerColumns({
      switchView: () => {},
      meshSyncResources: [],
      k8sConfig: {},
      connectionMetadataState: {},
      workloadType: 'HorizontalPodAutoscaler',
      ping: () => {},
    });
    for (const label of ['Min Replicas', 'Max Replicas', 'Current Replicas']) {
      const col = cfg.columns.find((c: any) => c.label === label);
      expect(col).toBeDefined();
      const { container } = render(<>{col!.options.customBodyRender('{invalid')}</>);
      expect(container.textContent).toBe('');
    }
  });
});
