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
    expect(screen.getByText('MemoryPressure')).toBeInTheDocument();
    expect(screen.getByText('DiskPressure')).toBeInTheDocument();
    expect(screen.getByText('Ready')).toBeInTheDocument();

    expect(screen.getByText('Annotations')).toBeInTheDocument();
    expect(screen.getByText('node.alpha.kubernetes.io/ttl=0')).toBeInTheDocument();
    expect(
      screen.getByText('volumes.kubernetes.io/controller-managed-attach-detach=true'),
    ).toBeInTheDocument();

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
    const osLabel = screen.getByText('kubernetes.io/os=linux');
    expect(osLabel).toBeInTheDocument();
    expect(screen.getByText('kubernetes.io/arch=amd64')).toBeInTheDocument();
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

  it('calculates resource usage across Kubernetes quantity units', async () => {
    renderWithTheme(
      <ResourceDetailFormatData
        data={{
          usage: {
            capacity: { cpu: '2', memory: '2Gi', 'ephemeral-storage': '4G' },
            allocatable: { cpu: '1500000u', memory: '1536Mi', 'ephemeral-storage': '3e9' },
          },
        }}
      />,
    );

    expect(screen.getByText('Resource Usage')).toBeInTheDocument();
    expect(await screen.findAllByText('25%')).toHaveLength(3);
  });

  it.each([
    { capacity: { cpu: '2', memory: '2Gi' }, allocatable: { cpu: '1', memory: '1Gi' } },
    {
      capacity: { cpu: '0', memory: '2Gi', 'ephemeral-storage': '2Gi' },
      allocatable: { cpu: '0', memory: '1Gi', 'ephemeral-storage': '1Gi' },
    },
    {
      capacity: { cpu: '2', memory: '2Gi', 'ephemeral-storage': '2Gi' },
      allocatable: { cpu: '1', memory: '1Gi', 'ephemeral-storage': 'unavailable' },
    },
  ])('keeps other Node sections visible when usage cannot be calculated', (usage) => {
    renderWithTheme(
      <ResourceDetailFormatData
        data={{
          usage,
          conditions: ['Ready'],
          annotations: ['node.alpha.kubernetes.io/ttl=0'],
          totalCapacity: usage.capacity,
          totalAllocatable: usage.allocatable,
        }}
      />,
    );

    expect(screen.queryByText('Resource Usage')).not.toBeInTheDocument();
    expect(screen.getByText('Ready')).toBeInTheDocument();
    expect(screen.getByText('node.alpha.kubernetes.io/ttl=0')).toBeInTheDocument();
    expect(screen.getAllByRole('grid')).toHaveLength(2);
  });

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
          ],
        }}
      />,
    );

    const [tolerations, volumes] = screen.getAllByRole('grid');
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
  });

  it.each(['containers', 'initContainers'])(
    'matches %s by name and preserves environment sources',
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
              ],
              status: [
                { name: 'agent', state: { waiting: {} }, containerID: 'containerd://agent' },
                {
                  name: 'web',
                  state: { running: {} },
                  restartCount: 7,
                  containerID: 'containerd://web',
                },
              ],
            },
          }}
        />,
      );

      await user.click(screen.getByText('pending'));
      expect(screen.getByText('Unknown')).toBeInTheDocument();
      expect(screen.queryByText('containerd://agent')).not.toBeInTheDocument();

      await user.click(screen.getByText('web'));
      expect(screen.getByText('Running')).toBeInTheDocument();
      expect(screen.getByText('7')).toBeInTheDocument();
      expect(screen.getByText('containerd://web')).toBeInTheDocument();
      expect(screen.queryByText('containerd://agent')).not.toBeInTheDocument();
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
          configData: { script: '/bin/configure' },
          commands: { command: '/bin/start' },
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
      copy('/bin/configure');
      copy('/bin/start');
      expect(writeText.mock.calls).toEqual([
        ['/bin/sh'],
        ['--configure'],
        ['/bin/configure'],
        ['/bin/start'],
      ]);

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
