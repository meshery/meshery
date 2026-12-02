import React from 'react';
import { fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterAll, beforeAll, describe, expect, it, vi } from 'vitest';
import { SistentThemeProvider } from '@sistent/sistent';
import ResourceDetailFormatData from './view-component';

vi.mock('next/dynamic', () => ({
  default: () => {
    const MockReactJson = ({ src }: { src: unknown }) => (
      <pre data-testid="react-json-view">{JSON.stringify(src)}</pre>
    );
    return MockReactJson;
  },
}));

const renderWithTheme = (ui: React.ReactElement) =>
  render(<SistentThemeProvider>{ui}</SistentThemeProvider>);

describe('ResourceDetailFormatData', () => {
  beforeAll(() => {
    Object.defineProperty(SVGElement.prototype, 'transform', {
      configurable: true,
      value: { baseVal: { consolidate: () => null } },
    });
  });

  afterAll(() => {
    Reflect.deleteProperty(SVGElement.prototype, 'transform');
  });

  // Renders node conditions and annotations as individual formatted chips instead of raw JSON text
  it('formats conditions and annotations with Sistent StatusFormatter chips', () => {
    renderWithTheme(
      <ResourceDetailFormatData
        data={{
          conditions: {
            '0': 'MemoryPressure',
            '1': 'DiskPressure',
            '2': 'Ready',
          },
          annotations: [
            'node.alpha.kubernetes.io/ttl=0',
            'volumes.kubernetes.io/controller-managed-attach-detach=true',
          ],
        }}
      />,
    );

    expect(screen.getByText('Conditions')).toBeInTheDocument();
    expect(screen.getByText('Annotations')).toBeInTheDocument();
    for (const text of [
      'MemoryPressure',
      'DiskPressure',
      'Ready',
      'node.alpha.kubernetes.io/ttl=0',
      'volumes.kubernetes.io/controller-managed-attach-detach=true',
    ]) {
      expect(screen.getByText(text).closest('.MuiChip-root')).toBeInTheDocument();
    }

    expect(screen.queryByText(/^\s*\{\s*"0":/)).not.toBeInTheDocument();
    expect(screen.queryByText(/^\s*\[\s*"node\.alpha/)).not.toBeInTheDocument();
  });

  // Renders labels as chips via Sistent LabelFormatter and handles chip clicks safely
  it('formats labels as chips and safely handles chip clicks without throwing', async () => {
    const user = userEvent.setup();

    renderWithTheme(
      <ResourceDetailFormatData
        data={{
          labels: {
            data: ['kubernetes.io/os=linux', 'kubernetes.io/arch=amd64'],
          },
        }}
      />,
    );

    expect(screen.getByText('Labels')).toBeInTheDocument();
    const osLabel = screen.getByRole('button', { name: 'kubernetes.io/os=linux' });
    expect(osLabel).toHaveClass('MuiChip-root');
    expect(screen.getByRole('button', { name: 'kubernetes.io/arch=amd64' })).toHaveClass(
      'MuiChip-root',
    );
    expect(screen.queryByTestId('react-json-view')).not.toBeInTheDocument();

    await user.click(osLabel);
  });

  // Renders capacity and allocatable resource maps using structured Sistent tables instead of raw JSON
  it('formats capacity and allocatable values in structured tables', () => {
    renderWithTheme(
      <ResourceDetailFormatData
        data={{
          totalCapacity: { cpu: '6', memory: '5036776Ki' },
          totalAllocatable: { cpu: '6', pods: '110' },
        }}
      />,
    );

    expect(screen.getByText('Capacity')).toBeInTheDocument();
    expect(screen.getByText('Allocatable')).toBeInTheDocument();
    expect(screen.getAllByRole('grid')).toHaveLength(2);
    expect(screen.getByRole('columnheader', { name: 'Memory' })).toBeInTheDocument();
    expect(screen.getByRole('columnheader', { name: 'Pods' })).toBeInTheDocument();
    expect(screen.getByRole('cell', { name: '5036776Ki' })).toBeInTheDocument();
    expect(screen.getByRole('cell', { name: '110' })).toBeInTheDocument();
    expect(screen.queryByTestId('react-json-view')).not.toBeInTheDocument();
  });

  it('labels the share unavailable to pods and calculates it across Kubernetes quantity units', async () => {
    renderWithTheme(
      <ResourceDetailFormatData
        data={{
          usage: {
            capacity: { cpu: '2', memory: '2Gi', 'ephemeral-storage': '4G' },
            allocatable: { cpu: '1500000u', memory: '1024Mi', 'ephemeral-storage': '1e9' },
          },
        }}
      />,
    );

    expect(screen.getByText('Resource Usage')).toBeInTheDocument();
    for (const [resource, percentage] of [
      ['CPU', '25%'],
      ['Memory', '50%'],
      ['Ephemeral storage', '75%'],
    ]) {
      const label = `${resource} unavailable to pods`;
      const metric = within(screen.getByRole('group', { name: label }));
      expect(metric.getByText(label)).toBeVisible();
      expect(await metric.findByText(percentage)).toBeVisible();
    }
  });

  it.each([
    {
      resource: 'Ephemeral storage',
      capacity: { cpu: '2', memory: '2Gi' },
      allocatable: { cpu: '1', memory: '1Gi' },
    },
    {
      resource: 'CPU',
      capacity: { cpu: '0', memory: '2Gi', 'ephemeral-storage': '2Gi' },
      allocatable: { cpu: '0', memory: '1Gi', 'ephemeral-storage': '1Gi' },
    },
    {
      resource: 'Memory',
      capacity: { cpu: '2', memory: '2Gi', 'ephemeral-storage': '2Gi' },
      allocatable: { cpu: '1', memory: 'unavailable', 'ephemeral-storage': '1Gi' },
    },
  ])(
    'renders the remaining gauges and Node details when $resource is unavailable',
    async ({ resource, capacity, allocatable }) => {
      renderWithTheme(
        <ResourceDetailFormatData
          data={{
            usage: { capacity, allocatable },
            conditions: ['Ready'],
            annotations: ['node.alpha.kubernetes.io/ttl=0'],
            totalCapacity: capacity,
            totalAllocatable: allocatable,
          }}
        />,
      );

      expect(screen.getByText('Resource Usage')).toBeInTheDocument();
      expect(
        screen.queryByRole('group', { name: `${resource} unavailable to pods` }),
      ).not.toBeInTheDocument();
      expect(await screen.findAllByText('50%')).toHaveLength(2);
      expect(screen.getByText('Ready')).toBeInTheDocument();
      expect(screen.getByText('node.alpha.kubernetes.io/ttl=0')).toBeInTheDocument();
      expect(screen.getAllByRole('grid')).toHaveLength(2);
    },
  );

  it('shows PVC storage capacity without Node resource usage gauges', () => {
    const capacity = { storage: '10Gi' };
    renderWithTheme(
      <ResourceDetailFormatData
        data={{ usage: { capacity }, totalCapacity: capacity, status: 'Bound' }}
      />,
    );

    expect(screen.getByText('Bound')).toBeInTheDocument();
    expect(screen.getByRole('cell', { name: '10Gi' })).toBeInTheDocument();
    expect(screen.queryByText('Resource Usage')).not.toBeInTheDocument();
    expect(screen.queryByRole('group', { name: /unavailable to pods/ })).not.toBeInTheDocument();
  });

  it.each([
    {
      textField: 'tolerations',
      yaml: '- key: dedicated\n  operator: Equal\n  value: AWX',
      otherField: 'podVolumes',
      otherValue: { shared: { claimName: 'awx-projects' } },
    },
    {
      textField: 'podVolumes',
      yaml: '- name: scratch\n  emptyDir: {}',
      otherField: 'tolerations',
      otherValue: [{ key: 'dedicated' }, null],
    },
  ])(
    'preserves CRD $textField text without assuming Pod table shapes',
    ({ textField, yaml, otherField, otherValue }) => {
      renderWithTheme(
        <ResourceDetailFormatData
          data={{ [textField]: yaml, [otherField]: otherValue, status: 'Running' }}
        />,
      );

      expect(screen.getByText('Running')).toBeInTheDocument();
      expect(screen.getByText(yaml, { normalizer: (text) => text })).toBeVisible();
      expect(screen.queryByRole('grid')).not.toBeInTheDocument();
      expect(JSON.parse(screen.getByTestId('react-json-view').textContent!)).toEqual(otherValue);
    },
  );

  it('aligns optional toleration and volume fields under their own column headers', () => {
    renderWithTheme(
      <ResourceDetailFormatData
        data={{
          tolerations: [
            { key: 'custom', operator: 'Equal', value: 'allowed', effect: 'NoSchedule' },
            {
              key: 'node.kubernetes.io/not-ready',
              effect: 'NoExecute',
              operator: 'Exists',
              tolerationSeconds: 300,
            },
          ],
          podVolumes: [
            { name: 'scratch', emptyDir: {} },
            { name: 'cache', emptyDir: { medium: 'Memory', sizeLimit: '16Mi' } },
            { name: 'app-config', configMap: { name: 'settings' } },
            {
              name: 'all-in-one',
              projected: {
                sources: [
                  { secret: { name: 'db-creds', items: [{ key: 'username', path: 'db/user' }] } },
                  {
                    configMap: { name: 'settings', items: [{ key: 'config', path: 'app/config' }] },
                  },
                ],
              },
            },
          ],
        }}
      />,
    );

    const [tolerations, volumes, configMapVolumes, projectedVolumes] = screen.getAllByRole('grid');
    expect(
      within(tolerations).getByRole('columnheader', { name: 'Toleration Seconds' }),
    ).toBeInTheDocument();
    const defaultToleration = within(tolerations).getByRole('row', { name: /not-ready/ });
    expect(
      within(defaultToleration)
        .getAllByRole('cell')
        .map((cell) => cell.textContent),
    ).toEqual(['node.kubernetes.io/not-ready', 'Exists', '', 'NoExecute', '300']);

    expect(within(volumes).getByRole('columnheader', { name: 'Medium' })).toBeInTheDocument();
    expect(within(volumes).getByRole('columnheader', { name: 'Size Limit' })).toBeInTheDocument();
    const cacheVolume = within(volumes).getByRole('row', { name: /cache/ });
    expect(
      within(cacheVolume)
        .getAllByRole('cell')
        .map((cell) => cell.textContent),
    ).toEqual(['cache', '"Memory"', '"16Mi"']);

    expect(
      within(configMapVolumes).getByRole('columnheader', { name: 'Name' }),
    ).toBeInTheDocument();
    expect(
      within(configMapVolumes).getByRole('columnheader', { name: 'Source Name' }),
    ).toBeInTheDocument();
    const configVolume = within(configMapVolumes).getByRole('row', { name: /app-config/ });
    expect(
      within(configVolume)
        .getAllByRole('cell')
        .map((cell) => cell.textContent),
    ).toEqual(['app-config', '"settings"']);

    const projected = within(projectedVolumes).getByRole('row', { name: /all-in-one/ });
    expect(
      within(projectedVolumes).getByRole('columnheader', { name: 'Projections' }),
    ).toBeVisible();
    const [, projections] = within(projected).getAllByRole('cell');
    expect(JSON.parse(projections.textContent!)).toEqual([
      { secret: { name: 'db-creds', items: [{ key: 'username', path: 'db/user' }] } },
      { configMap: { name: 'settings', items: [{ key: 'config', path: 'app/config' }] } },
    ]);
  });

  it.each(['containers', 'initContainers'])(
    'matches %s by name and preserves environment sources and diagnostics',
    async (section) => {
      const user = userEvent.setup();
      renderWithTheme(
        <ResourceDetailFormatData
          data={{
            [section]: {
              spec: [
                { name: 'pending' },
                {
                  name: 'web',
                  envFrom: [
                    { prefix: 'APP_', configMapRef: { name: 'app-settings' } },
                    { prefix: 'DB_', secretRef: { name: 'db-secrets', optional: true } },
                  ],
                  volumeMounts: [
                    { name: 'cache', mountPath: '/var/cache/app', subPath: 'cache-data' },
                    { name: 'logs', mountPath: '/var/log/app', subPathExpr: 'logs/$(POD_NAME)' },
                  ],
                  env: [
                    { name: 'MODE', value: 'release' },
                    {
                      name: 'NODE',
                      valueFrom: { fieldRef: { apiVersion: 'v1', fieldPath: 'spec.nodeName' } },
                    },
                    {
                      name: 'TOKEN',
                      valueFrom: {
                        secretKeyRef: { name: 'app-secret', key: 'token', optional: false },
                      },
                    },
                    {
                      name: 'CONFIG',
                      valueFrom: { configMapKeyRef: { name: 'app-config', key: 'settings' } },
                    },
                    {
                      name: 'MEMORY',
                      valueFrom: {
                        resourceFieldRef: {
                          containerName: 'web',
                          resource: 'limits.memory',
                          divisor: '1Mi',
                        },
                      },
                    },
                    {
                      name: 'FILE',
                      valueFrom: {
                        fileKeyRef: { volumeName: 'config', path: 'app.env', key: 'PORT' },
                      },
                    },
                  ],
                },
                { name: 'agent' },
                { name: 'finished' },
              ],
              status: [
                {
                  name: 'agent',
                  state: { waiting: { reason: 'ImagePullBackOff', message: 'Image pull failed' } },
                  restartCount: 0,
                  containerID: 'containerd://agent',
                },
                {
                  name: 'finished',
                  state: {
                    terminated: { reason: 'Completed', message: 'Job finished', exitCode: 0 },
                  },
                },
                {
                  name: 'web',
                  state: { running: {} },
                  ready: false,
                  started: false,
                  lastState: { terminated: { reason: 'OOMKilled', exitCode: 137 } },
                  restartCount: 7,
                  containerID: 'containerd://web',
                  imageID: 'registry.example/web@sha256:01234',
                },
              ],
            },
          }}
        />,
      );

      await user.click(screen.getByText('pending'));
      expect(screen.getByText('Unknown')).toBeInTheDocument();
      expect(screen.queryByText('containerd://agent')).not.toBeInTheDocument();
      expect(screen.queryByText('Total Restarts')).not.toBeInTheDocument();
      expect(screen.queryByText('Ready:')).not.toBeInTheDocument();
      expect(screen.queryByText('Started:')).not.toBeInTheDocument();

      await user.click(screen.getByText('web'));
      expect(screen.getByText('Running')).toBeInTheDocument();
      expect(screen.getByText('Ready:').parentElement).toHaveTextContent(/Ready:\s*FALSE/);
      expect(screen.getByText('Started:').parentElement).toHaveTextContent(/Started:\s*FALSE/);
      expect(screen.getByText('7')).toBeInTheDocument();
      expect(screen.getByText('containerd://web')).toBeInTheDocument();
      expect(screen.getByText('registry.example/web@sha256:01234')).toBeVisible();
      expect(screen.getByText('app-settings')).toBeVisible();
      expect(screen.getByText('APP_')).toBeVisible();
      expect(screen.getByText('db-secrets')).toBeVisible();
      expect(screen.getByText('DB_')).toBeVisible();
      expect(screen.getByText('cache-data')).toBeVisible();
      expect(screen.getByText('logs/$(POD_NAME)')).toBeVisible();
      expect(screen.queryByText('containerd://agent')).not.toBeInTheDocument();
      expect(screen.getByText('Previous State')).toBeInTheDocument();
      expect(screen.getByText('OOMKilled')).toBeInTheDocument();
      expect(screen.getByText('137')).toBeInTheDocument();
      expect(screen.getByText(/MODE:release/)).toBeInTheDocument();
      expect(
        screen.getByText(/fieldRef\(apiVersion: v1, fieldPath: spec\.nodeName\)/),
      ).toBeInTheDocument();
      expect(
        screen.getByText(/secretKeyRef\(name: app-secret, key: token, optional: false\)/),
      ).toBeInTheDocument();
      expect(
        screen.getByText(/configMapKeyRef\(name: app-config, key: settings\)/),
      ).toBeInTheDocument();
      expect(
        screen.getByText(
          /resourceFieldRef\(containerName: web, resource: limits\.memory, divisor: 1Mi\)/,
        ),
      ).toBeInTheDocument();
      expect(
        screen.getByText(/fileKeyRef\(volumeName: config, path: app\.env, key: PORT\)/),
      ).toBeInTheDocument();

      await user.click(screen.getByText('agent'));
      expect(screen.getByText('Waiting')).toBeInTheDocument();
      expect(screen.getByText('containerd://agent')).toBeInTheDocument();
      expect(screen.getByText('ImagePullBackOff')).toBeInTheDocument();
      expect(screen.getByText('Image pull failed')).toBeInTheDocument();
      expect(screen.getAllByText('Total Restarts')).toHaveLength(2);
      expect(screen.getByText('0')).toBeVisible();

      await user.click(screen.getByText('finished'));
      expect(screen.getByText('Terminated')).toBeInTheDocument();
      expect(screen.getByText('Completed')).toBeInTheDocument();
      expect(screen.getByText('Job finished')).toBeInTheDocument();
      expect(screen.getAllByText('0')).toHaveLength(2);
    },
  );

  it('safely copies formatted values when the clipboard is available and handles failed writes', () => {
    const clipboard = Object.getOwnPropertyDescriptor(navigator, 'clipboard');
    const writeText = vi
      .fn()
      .mockResolvedValueOnce(undefined)
      .mockRejectedValueOnce(new Error('Denied'));

    renderWithTheme(
      <ResourceDetailFormatData
        data={{
          containers: { spec: [{ name: 'web', command: ['/bin/sh'] }], status: [] },
          initContainers: { spec: [{ name: 'setup', args: ['--configure'] }], status: [] },
        }}
      />,
    );
    fireEvent.click(screen.getByText('web'));
    fireEvent.click(screen.getByText('setup'));

    const copy = (text: string) => {
      const codeRow = screen.getByText(text).parentElement!;
      fireEvent.click(within(codeRow).getByRole('button'));
    };

    try {
      Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } });
      copy('/bin/sh');
      copy('--configure');
      expect(writeText.mock.calls).toEqual([['/bin/sh'], ['--configure']]);

      Object.defineProperty(navigator, 'clipboard', { configurable: true, value: undefined });
      copy('/bin/sh');
      copy('--configure');
      expect(screen.getByText('/bin/sh')).toBeInTheDocument();
      expect(screen.getByText('--configure')).toBeInTheDocument();
    } finally {
      if (clipboard) Object.defineProperty(navigator, 'clipboard', clipboard);
      else Reflect.deleteProperty(navigator, 'clipboard');
    }
  });

  // Renders resource deeplinks and pushes the expected shallow query route when clicked
  it('navigates when a resource deeplink is clicked', async () => {
    const user = userEvent.setup();
    const push = vi.fn();

    renderWithTheme(
      <ResourceDetailFormatData
        data={{
          deeplinks: {
            links: [{ label: 'Namespace', namespace: 'kube-system' }],
            router: { pathname: '/', push },
          },
        }}
      />,
    );

    await user.click(screen.getByText('kube-system'));

    expect(push).toHaveBeenCalledWith(
      {
        pathname: '/',
        query: {
          resourceCategory: 'Namespace',
          resourceName: 'kube-system',
        },
      },
      undefined,
      { shallow: true },
    );
  });
});
