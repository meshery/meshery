import React from 'react';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterAll, beforeAll, expect, it, vi } from 'vitest';
import { SistentThemeProvider } from '@sistent/sistent';
import ResourceDetailFormatData from './view-component';

vi.mock('next/dynamic', () => ({
  default: () =>
    function JsonView({ src }: { src: unknown }) {
      return <pre data-testid="json-view">{JSON.stringify(src)}</pre>;
    },
}));

const renderDetails = (data: Record<string, unknown>) =>
  render(
    <SistentThemeProvider>
      <ResourceDetailFormatData data={data} />
    </SistentThemeProvider>,
  );
const clickText = (text: string) => fireEvent.click(screen.getByText(text));
const expectVisible = (...texts: string[]) => {
  for (const text of texts) expect(screen.getByText(text)).toBeVisible();
};

beforeAll(() => {
  Object.defineProperty(SVGElement.prototype, 'transform', {
    configurable: true,
    value: { baseVal: { consolidate: () => null } },
  });
});
afterAll(() => {
  Reflect.deleteProperty(SVGElement.prototype, 'transform');
});

// Renders Node chips, non-interactive labels without onClick, and capacity/allocatable tables
it('renders Node chips, non-interactive labels by default, and capacity/allocatable tables', () => {
  const annotations = ['node.alpha.kubernetes.io/ttl=0'];
  const labels = { data: ['kubernetes.io/os=linux'] };
  renderDetails({
    conditions: { '0': 'Ready' },
    annotations,
    labels,
    totalCapacity: { memory: '5036776Ki' },
    totalAllocatable: { pods: '110' },
  });
  expectVisible('Conditions', 'Annotations', 'Labels', 'Capacity', 'Allocatable');
  for (const text of ['Ready', ...annotations, ...labels.data]) {
    expect(screen.getByText(text).closest('.MuiChip-root')).toBeVisible();
  }
  expect(screen.queryByRole('button', { name: labels.data[0] })).not.toBeInTheDocument();
  for (const [column, value] of [
    ['Memory', '5036776Ki'],
    ['Pods', '110'],
  ]) {
    expect(screen.getByRole('columnheader', { name: column })).toBeVisible();
    expect(screen.getByRole('cell', { name: value })).toBeVisible();
  }
  expect(screen.queryByTestId('json-view')).not.toBeInTheDocument();
});

// Wires LabelFormatter clicks to the provided filter callback when onClick is supplied
it('toggles selected labels via LabelFormatter when onClick is provided', async () => {
  const onClick = vi.fn();
  renderDetails({
    labels: {
      data: ['kubernetes.io/os=linux', 'kubernetes.io/arch=amd64'],
      activeViewFilters: ['kubernetes.io/os=linux'],
      onClick,
    },
  });
  await userEvent.click(screen.getByRole('button', { name: 'kubernetes.io/arch=amd64' }));
  expect(onClick).toHaveBeenCalledWith(['kubernetes.io/os=linux', 'kubernetes.io/arch=amd64']);
});

const capacity = { cpu: '2', memory: '2Gi', 'ephemeral-storage': '4G' };
it.each([
  [capacity, { cpu: '1500000u', memory: '1024Mi', 'ephemeral-storage': '1e9' }, [25, 50, 75]],
  [
    { cpu: '1000m', memory: '2097152Ki', 'ephemeral-storage': '100Xi' },
    { cpu: '500m', memory: '1048576Ki', 'ephemeral-storage': '50Xi' },
    [50, 50, null],
  ],
  [{ cpu: '2', memory: '2Gi' }, { cpu: '1', memory: '1Gi' }, [50, 50, null]],
  [
    { ...capacity, cpu: '0' },
    { cpu: '0', memory: 'bad', 'ephemeral-storage': '2G' },
    [null, null, 50],
  ],
] as const)('renders calculable Node gauges (%j)', async (capacity, allocatable, percents) => {
  renderDetails({ usage: { capacity, allocatable } });
  expectVisible('Resource Usage');
  for (const [index, resource] of ['CPU', 'Memory', 'Ephemeral storage'].entries()) {
    const name = `${resource} unavailable to pods`;
    const percent = percents[index];
    const group = screen.queryByRole('group', { name });
    if (percent === null) expect(group).not.toBeInTheDocument();
    else await waitFor(() => expect(within(group!).getByText(`${percent}%`)).toBeVisible());
  }
});

it('renders PVC capacity without Node gauges', () => {
  const capacity = { storage: '10Gi' };
  renderDetails({ usage: { capacity }, totalCapacity: capacity, status: 'Bound' });
  expectVisible('Bound', '10Gi');
  expect(screen.queryByText('Resource Usage')).not.toBeInTheDocument();
});

