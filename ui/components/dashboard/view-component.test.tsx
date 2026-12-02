import React from 'react';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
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
