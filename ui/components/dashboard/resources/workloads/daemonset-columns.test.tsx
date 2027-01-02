import React from 'react';
import { render } from '@testing-library/react';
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

import { buildDaemonSetColumns } from './daemonset-columns';

const buildConfig = () =>
  buildDaemonSetColumns({
    switchView: () => {},
    meshSyncResources: [],
    k8sConfig: {},
    connectionMetadataState: {},
    workloadType: 'DaemonSet',
    ping: () => {},
  });

const renderCounts = (status: unknown) =>
  ['Desired', 'Ready', 'Available'].map((label) => {
    const column = buildConfig().columns.find((candidate) => candidate.label === label);
    return render(<>{column.options.customBodyRender(status, {})}</>).container.textContent;
  });

describe('buildDaemonSetColumns', () => {
  it('returns the DaemonSet name and matching columns and colViews', () => {
    const cfg = buildConfig();
    expect(cfg.name).toBe('DaemonSet');
    expect(cfg.columns.map(({ label }) => label)).toEqual([
      'ID',
      'Name',
      'API version',
      'Desired',
      'Ready',
      'Available',
      'Node Selector',
      'Namespace',
      'Cluster',
      'Age',
    ]);
    expect(cfg.colViews.map(([name]) => name)).toEqual(cfg.columns.map(({ name }) => name));
  });

  it('shows the desired, ready and available pod counts', () => {
    const status = { desiredNumberScheduled: 3, numberReady: 2, numberAvailable: 1 };
    expect(renderCounts(JSON.stringify(status))).toEqual(['3', '2', '1']);
  });

  it('shows 0 when no pods are ready and Kubernetes omits numberAvailable', () => {
    const status = { desiredNumberScheduled: 3, numberReady: 0 };
    expect(renderCounts(JSON.stringify(status))).toEqual(['3', '0', '0']);
  });

  it.each([undefined, null, '', 'null', '{invalid', '123', '"x"', 'true', '[]'])(
    'leaves the counts blank when the status is %j',
    (status) => {
      expect(renderCounts(status)).toEqual(['', '', '']);
    },
  );

  it('leaves only the unreadable count blank', () => {
    const status = { desiredNumberScheduled: 3, numberReady: {}, numberAvailable: '2' };
    expect(renderCounts(JSON.stringify(status))).toEqual(['3', '', '']);
  });
});
