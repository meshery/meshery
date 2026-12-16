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
vi.mock('../../../../utils/utils', () => ({
  ResizableCell: ({ value }: any) => value,
}));

import { buildPodColumns } from './pod-columns';

describe('buildPodColumns', () => {
  it('returns the Pod name and non-empty columns', () => {
    const cfg = buildPodColumns({
      switchView: () => {},
      meshSyncResources: [],
      k8sConfig: {},
      connectionMetadataState: {},
      workloadType: 'Pod',
      ping: () => {},
    });
    expect(cfg.name).toBe('Pod');
    expect(cfg.columns.length).toBeGreaterThan(0);
  });

  it('counts regular containers and native sidecar initContainers (restartPolicy: Always), excluding one-shot initContainers', () => {
    const cfg = buildPodColumns({
      switchView: () => {},
      meshSyncResources: [],
      k8sConfig: {},
      connectionMetadataState: {},
      workloadType: 'Pod',
      ping: () => {},
    });
    const containersCol = cfg.columns.find((col) => col.label === 'Containers');
    expect(containersCol).toBeDefined();

    const specWithSidecar = JSON.stringify({
      containers: [{ name: 'app' }],
      initContainers: [{ name: 'setup' }, { name: 'logs', restartPolicy: 'Always' }],
    });
    const rendered = containersCol!.options.customBodyRender!(specWithSidecar, {} as any, () => {});
    expect(rendered.props.children).toBe(2);

    const specEmpty = JSON.stringify({});
    const renderedEmpty = containersCol!.options.customBodyRender!(specEmpty, {} as any, () => {});
    expect(renderedEmpty.props.children).toBe(0);
  });
});
