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

import { buildJobColumns } from './job-columns';

const buildConfig = () =>
  buildJobColumns({
    switchView: () => {},
    meshSyncResources: [],
    k8sConfig: {},
    connectionMetadataState: {},
    workloadType: 'Job',
    ping: () => {},
  });

// Renders a cell the way the table does: the column's own value plus the raw row.
const renderCell = (label: string, spec: unknown, status: unknown) => {
  const { columns } = buildConfig();
  const attributes = { 'spec.attribute': spec, 'status.attribute': status };
  const rowData = columns.map(({ name }) => attributes[name]);
  const index = columns.findIndex((column) => column.label === label);
  const cell = columns[index].options.customBodyRender(rowData[index], { rowData });
  return render(<>{cell}</>).container.textContent;
};

const condition = (type: string, status = 'True') =>
  JSON.stringify({ conditions: [{ type, status }] });

describe('buildJobColumns', () => {
  it('returns the Job name and matching columns and colViews', () => {
    const cfg = buildConfig();
    expect(cfg.name).toBe('Job');
    expect(cfg.columns.map(({ label }) => label)).toEqual([
      'ID',
      'Name',
      'API version',
      'Status',
      'Completions',
      'Namespace',
      'Cluster',
      'Age',
    ]);
    expect(cfg.colViews.map(([name]) => name)).toEqual(cfg.columns.map(({ name }) => name));
  });

  it.each([
    ['a completed Job', condition('Complete'), 'Complete'],
    ['a failed Job', condition('Failed'), 'Failed'],
    ['a suspended Job', condition('Suspended'), 'Suspended'],
    ['a Job that is about to fail', condition('FailureTarget'), 'FailureTarget'],
    ['a Job that is about to complete', condition('SuccessCriteriaMet'), 'SuccessCriteriaMet'],
    ['a resumed Job', condition('Suspended', 'False'), 'Running'],
    ['an active Job', JSON.stringify({ active: 1 }), 'Running'],
    ['a Job with no status yet', '{}', 'Running'],
  ])('shows the status of %s', (_, status, expected) => {
    expect(renderCell('Status', '{}', status)).toBe(expected);
  });

  it.each([
    [['FailureTarget', 'Failed'], 'Failed'],
    [['SuccessCriteriaMet', 'Complete'], 'Complete'],
    [['Suspended', 'Failed'], 'Failed'],
    [['FailureTarget', 'Suspended'], 'Suspended'],
  ])('reports one status when %j are all true', (types, expected) => {
    const conditions = types.map((type) => ({ type, status: 'True' }));
    expect(renderCell('Status', '{}', JSON.stringify({ conditions }))).toBe(expected);
  });

  it.each([
    ['a finished Job', { completions: 3 }, { succeeded: 3 }, '3/3'],
    ['a partly finished Job', { completions: 3 }, { succeeded: 1 }, '1/3'],
    ['a Job with no successful pods', { completions: 1 }, { failed: 2 }, '0/1'],
    ['a Job that expects no completions', { completions: 0 }, {}, '0/0'],
    ['a work-queue Job', { parallelism: 1 }, {}, '0/1'],
    ['a parallel work-queue Job', { parallelism: 4 }, { succeeded: 2 }, '2/1 of 4'],
  ])('shows the completions of %s', (_, spec, status, expected) => {
    expect(renderCell('Completions', JSON.stringify(spec), JSON.stringify(status))).toBe(expected);
  });

  it.each([undefined, null, '', 'null', '{invalid', '123', '"x"', 'true', '[]'])(
    'leaves the cells blank when the status is %j',
    (status) => {
      expect(renderCell('Status', '{"completions":1}', status)).toBe('');
      expect(renderCell('Completions', '{"completions":1}', status)).toBe('');
    },
  );

  it.each(['{invalid', '123', '[]'])('leaves Completions blank when the spec is %j', (spec) => {
    expect(renderCell('Completions', spec, '{"succeeded":1}')).toBe('');
  });
});
