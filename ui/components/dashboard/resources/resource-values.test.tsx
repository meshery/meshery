import { render } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { buildServiceColumns } from './network/service-columns';
import { useNodeTableConfig } from './nodes/config';
import { useStorageTableConfig } from './storage/config';
import { buildCronJobColumns } from './workloads/cronjob-columns';
import { buildDeploymentColumns } from './workloads/deployment-columns';
import { buildPodColumns } from './workloads/pod-columns';
import { buildReplicaSetColumns } from './workloads/replicaset-columns';

vi.mock('./config', () => ({ SINGLE_VIEW: 'single' }));
vi.mock('../view', () => ({ Title: () => null }));
vi.mock('../../connections/ConnectionChip', () => ({ TooltipWrappedConnectionChip: () => null }));
vi.mock('./sortable-table-cell', () => ({
  DefaultTableCell: () => null,
  SortableTableCell: () => null,
}));
vi.mock('@/components/data-formatter', () => ({ FormatId: () => null }));
vi.mock('@/components/console/ConsoleActionsCell', () => ({ default: () => null }));
vi.mock('@/utils/hooks/useKubernetesHook', () => ({ default: () => vi.fn() }));
vi.mock('@/utils/utils', () => ({ JsonParse: JSON.parse, ResizableCell: () => null }));

const args = {
  switchView: vi.fn(),
  meshSyncResources: [],
  k8sConfig: {},
  connectionMetadataState: {},
  workloadType: 'Pod',
  ping: vi.fn(),
};

function cell(
  table: {
    columns: {
      name: string;
      label: string;
      options: { customBodyRender?: (...args: any[]) => React.ReactNode };
    }[];
  },
  label: string,
  spec = {},
  status: object | null = {},
  timestamp: string | null = null,
) {
  const values: Record<string, string | null> = {
    'spec.attribute': JSON.stringify(spec),
    'status.attribute': JSON.stringify(status),
    'metadata.creationTimestamp': timestamp,
  };
  const rowData = table.columns.map(({ name }) => values[name]);
  const index = table.columns.findIndex((column) => column.label === label);
  const content = table.columns[index]!.options.customBodyRender!(rowData[index], {
    rowData,
    rowIndex: 0,
  });
  return render(<>{content}</>).container.textContent;
}

