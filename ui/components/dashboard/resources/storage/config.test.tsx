import { render } from '@testing-library/react';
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
    const { container } = render(
      scCol.options.customBodyRender(JSON.stringify({ storageClassName: 'gp2' })),
    );
    expect(container.textContent).toBe('gp2');
  });

  it('shows PVC actual capacity, distinguishes expanding request, and labels pending request', () => {
    const meshSyncResources = [
      {
        status: { attribute: JSON.stringify({ capacity: { storage: '10Gi' } }) },
      },
      {
        status: { attribute: JSON.stringify({ capacity: { storage: '10Gi' } }) },
      },
      {
        status: { attribute: JSON.stringify({}) },
      },
    ];
    const cfg = useStorageTableConfig(
      () => {},
      meshSyncResources,
      {},
      {},
      'PersistentVolumeClaim',
      () => {},
    ).PersistentVolumeClaim;
    const sizeCol = cfg.columns.find((col) => col.label === 'Size');
    expect(sizeCol).toBeDefined();

    const expanding = sizeCol!.options.customBodyRender!(
      JSON.stringify({ resources: { requests: { storage: '20Gi' } } }),
      { rowIndex: 0 } as any,
      () => {},
    );
    expect(expanding.props.children).toBe('10Gi (requested: 20Gi)');

    const steady = sizeCol!.options.customBodyRender!(
      JSON.stringify({ resources: { requests: { storage: '10Gi' } } }),
      { rowIndex: 1 } as any,
      () => {},
    );
    expect(steady.props.children).toBe('10Gi');

    const pending = sizeCol!.options.customBodyRender!(
      JSON.stringify({ resources: { requests: { storage: '20Gi' } } }),
      { rowIndex: 2 } as any,
      () => {},
    );
    expect(pending.props.children).toBe('Pending (20Gi)');
  });

  it('does not throw when spec or status contains malformed JSON', () => {
    const pvCols = config.PersistentVolume.columns;
    const scCol = pvCols.find((c: any) => c.label === 'Storage Class');
    const { container } = render(scCol.options.customBodyRender('{invalid'));
    expect(container.textContent).toBe('');
  });
});
