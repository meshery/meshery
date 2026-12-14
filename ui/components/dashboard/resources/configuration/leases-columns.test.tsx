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

import { buildLeasesColumns } from './leases-columns';

describe('buildLeasesColumns', () => {
  it('returns the Leases name and non-empty columns', () => {
    const cfg = buildLeasesColumns({
      switchView: () => {},
      meshSyncResources: [],
      k8sConfig: {},
      connectionMetadataState: {},
      workloadType: 'Leases',
      ping: () => {},
    });
    expect(cfg.name).toBe('Leases');
    expect(cfg.columns.length).toBeGreaterThan(0);
  });

  it('does not throw when spec contains malformed JSON', () => {
    const cfg = buildLeasesColumns({
      switchView: () => {},
      meshSyncResources: [],
      k8sConfig: {},
      connectionMetadataState: {},
      workloadType: 'Leases',
      ping: () => {},
    });
    const holderCol = cfg.columns.find((c: any) => c.label === 'Holder Identity');
    expect(holderCol).toBeDefined();
    const { container } = render(<>{holderCol!.options.customBodyRender('{invalid')}</>);
    expect(container.textContent).toBe('');
  });
});