it.each([
  ['tolerations', '- key: dedicated\n  value: AWX', 'podVolumes', { shared: { claimName: 'awx' } }],
  ['podVolumes', '- name: scratch\n  emptyDir: {}', 'tolerations', [{ key: 'dedicated' }, null]],
] as const)(
  'preserves CRD %s YAML and malformed rows',
  (textField, yaml, otherField, otherValue) => {
    renderDetails({ [textField]: yaml, [otherField]: otherValue, status: 'Running' });
    expectVisible('Running');
    expect(screen.getByText(yaml, { normalizer: (text) => text })).toBeVisible();
    expect(screen.queryByRole('grid')).not.toBeInTheDocument();
    expect(JSON.parse(screen.getByTestId('json-view').textContent!)).toEqual(otherValue);
  },
);

// Handles empty table arrays, non-array and object-entry list fields, and accessible container disclosure safely
it('handles empty tolerations, non-array/object-entry list fields, and accessible container disclosure', async () => {
  const user = userEvent.setup();
  renderDetails({
    tolerations: [],
    accessModes: [{ mode: 'custom' }],
    nodeSelector: { read: true },
    finalizers: ['kubernetes.io/pvc-protection'],
    containers: { spec: [{ name: 'pending-web' }] },
  });
  expect(screen.queryByRole('grid')).not.toBeInTheDocument();
  expect(screen.getAllByTestId('json-view').map((el) => JSON.parse(el.textContent!))).toEqual([
    [{ mode: 'custom' }],
    { read: true },
  ]);
  expectVisible('kubernetes.io/pvc-protection');

  const toggle = screen.getByRole('button', { name: 'pending-web' });
  expect(toggle).toHaveAttribute('aria-expanded', 'false');
  toggle.focus();
  await user.keyboard('{Enter}');
  expect(toggle).toHaveAttribute('aria-expanded', 'true');
  expectVisible('Unknown');
  await user.click(toggle);
  expect(toggle).toHaveAttribute('aria-expanded', 'false');
});

it('keeps toleration columns and volume names, source names, and projections aligned', () => {
  const sources = [
    { secret: { name: 'credentials', items: [{ key: 'token', path: 'db/token' }] } },
    { configMap: { name: 'settings' } },
  ];
  renderDetails({
    tolerations: [
      { key: 'custom', value: 'allowed' },
      { key: 'not-ready', tolerationSeconds: 300 },
    ],
    podVolumes: [
      { name: 'scratch', emptyDir: {} },
      { name: 'cache', emptyDir: { medium: 'Memory', sizeLimit: '16Mi' } },
      { name: 'config', configMap: { name: 'settings' } },
      { name: 'secrets', secret: { secretName: 'credentials' } },
      { name: 'combined', projected: { sources } },
    ],
  });
  for (const [name, columns, expected] of [
    [/not-ready/, ['Value', 'Toleration Seconds'], ['not-ready', '', '300']],
    [/cache/, ['Medium', 'Size Limit'], ['cache', '"Memory"', '"16Mi"']],
    [/^config /, ['Name', 'Source Name'], ['config', '"settings"']],
    [/secrets/, ['Name', 'Secret Name'], ['secrets', '"credentials"']],
    [/combined/, ['Name', 'Projections'], ['combined', JSON.stringify(sources)]],
  ] as const) {
    const row = screen.getByRole('row', { name });
    const grid = within(row.closest('[role="grid"]') as HTMLElement);
    for (const column of columns)
      expect(grid.getByRole('columnheader', { name: column })).toBeVisible();
    const cells = within(row).getAllByRole('cell');
    expect(cells.map((cell) => cell.textContent)).toEqual(expected);
  }
});

