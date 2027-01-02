import React from 'react';
import { render } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';

vi.mock('../../../../utils/k8s-utils', () => ({
  getResourceStr: (val: string) => `mem-${val}`,
  resourceParsers: { memory: (v: string) => `parsed:${v}` },
  timeAgo: (val: string) => `AGO:${val}`,
  getStatus: (val: string) => `STATUS:${val}`,
}));
vi.mock('../../../../utils/multi-ctx', () => ({
  getK8sContextFromClusterId: (id: string) => ({
    name: `ctx-${id}`,
    server: 's',
    connectionId: 'c',
  }),
}));
vi.mock('../../../connections/ConnectionChip', () => ({
  TooltipWrappedConnectionChip: ({ title }: any) => (
    <div data-testid="connection-chip">{title}</div>
  ),
}));
vi.mock('@/utils/hooks/useKubernetesHook', () => ({
  default: () => () => undefined,
}));
vi.mock('../sortable-table-cell', () => ({
  DefaultTableCell: ({ columnData }: any) => <th>{columnData?.label}</th>,
  SortableTableCell: ({ columnData }: any) => <th>{columnData?.label}</th>,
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
  FormatId: ({ id }: any) => <span>{id}</span>,
}));
vi.mock('../../view', () => ({
  Title: ({ value }: any) => <a data-testid="title">{value}</a>,
}));
vi.mock('../config', () => ({ SINGLE_VIEW: 'single' }));

import { useNodeTableConfig } from './config';

describe('useNodeTableConfig', () => {
  const config = useNodeTableConfig(vi.fn(), [{}], {}, {}, 'Node');

  it('describes the Node columns with the documented column names', () => {
    expect(config.name).toBe('Node');
    expect(config.columns.map((c: any) => c.name)).toEqual([
      'id',
      'metadata.name',
      'apiVersion',
      'status.attribute',
      'status.attribute',
      'cluster_id',
      'status.attribute',
      'status.attribute',
      'metadata.creationTimestamp',
      'status.attribute',
    ]);
  });

  it('only offers sorting on columns the server can order by', () => {
    const sortable = config.columns.filter((c: any) => c.options?.sort).map((c: any) => c.label);
    expect(sortable).toEqual(['API version', 'Cluster']);
  });

  it('parses CPU/Memory from status.attribute', () => {
    const cpuCol = config.columns[3];
    const { container } = render(
      cpuCol.options.customBodyRender(JSON.stringify({ capacity: { cpu: '4', memory: '8Gi' } })),
    );
    expect(container.textContent).toBe('4');

    const memCol = config.columns[4];
    const { container: memContainer } = render(
      memCol.options.customBodyRender(JSON.stringify({ capacity: { memory: '8Gi' } })),
    );
    expect(memContainer.textContent).toBe('mem-parsed:8Gi');
  });

  it('renders Internal and External IP from status attributes', () => {
    const internalIpCol = config.columns[6];
    const { container: intCtr } = render(
      internalIpCol.options.customBodyRender(
        JSON.stringify({ addresses: [{ type: 'InternalIP', address: '10.0.0.1' }] }),
      ),
    );
    expect(intCtr.textContent).toBe('10.0.0.1');

    const externalIpCol = config.columns[7];
    const { container: extCtr } = render(
      externalIpCol.options.customBodyRender(
        JSON.stringify({ addresses: [{ type: 'ExternalIP', address: '34.1.2.3' }] }),
      ),
    );
    expect(extCtr.textContent).toBe('34.1.2.3');
  });

  it('renders a dash for missing External IP', () => {
    const externalIpCol = config.columns[7];
    const { container } = render(
      externalIpCol.options.customBodyRender(JSON.stringify({ addresses: [] })),
    );
    expect(container.textContent).toContain('-');
  });

  it.each([
    ['False', 'NotReady'],
    ['Unknown', 'Unknown'],
  ])('reports Ready=%s in Conditions', (status, expected) => {
    const column = config.columns.find((c) => c.label === 'Conditions')!;
    const conditions = [
      { type: 'MemoryPressure', status: 'False' },
      { type: 'Ready', status },
    ];
    const cell = column.options.customBodyRender!(JSON.stringify({ conditions }), { rowIndex: 0 });
    expect(render(<>{cell}</>).container.textContent).toBe(expected);
  });

  it('renders the conditions cell using getStatus output when present', () => {
    const conditionsCol = config.columns[9];
    const { container } = render(conditionsCol.options.customBodyRender('Ready'));
    expect(container.textContent).toBe('STATUS:Ready');
  });

  it('does not throw and renders empty cells when status contains malformed or empty JSON', () => {
    const cpuCol = config.columns.find((c: any) => c.label === 'CPU');
    const { container: cpuCtr } = render(cpuCol.options.customBodyRender('{invalid'));
    expect(cpuCtr.textContent).toBe('');

    const memCol = config.columns.find((c: any) => c.label === 'Memory');
    const { container: memCtr } = render(memCol.options.customBodyRender('{invalid'));
    expect(memCtr.textContent).toBe('');

    const { container: emptyMemCtr } = render(memCol.options.customBodyRender(''));
    expect(emptyMemCtr.textContent).toBe('');
  });
});
