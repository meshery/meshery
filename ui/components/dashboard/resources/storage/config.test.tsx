import { describe, expect, it, vi } from 'vitest';

vi.mock('../../../../utils/k8s-utils', () => ({
  timeAgo: (val: string) => `AGO:${val}`,
}));
vi.mock('../../../../utils/multi-ctx', () => ({
  getK8sContextFromClusterId: (id: string) => ({
    name: `ctx-${id}`,
    server: 's',
    connectionId: 'c',
  }),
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

import { useStorageTableConfig } from './config';

describe('useStorageTableConfig', () => {
  const config = useStorageTableConfig(vi.fn(), [], {}, {}, 'PersistentVolume');

  it('exposes three storage workload configs', () => {
    expect(Object.keys(config)).toEqual([
      'PersistentVolume',
      'PersistentVolumeClaim',
      'StorageClass',
    ]);
  });

  it('declares the PersistentVolume name and columns', () => {
    expect(config.PersistentVolume.name).toBe('PersistentVolume');
    expect(config.PersistentVolume.columns.length).toBeGreaterThan(0);
  });

  it('declares the PersistentVolumeClaim name and columns', () => {
    expect(config.PersistentVolumeClaim.name).toBe('PersistentVolumeClaim');
    expect(config.PersistentVolumeClaim.columns.length).toBeGreaterThan(0);
  });

  it('declares the StorageClass name and columns', () => {
    expect(config.StorageClass.name).toBe('StorageClass');
    expect(config.StorageClass.columns.length).toBeGreaterThan(0);
  });

  it('formats PV storage class via spec attribute parsing', () => {
    const pvCols = config.PersistentVolume.columns;
    const scCol = pvCols.find((c: any) => c.label === 'Storage Class');
    const { container } = require('@testing-library/react').render(
      scCol.options.customBodyRender(JSON.stringify({ storageClassName: 'gp2' })),
    );
    expect(container.textContent).toBe('gp2');
  });

  it('shows actual PVC capacity and distinguishes requested storage during expansion or pending capacity', () => {
    const { render } = require('@testing-library/react');
    const pvcConfig = useStorageTableConfig(
      () => {},
      [
        { status: { attribute: JSON.stringify({ capacity: { storage: '10Gi' } }) } },
        { status: { attribute: JSON.stringify({ capacity: { storage: '10Gi' } }) } },
        { status: { attribute: JSON.stringify({}) } },
      ],
      {},
      {},
      'PersistentVolumeClaim',
    );
    const sizeCol = pvcConfig.PersistentVolumeClaim.columns.find((c: any) => c.label === 'Size');
    expect(sizeCol).toBeDefined();

    const expanding = render(
      sizeCol.options.customBodyRender(
        JSON.stringify({ resources: { requests: { storage: '20Gi' } } }),
        { rowIndex: 0 },
      ),
    );
    expect(expanding.container.textContent).toBe('10Gi (requested: 20Gi)');

    const steady = render(
      sizeCol.options.customBodyRender(
        JSON.stringify({ resources: { requests: { storage: '10Gi' } } }),
        { rowIndex: 1 },
      ),
    );
    expect(steady.container.textContent).toBe('10Gi');

    const pending = render(
      sizeCol.options.customBodyRender(
        JSON.stringify({ resources: { requests: { storage: '20Gi' } } }),
        { rowIndex: 2 },
      ),
    );
    expect(pending.container.textContent).toBe('20Gi (pending)');
  });
});