it.each(['containers', 'initContainers'])('shows matched %s diagnostics', (section) => {
  const references = {
    NODE: { fieldRef: { apiVersion: 'v1', fieldPath: 'spec.nodeName' } },
    TOKEN: { secretKeyRef: { name: 'app-secret', key: 'token', optional: false } },
    CONFIG: { configMapKeyRef: { name: 'app-config', key: 'settings' } },
    MEM: { resourceFieldRef: { resource: 'limits.memory', divisor: '1Mi' } },
    FILE: { fileKeyRef: { volumeName: 'config', path: 'app.env', key: 'PORT' } },
  };
  const env = Object.entries(references).map(([name, valueFrom]) => ({ name, valueFrom }));
  const web = {
    name: 'web',
    workingDir: '/app',
    securityContext: { runAsUser: 1000 },
    env: [{ name: 'MODE', value: 'release' }, ...env],
    envFrom: [
      { prefix: 'APP_', configMapRef: { name: 'app-settings' } },
      { prefix: 'DB_', secretRef: { name: 'db-secrets' } },
    ],
    volumeMounts: [
      { name: 'cache', mountPath: '/cache', subPath: 'data' },
      { name: 'logs', mountPath: '/logs', subPathExpr: 'logs/$(POD_NAME)' },
    ],
  };
  const status = [
    {
      name: 'agent',
      restartCount: 0,
      containerID: 'containerd://agent',
      state: { waiting: { reason: 'ImagePullBackOff', message: 'Image pull failed' } },
    },
    {
      name: 'finished',
      state: { terminated: { reason: 'Completed', message: 'Job finished', exitCode: 0 } },
    },
    {
      name: 'web',
      restartCount: 7,
      containerID: 'containerd://web',
      state: { running: {} },
      ready: false,
      started: false,
      imageID: 'web@sha256:01234',
      lastState: { terminated: { reason: 'OOMKilled', exitCode: 137 } },
    },
  ];
  const spec = [{ name: 'pending' }, web, { name: 'agent' }, { name: 'finished' }];
  renderDetails({ [section]: { spec, status } });
  clickText('pending');
  expectVisible('Unknown');
  expect(screen.queryByText('Total Restarts')).not.toBeInTheDocument();
  expect(screen.queryByText('Ready:')).not.toBeInTheDocument();

  clickText('web');
  expectVisible('Running', '7', 'containerd://web', 'web@sha256:01234', '/app', '1000');
  expectVisible('app-settings', 'APP_', 'db-secrets', 'DB_', 'data', 'logs/$(POD_NAME)');
  expectVisible('Previous State', 'OOMKilled', '137');
  for (const label of ['Ready:', 'Started:'])
    expect(screen.getByText(label).parentElement).toHaveTextContent(/FALSE/);
  expect(screen.queryByText('containerd://agent')).not.toBeInTheDocument();
  for (const text of [
    'MODE:release',
    'fieldRef(apiVersion: v1, fieldPath: spec.nodeName)',
    'secretKeyRef(name: app-secret, key: token, optional: false)',
    'configMapKeyRef(name: app-config, key: settings)',
    'resourceFieldRef(resource: limits.memory, divisor: 1Mi)',
    'fileKeyRef(volumeName: config, path: app.env, key: PORT)',
  ])
    expect(screen.getByText(text, { exact: false })).toBeVisible();

  clickText('agent');
  expectVisible('Waiting', 'containerd://agent', 'ImagePullBackOff', 'Image pull failed', '0');
  expect(screen.getAllByText('Total Restarts')).toHaveLength(2);
  clickText('finished');
  expectVisible('Terminated', 'Completed', 'Job finished');
  expect(screen.getAllByText('0')).toHaveLength(2);
});

// Guards container copy on missing/rejected clipboard writes and surfaces copy failure feedback
it('guards container copy and surfaces failure on missing or rejected clipboard writes', async () => {
  const clipboard = Object.getOwnPropertyDescriptor(navigator, 'clipboard');
  const writeText = vi
    .fn()
    .mockResolvedValueOnce(undefined)
    .mockRejectedValueOnce(new Error('Denied'));
  renderDetails({
    containers: { spec: [{ name: 'web', command: ['/bin/sh'] }], status: [] },
    initContainers: { spec: [{ name: 'setup', args: ['--configure'] }], status: [] },
  });
  clickText('web');
  clickText('setup');
  try {
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: undefined });
    fireEvent.click(within(screen.getByText('/bin/sh').parentElement!).getByRole('button'));
    expect(screen.getByRole('status')).toHaveTextContent(/unavailable/i);

    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } });
    fireEvent.click(within(screen.getByText('/bin/sh').parentElement!).getByRole('button'));
    await waitFor(() => expect(screen.queryByRole('status')).not.toBeInTheDocument());

    fireEvent.click(within(screen.getByText('--configure').parentElement!).getByRole('button'));
    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent(/denied/i));
    expect(writeText.mock.calls).toEqual([['/bin/sh'], ['--configure']]);
  } finally {
    if (clipboard) Object.defineProperty(navigator, 'clipboard', clipboard);
    else Reflect.deleteProperty(navigator, 'clipboard');
  }
});

it('navigates through a resource deeplink', () => {
  const push = vi.fn();
  renderDetails({
    deeplinks: {
      links: [{ label: 'Namespace', namespace: 'kube-system' }],
      router: { pathname: '/', push },
    },
  });
  clickText('kube-system');
  expect(push).toHaveBeenCalledWith(
    { pathname: '/', query: { resourceCategory: 'Namespace', resourceName: 'kube-system' } },
    undefined,
    { shallow: true },
  );
});
