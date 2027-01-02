import MUIDataTable from '@sistent/mui-datatables';
import { TableHead } from '@sistent/sistent';
import { fireEvent, render, screen } from '@testing-library/react';
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it, vi } from 'vitest';

vi.mock('../../../../utils/k8s-utils', () => ({ timeAgo: (v: string) => `AGO:${v}` }));
vi.mock('../../../../utils/multi-ctx', () => ({
  getK8sContextFromClusterId: () => ({ name: 'ctx' }),
}));
vi.mock('../../../connections/ConnectionChip', () => ({
  TooltipWrappedConnectionChip: () => null,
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
import { getPodRestarts } from './pod-restarts';

describe('buildPodColumns', () => {
  const cfg = buildPodColumns({
    switchView: () => {},
    meshSyncResources: [],
    k8sConfig: {},
    connectionMetadataState: {},
    workloadType: 'Pod',
    ping: () => {},
  });

  it('returns the Pod name and non-empty columns', () => {
    expect(cfg.name).toBe('Pod');
    expect(cfg.columns.length).toBeGreaterThan(0);
  });

  it('sorts by API version when its header is clicked', () => {
    const index = cfg.columns.findIndex(({ name }) => name === 'apiVersion');
    const { options, name, label } = cfg.columns[index];
    const sortColumn = vi.fn();

    expect(options).toMatchObject({ sort: true, sortThirdClickReset: true });
    render(
      <table>
        <TableHead>
          <tr>{options.customHeadRender({ index, name, label }, sortColumn, { name })}</tr>
        </TableHead>
      </table>,
    );

    fireEvent.click(screen.getByRole('columnheader', { name: 'API version' }));
    expect(sortColumn).toHaveBeenCalledExactlyOnceWith(index);
  });

  it('aligns column views with the columns and their visibility breakpoints', () => {
    // Column names can repeat, so also check the breakpoint at each position.
    expect(cfg.colViews.map(([name]) => name)).toEqual(cfg.columns.map(({ name }) => name));
    expect(cfg.colViews.map(([, breakpoint]) => breakpoint)).toEqual([
      'na',
      'xs',
      'na',
      's',
      's',
      's',
      's',
      'm',
      'm',
      'm',
      'm',
      'xs',
      'l',
      'xs',
    ]);
  });

  it('reads readiness and status from the displayed row, not from the rows the columns were built with', () => {
    // The table keeps the columns from an earlier render, here one with no resources.
    const pod = (name: string, waitingReason?: string, deletionTimestamp?: string) => ({
      cluster_id: name,
      metadata: { name, deletionTimestamp },
      spec: { attribute: JSON.stringify({ containers: [{ name: 'app' }, { name: 'worker' }] }) },
      status: {
        attribute: JSON.stringify({
          phase: 'Running',
          containerStatuses: [
            { name: 'app', ready: true, state: { running: {} } },
            waitingReason
              ? { name: 'worker', state: { waiting: { reason: waitingReason } } }
              : { name: 'worker', ready: true, state: { running: {} } },
          ],
        }),
      },
    });
    const table = (data: ReturnType<typeof pod>[]) => (
      <MUIDataTable
        columns={cfg.columns}
        data={data}
        options={{
          enableNestedDataAccess: '.',
          responsive: 'standard',
          serverSide: true,
          selectableRows: 'none',
          count: data.length,
        }}
      />
    );
    const expectCells = (...values: string[]) =>
      values.forEach((name) => expect(screen.getByRole('cell', { name })).toBeInTheDocument());

    const view = render(table([pod('a', undefined, '2027-01-02T00:00:00Z')]));
    expectCells('2/2', 'Terminating');
    view.rerender(table([pod('b')]));
    expectCells('2/2', 'Running');
    view.rerender(table([pod('c', 'CrashLoopBackOff')]));
    expectCells('1/2', 'CrashLoopBackOff');
  });

  const restarts = (status?: object | null, spec?: object | null) => {
    const attributes: Record<string, string | undefined> = {
      'status.attribute': JSON.stringify(status),
      'spec.attribute': JSON.stringify(spec),
    };
    const rowData = cfg.columns.map(({ name }) => attributes[name]);
    const columnIndex = cfg.columns.findIndex(({ label }) => label === 'Restarts');
    const cell = cfg.columns[columnIndex]!.options.customBodyRender!(rowData[columnIndex], {
      rowData,
      rowIndex: 0,
    });
    return renderToStaticMarkup(<>{cell}</>);
  };

  it('shows init container restarts while the pod is blocked in initialization', () => {
    expect(
      restarts({
        phase: 'Pending',
        conditions: [{ type: 'Initialized', status: 'False' }],
        initContainerStatuses: [
          { name: 'prepare', restartCount: 1, state: { terminated: { exitCode: 0 } } },
          { name: 'migrate', restartCount: 3, state: { waiting: { reason: 'CrashLoopBackOff' } } },
        ],
        containerStatuses: [
          { name: 'app', restartCount: 0, state: { waiting: { reason: 'PodInitializing' } } },
        ],
      }),
    ).toBe('4');
  });

  it('keeps completed init retries out of the application restart count after initialization', () => {
    expect(
      restarts({
        phase: 'Running',
        conditions: [{ type: 'Initialized', status: 'True' }],
        initContainerStatuses: [
          { name: 'migrate', restartCount: 3, state: { terminated: { exitCode: 0 } } },
        ],
        containerStatuses: [{ name: 'app', restartCount: 2 }],
      }),
    ).toBe('2');
  });

  it('shows zero before the kubelet reports container statuses', () => {
    expect(restarts({ phase: 'Pending' })).toBe('0');
  });

  it.each([
    { started: true, state: { running: {} } },
    { started: false, state: { waiting: { reason: 'CrashLoopBackOff' } } },
  ])('counts sidecar and app retries after initialization with started=$started', (sidecar) => {
    expect(
      restarts(
        {
          conditions: [{ type: 'Initialized', status: 'True' }],
          initContainerStatuses: [
            { name: 'setup', restartCount: 4, state: { terminated: { exitCode: 0 } } },
            { name: 'logs', restartCount: 2, ...sidecar },
          ],
          containerStatuses: [{ name: 'app', restartCount: 1 }],
        },
        { initContainers: [{ name: 'setup' }, { name: 'logs', restartPolicy: 'Always' }] },
      ),
    ).toBe('3');
  });

  it('counts through the blocking init container when the Initialized condition is unavailable', () => {
    expect(
      restarts(
        {
          initContainerStatuses: [
            { name: 'logs', restartCount: 2, started: true },
            { name: 'setup', restartCount: 3, state: { waiting: { reason: 'CrashLoopBackOff' } } },
          ],
          containerStatuses: [{ restartCount: 0 }],
        },
        { initContainers: [{ name: 'logs', restartPolicy: 'Always' }, { name: 'setup' }] },
      ),
    ).toBe('5');
  });

  it('preserves multiple application counts and handles null status lists', () => {
    expect(
      restarts({
        initContainerStatuses: null,
        containerStatuses: [{ restartCount: 1 }, { restartCount: 2 }],
      }),
    ).toBe('3');
    expect(restarts({ initContainerStatuses: null, containerStatuses: null })).toBe('0');
    expect(restarts(null)).toBe('0');
    expect(restarts()).toBe('0');
  });

  it('defaults missing restartCount values to zero for app, init, and sidecar containers', () => {
    expect(
      restarts({
        containerStatuses: [{ name: 'app' }],
      }),
    ).toBe('0');
    expect(
      restarts({
        containerStatuses: [{ name: 'app' }, { name: 'worker', restartCount: 2 }],
      }),
    ).toBe('2');
    expect(
      restarts(
        {
          conditions: [{ type: 'Initialized', status: 'False' }],
          initContainerStatuses: [
            { name: 'init', state: { waiting: { reason: 'CrashLoopBackOff' } } },
          ],
        },
        { initContainers: [{ name: 'init' }] },
      ),
    ).toBe('0');
    expect(
      restarts(
        {
          conditions: [{ type: 'Initialized', status: 'True' }],
          initContainerStatuses: [{ name: 'logs', started: true }],
          containerStatuses: [{ name: 'app', restartCount: 1 }],
        },
        { initContainers: [{ name: 'logs', restartPolicy: 'Always' }] },
      ),
    ).toBe('1');
  });

  it('defaults non-numeric, non-finite, negative, fractional, or unsafe restartCount values to zero', () => {
    expect(
      restarts({
        containerStatuses: [
          { name: 'app', restartCount: 'bad' },
          { name: 'str-num', restartCount: '2' },
          { name: 'null-count', restartCount: null },
          { name: 'neg', restartCount: -2 },
          { name: 'frac', restartCount: 1.5 },
          { name: 'unsafe', restartCount: 1e308 },
          { name: 'valid', restartCount: 3 },
        ],
      }),
    ).toBe('3');
    expect(
      restarts(
        {
          conditions: [{ type: 'Initialized', status: 'False' }],
          initContainerStatuses: [
            {
              name: 'init',
              restartCount: 'bad',
              state: { waiting: { reason: 'CrashLoopBackOff' } },
            },
          ],
        },
        { initContainers: [{ name: 'init' }] },
      ),
    ).toBe('0');
    expect(
      restarts(
        {
          conditions: [{ type: 'Initialized', status: 'False' }],
          initContainerStatuses: [
            {
              name: 'init',
              restartCount: -2,
              state: { waiting: { reason: 'CrashLoopBackOff' } },
            },
          ],
        },
        { initContainers: [{ name: 'init' }] },
      ),
    ).toBe('0');
    expect(getPodRestarts('{"containerStatuses":[{"name":"overflow","restartCount":1e309}]}')).toBe(
      0,
    );
    expect(
      getPodRestarts(
        '{"conditions":[{"type":"Initialized","status":"False"}],"initContainerStatuses":[{"name":"init","restartCount":1e309,"state":{"waiting":{"reason":"CrashLoopBackOff"}}}]}',
        '{"initContainers":[{"name":"init"}]}',
      ),
    ).toBe(0);
    expect(
      getPodRestarts(
        '{"conditions":[{"type":"Initialized","status":"True"}],"initContainerStatuses":[{"name":"logs","restartCount":1e309,"started":true}],"containerStatuses":[{"name":"app","restartCount":1}]}',
        '{"initContainers":[{"name":"logs","restartPolicy":"Always"}]}',
      ),
    ).toBe(1);
  });

  it('uses the current Pod spec and status when table columns are reused', () => {
    const pod = (name: string, appRetries: number, sidecar: boolean) => ({
      cluster_id: name,
      metadata: { name },
      spec: {
        attribute: JSON.stringify({
          initContainers: [{ name: 'logs', restartPolicy: sidecar ? 'Always' : undefined }],
        }),
      },
      status: {
        attribute: JSON.stringify({
          initContainerStatuses: [
            { name: 'logs', restartCount: 2, state: { terminated: { exitCode: 0 } } },
          ],
          containerStatuses: [{ restartCount: appRetries }],
        }),
      },
    });
    const table = (data: ReturnType<typeof pod>[], page = 0, direction: 'asc' | 'desc' = 'asc') => (
      <MUIDataTable
        columns={cfg.columns}
        data={data}
        options={{
          enableNestedDataAccess: '.',
          responsive: 'standard',
          sortOrder: { name: 'cluster_id', direction },
          serverSide: true,
          onTableChange: () => {},
          selectableRows: 'none',
          count: 2,
          rowsPerPage: 1,
          rowsPerPageOptions: [1],
          page,
        }}
      />
    );
    const logs = pod('a', 1, true);
    const setup = pod('b', 4, false);
    const view = render(table([logs]));
    expect(screen.getByRole('cell', { name: '3' })).toBeInTheDocument();
    view.rerender(table([setup], 1));
    expect(screen.getByRole('cell', { name: '4' })).toBeInTheDocument();
    view.rerender(table([pod('b', 5, false)], 1));
    expect(screen.getByRole('cell', { name: '5' })).toBeInTheDocument();
    view.rerender(table([logs], 1, 'desc'));
    expect(screen.getByRole('cell', { name: '3' })).toBeInTheDocument();
  });

  const containerCount = (value?: string) => {
    const column = cfg.columns.find(({ label }) => label === 'Containers');
    return renderToStaticMarkup(<>{column!.options.customBodyRender!(value, {})}</>);
  };

  it('counts app containers and native sidecars, not one-shot init containers', () => {
    const spec = {
      containers: [{ name: 'app' }],
      initContainers: [{ name: 'setup' }, { name: 'logs', restartPolicy: 'Always' }],
    };
    expect(containerCount(JSON.stringify(spec))).toBe('2');
  });

  it.each([undefined, '', 'not json', 'null', '{}', '{"containers":"app"}'])(
    'shows zero containers for spec %s',
    (value) => {
      expect(containerCount(value)).toBe('0');
    },
  );

  it('does not count ephemeral debug containers', () => {
    const spec = {
      containers: [{ name: 'app' }],
      ephemeralContainers: [{ name: 'debugger' }],
    };
    expect(containerCount(JSON.stringify(spec))).toBe('1');
  });
});