describe('Kubernetes resource table values', () => {
  const node = useNodeTableConfig(vi.fn(), [], {}, {}, 'Node');
  const storage = useStorageTableConfig(vi.fn(), [], {}, {}, 'PersistentVolume');
  const service = buildServiceColumns({ ...args, workloadType: 'Service' });
  const pod = buildPodColumns(args);

  it('leaves an unavailable creation time unknown', () => {
    expect(cell(node, 'Age')).toBe('-');
    expect(cell(node, 'Age', {}, {}, 'invalid')).toBe('-');
  });

  it('distinguishes negative and unknown readiness from missing node conditions', () => {
    const readiness = (status: string) =>
      cell(node, 'Conditions', {}, { conditions: [{ type: 'Ready', status }] });
    expect(readiness('False')).toBe('NotReady');
    expect(readiness('Unknown')).toBe('Unknown');
    expect(readiness('True')).toBe('Ready');
    expect(cell(node, 'Conditions')).toBe('-');
  });

  it('surfaces active load balancer port errors only', () => {
    const error = {
      type: 'LoadBalancerPortsError',
      status: 'True',
      reason: 'LoadBalancerMixedProtocolNotSupported',
    };
    expect(cell(service, 'Status', {}, { conditions: [error] })).toContain(error.reason);
    expect(cell(service, 'Status', {}, { conditions: [{ ...error, status: 'False' }] })).toBe('');
  });

  it('shows both address families without repeating primary addresses', () => {
    const ips = ['10.0.0.1', '2001:db8::1'];
    const addresses = ips.map((ip) => ({ ip }));
    const status = { podIP: ips[0], podIPs: addresses, hostIP: ips[0], hostIPs: addresses };
    expect(cell(pod, 'Pod IP', {}, status)).toBe(ips.join(', '));
    expect(cell(pod, 'Host IP', {}, status)).toBe(ips.join(', '));
    expect(
      cell(
        node,
        'Internal IP',
        {},
        { addresses: ips.map((address) => ({ type: 'InternalIP', address })) },
      ),
    ).toBe(ips.join(', '));
    expect(cell(service, 'Cluster IP', { clusterIP: ips[0], clusterIPs: ips })).toBe(
      ips.join(', '),
    );
    expect(cell(service, 'Cluster IP', { clusterIP: 'None' })).toBe('None');
    expect(cell(pod, 'Pod IP', {}, { podIP: ips[0] })).toBe(ips[0]);
  });

  it('qualifies a bound volume claim with its namespace', () => {
    expect(
      cell(storage.PersistentVolume, 'Claim', { claimRef: { namespace: 'team-a', name: 'data' } }),
    ).toBe('team-a/data');
    expect(cell(storage.PersistentVolume, 'Claim', { claimRef: { name: 'data' } })).toBe('data');
  });

  it('distinguishes actual PVC capacity from a pending resize request', () => {
    const spec = { resources: { requests: { storage: '20Gi' } } };
    const status = { phase: 'Bound', capacity: { storage: '10Gi' } };
    expect(cell(storage.PersistentVolumeClaim, 'Size', spec, status)).toBe('10Gi (requested 20Gi)');
    expect(
      cell(storage.PersistentVolumeClaim, 'Size', spec, { capacity: { storage: '20Gi' } }),
    ).toBe('20Gi');
    expect(cell(storage.PersistentVolumeClaim, 'Size', spec)).toBe('20Gi (requested)');
  });

  it('keeps explicit CronJob time zones alongside the schedule', () => {
    const cron = buildCronJobColumns({ ...args, workloadType: 'CronJob' });
    const schedule = '0 9 * * *';
    expect(cell(cron, 'Schedule', { schedule, timeZone: 'Asia/Kolkata' })).toBe(
      '0 9 * * * (Asia/Kolkata)',
    );
    expect(cell(cron, 'Schedule', { schedule })).toBe(schedule);
  });

  it('shows zero when Kubernetes omits zero-valued replica counters', () => {
    const deployment = buildDeploymentColumns({ ...args, workloadType: 'Deployment' });
    const replicaSet = buildReplicaSetColumns({ ...args, workloadType: 'ReplicaSet' });
    expect(cell(deployment, 'Pods', {}, null)).toBe('');
    expect(cell(replicaSet, 'Ready Replicas', {}, null)).toBe('');
    expect(cell(deployment, 'Pods', {}, { observedGeneration: 2 })).toBe('0 / 0');
    expect(cell(deployment, 'Replicas', {}, { observedGeneration: 2 })).toBe('0');
    expect(cell(replicaSet, 'Ready Replicas', {}, { replicas: 3 })).toBe('0');
    expect(cell(replicaSet, 'Ready Replicas', {}, { replicas: 3, readyReplicas: 2 })).toBe('2');
  });

  it('counts restartable sidecars alongside apps but excludes one-shot init containers', () => {
    const spec = {
      containers: [{ name: 'app' }],
      initContainers: [{ name: 'setup' }, { name: 'logs', restartPolicy: 'Always' }],
    };
    expect(cell(pod, 'Containers', spec)).toBe('2');
  });

  it('identifies the allocated node port separately from the target port', () => {
    const port = { port: 80, targetPort: 'http', protocol: 'TCP', nodePort: 32080 };
    expect(cell(service, 'Ports', { type: 'NodePort', ports: [port] })).toContain('NodePort 32080');
    expect(
      cell(service, 'Ports', { ports: [{ port: 80, targetPort: 'http', protocol: 'TCP' }] }),
    ).toBe('80/http:TCP');
  });
});
