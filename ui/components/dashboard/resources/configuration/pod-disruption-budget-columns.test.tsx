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

import { buildPodDisruptionBudgetColumns } from './pod-disruption-budget-columns';

describe('buildPodDisruptionBudgetColumns', () => {
  it('returns the PodDisruptionBudget name and non-empty columns', () => {
    const cfg = buildPodDisruptionBudgetColumns({
      switchView: () => {},
      meshSyncResources: [],
      k8sConfig: {},
      connectionMetadataState: {},
      workloadType: 'PodDisruptionBudget',
      ping: () => {},
    });
    expect(cfg.name).toBe('PodDisruptionBudget');
    expect(cfg.columns.length).toBeGreaterThan(0);
  });

  const renderMaxUnavailable = (attribute: unknown) => {
    const cfg = buildPodDisruptionBudgetColumns({
      switchView: () => {},
      meshSyncResources: [],
      k8sConfig: {},
      connectionMetadataState: {},
      workloadType: 'PodDisruptionBudget',
      ping: () => {},
    });
    const column = cfg.columns.find((c) => c.label === 'Max Unavailable');
    expect(column).toBeDefined();
    return render(<>{column!.options.customBodyRender(JSON.stringify(attribute))}</>);
  };

  it('shows spec.maxUnavailable in the Max Unavailable column', () => {
    renderMaxUnavailable({ maxUnavailable: 1, selector: { matchLabels: { app: 'web' } } });
    expect(screen.getByText('1')).toBeInTheDocument();
  });

  it('shows a percentage maxUnavailable as given', () => {
    renderMaxUnavailable({ maxUnavailable: '25%' });
    expect(screen.getByText('25%')).toBeInTheDocument();
  });

  it('does not throw when spec or status contains malformed JSON', () => {
    const cfg = buildPodDisruptionBudgetColumns({
      switchView: () => {},
      meshSyncResources: [],
      k8sConfig: {},
      connectionMetadataState: {},
      workloadType: 'PodDisruptionBudget',
      ping: () => {},
    });
    for (const label of [
      'Min Available',
      'Max Unavailable',
      'Current Healthy',
      'Desired Healthy',
    ]) {
      const col = cfg.columns.find((c: any) => c.label === label);
      expect(col).toBeDefined();
      const { container } = render(<>{col!.options.customBodyRender('{invalid')}</>);
      expect(container.textContent).toBe('');
    }
  });
});
