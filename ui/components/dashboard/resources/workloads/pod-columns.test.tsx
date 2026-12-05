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

  const restarts = (status: object, spec: object = {}) => {
    const row = cfg.toTableRow({
      spec: { attribute: JSON.stringify(spec) },
      status: { attribute: JSON.stringify(status) },
    });
    const column = cfg.columns.find((col) => col.label === 'Restarts');
    expect(column?.name).toBe('podRestarts');
    return row.podRestarts;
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
    ).toBe(4);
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
    ).toBe(2);
  });

  it('shows zero before the kubelet reports container statuses', () => {
    expect(restarts({ phase: 'Pending' })).toBe(0);
  });

  it('counts native sidecar retries alongside app retries after initialization', () => {
    expect(
      restarts(
        {
          conditions: [{ type: 'Initialized', status: 'True' }],
          initContainerStatuses: [
            { name: 'setup', restartCount: 4, state: { terminated: { exitCode: 0 } } },
            { name: 'logs', restartCount: 2, started: true },
          ],
          containerStatuses: [{ name: 'app', restartCount: 1 }],
        },
        { initContainers: [{ name: 'setup' }, { name: 'logs', restartPolicy: 'Always' }] },
      ),
    ).toBe(3);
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
    ).toBe(5);
  });

  it('preserves multiple application counts and handles null status lists', () => {
    expect(
      restarts({
        initContainerStatuses: null,
        containerStatuses: [{ restartCount: 1 }, { restartCount: 2 }],
      }),
    ).toBe(3);
    expect(restarts({ initContainerStatuses: null, containerStatuses: null })).toBe(0);
    expect(cfg.toTableRow({}).podRestarts).toBe(0);
  });
});
