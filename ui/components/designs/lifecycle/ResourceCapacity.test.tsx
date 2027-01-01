import React from 'react';
import { fireEvent, render, screen, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { ResourceCapacity, ResourceCapacityPreview } from './ResourceCapacity';

vi.mock('@sistent/sistent', async () => {
  const actual = await vi.importActual('@sistent/sistent');
  return {
    ...actual,
    useTheme: () => ({
      palette: {
        mode: 'dark',
        primary: { main: '#00B39F' },
        success: { main: '#4caf50' },
        warning: { main: '#ff9800' },
        error: { main: '#f44336' },
        text: { primary: '#fff', secondary: '#aaa' },
        divider: '#333',
        background: { default: '#121212', paper: '#1e1e1e' },
      },
      shape: { borderRadius: 4 },
    }),
  };
});

vi.mock('@/theme', () => ({
  alpha: (color: string, opacity: number) => `rgba(${color}, ${opacity})`,
  useTheme: () => ({
    palette: {
      mode: 'dark',
      primary: { main: '#00B39F' },
      success: { main: '#4caf50' },
      warning: { main: '#ff9800' },
      error: { main: '#f44336' },
      text: { primary: '#fff', secondary: '#aaa' },
      divider: '#333',
      background: { default: '#121212', paper: '#1e1e1e' },
    },
    shape: { borderRadius: 4 },
  }),
}));

describe('ResourceCapacity Component', () => {
  const sampleCapacityPreview: ResourceCapacityPreview = {
    clusterId: 'cluster-dev',
    clusterName: 'dev-cluster',
    workloadCount: 3,
    estimatedPods: 7,
    cpu: {
      requiredFormatted: '7.5 cores',
      availableFormatted: '6 cores',
      differenceFormatted: '1.5 cores above estimated availability',
      requiredValue: 7500,
      availableValue: 6000,
      percentage: 125,
      status: 'over_capacity',
      isUnknown: false,
    },
    memory: {
      requiredFormatted: '12 GiB',
      availableFormatted: '16 GiB',
      differenceFormatted: '4 GiB estimated headroom',
      requiredValue: 12884901888,
      availableValue: 17179869184,
      percentage: 75,
      status: 'within_capacity',
      isUnknown: false,
    },
    workloads: [
      {
        name: 'frontend',
        kind: 'Deployment',
        replicas: 3,
        cpuRequest: '500m',
        memoryRequest: '512Mi',
        estimate: 'likely_to_fit',
      },
      {
        name: 'backend',
        kind: 'Deployment',
        replicas: 3,
        cpuRequest: '1.5 cores',
        memoryRequest: '2Gi',
        estimate: 'review',
      },
      {
        name: 'postgres',
        kind: 'StatefulSet',
        replicas: 1,
        cpuRequest: '2 cores',
        memoryRequest: '4Gi',
        estimate: 'likely_to_fit',
      },
    ],
    warnings: ['backend: container requests missing, flagged for review'],
    status: 'over_capacity',
  };

  it('renders fallback notice and refresh control when no capacity preview data is present', () => {
    const onRefreshMock = vi.fn();
    render(<ResourceCapacity resourceCapacity={undefined} onRefresh={onRefreshMock} />);
    expect(screen.getByText('Cluster Capacity Unavailable')).toBeInTheDocument();

    const refreshBtn = screen.getByTestId('btn-refresh-capacity');
    fireEvent.click(refreshBtn);
    expect(onRefreshMock).toHaveBeenCalledTimes(1);
  });

  it('renders top summary metrics correctly', () => {
    render(<ResourceCapacity resourceCapacity={sampleCapacityPreview} />);

    expect(screen.getByTestId('metric-workload-count')).toHaveTextContent('3');
    expect(screen.getByTestId('metric-pod-count')).toHaveTextContent('7');
    expect(screen.getByTestId('metric-cluster-name')).toHaveTextContent('dev-cluster');
  });

  it('renders CPU and Memory capacity cards with percentages and differences', () => {
    render(<ResourceCapacity resourceCapacity={sampleCapacityPreview} />);

    // CPU card
    expect(screen.getByTestId('cpu-required-value')).toHaveTextContent('7.5 cores');
    expect(screen.getByTestId('cpu-available-value')).toHaveTextContent(
      'Estimated available: 6 cores',
    );
    expect(screen.getByTestId('cpu-percentage')).toHaveTextContent('125%');
    expect(screen.getByTestId('cpu-difference')).toHaveTextContent(
      '1.5 cores above estimated availability',
    );
    expect(screen.getByTestId('chip-cpu-status')).toHaveTextContent('Over capacity');

    // Memory card
    expect(screen.getByTestId('memory-required-value')).toHaveTextContent('12 GiB');
    expect(screen.getByTestId('memory-available-value')).toHaveTextContent(
      'Estimated available: 16 GiB',
    );
    expect(screen.getByTestId('memory-percentage')).toHaveTextContent('75%');
    expect(screen.getByTestId('memory-difference')).toHaveTextContent('4 GiB estimated headroom');
    expect(screen.getByTestId('chip-memory-status')).toHaveTextContent('Within capacity');
  });

  it('renders all workloads in the scheduling estimate table', () => {
    render(<ResourceCapacity resourceCapacity={sampleCapacityPreview} />);

    expect(screen.getByText('frontend')).toBeInTheDocument();
    expect(screen.getByText('backend')).toBeInTheDocument();
    expect(screen.getByText('postgres')).toBeInTheDocument();

    expect(screen.getAllByText('Likely to fit').length).toBeGreaterThanOrEqual(2);
    expect(screen.getByText('Review')).toBeInTheDocument();
  });

  it('supports cluster-keyed dictionary payloads and switching between clusters', () => {
    const prodPreview: ResourceCapacityPreview = {
      clusterId: 'cluster-prod',
      clusterName: 'prod-cluster',
      workloadCount: 2,
      estimatedPods: 10,
      cpu: {
        requiredFormatted: '2 cores',
        availableFormatted: '16 cores',
        differenceFormatted: '14 cores estimated headroom',
        percentage: 13,
        status: 'within_capacity',
      },
      workloads: [
        {
          name: 'api-gateway',
          kind: 'Deployment',
          replicas: 10,
          cpuRequest: '200m',
          memoryRequest: '256Mi',
          estimate: 'likely_to_fit',
        },
      ],
      status: 'within_capacity',
    };

    const clusterMap: Record<string, ResourceCapacityPreview> = {
      'cluster-dev': sampleCapacityPreview,
      'cluster-prod': prodPreview,
    };

    render(<ResourceCapacity resourceCapacity={clusterMap} />);

    expect(screen.getByTestId('metric-cluster-name')).toHaveTextContent('dev-cluster');
    expect(screen.getByTestId('metric-pod-count')).toHaveTextContent('7');

    fireEvent.click(screen.getByRole('button', { name: 'prod-cluster' }));

    expect(screen.getByTestId('metric-cluster-name')).toHaveTextContent('prod-cluster');
    expect(screen.getByTestId('metric-pod-count')).toHaveTextContent('10');
    expect(screen.getByText('api-gateway')).toBeInTheDocument();
  });

  it('recognizes single-cluster previews that contain only memory, status, or warnings', () => {
    const partialSinglePreview: ResourceCapacityPreview = {
      memory: {
        requiredFormatted: '4 GiB',
        availableFormatted: '8 GiB',
        differenceFormatted: '4 GiB estimated headroom',
        percentage: 50,
        status: 'within_capacity',
      },
      warnings: ['CPU telemetry unavailable'],
      status: 'within_capacity',
    };

    render(<ResourceCapacity resourceCapacity={partialSinglePreview} />);

    expect(screen.getByTestId('resource-capacity-container')).toBeInTheDocument();
    expect(screen.getByTestId('memory-required-value')).toHaveTextContent('4 GiB');
    expect(screen.getByText(/CPU telemetry unavailable/)).toBeInTheDocument();
  });

  it('renders unknown metrics neutrally without green bars and handles StatusUnknown explicitly', () => {
    const unknownPreview: ResourceCapacityPreview = {
      clusterId: 'c-unknown',
      clusterName: 'unsynced-cluster',
      workloadCount: 1,
      estimatedPods: 2,
      cpu: {
        requiredFormatted: '1 core',
        availableFormatted: '',
        differenceFormatted: 'Cluster node data unavailable',
        percentage: 0,
        status: 'unknown',
        isUnknown: true,
      },
      memory: {
        requiredFormatted: '2 GiB',
        availableFormatted: '0 GiB',
        differenceFormatted: '2 GiB above estimated availability',
        percentage: 100,
        status: 'over_capacity',
        isUnknown: false,
      },
      workloads: [],
      status: 'StatusUnknown',
    };

    render(<ResourceCapacity resourceCapacity={unknownPreview} />);

    expect(screen.getByTestId('status-unknown-notice')).toBeInTheDocument();
    expect(screen.getByTestId('cpu-available-value')).toHaveTextContent(
      'Estimated available: Unavailable',
    );
    expect(screen.getByTestId('chip-cpu-status')).toHaveTextContent('Unknown');
    expect(screen.queryByTestId('cpu-percentage')).not.toBeInTheDocument();
    expect(
      within(screen.getByTestId('cpu-difference')).queryByTestId('CheckIcon'),
    ).not.toBeInTheDocument();

    // Known zero measurement must remain distinct from Unknown
    expect(screen.getByTestId('memory-available-value')).toHaveTextContent(
      'Estimated available: 0 GiB',
    );
    expect(screen.getByTestId('memory-percentage')).toHaveTextContent('100%');
  });

  it('triggers onRefresh callback when refresh button is clicked', () => {
    const onRefreshMock = vi.fn();
    render(<ResourceCapacity resourceCapacity={sampleCapacityPreview} onRefresh={onRefreshMock} />);

    const refreshBtn = screen.getByTestId('btn-refresh-capacity');
    fireEvent.click(refreshBtn);
    expect(onRefreshMock).toHaveBeenCalledTimes(1);
  });

  it('triggers onContinueDeployment callback when continue button is clicked', () => {
    const onContinueMock = vi.fn();
    render(
      <ResourceCapacity
        resourceCapacity={sampleCapacityPreview}
        onContinueDeployment={onContinueMock}
      />,
    );

    const continueBtn = screen.getByTestId('btn-continue-deployment');
    fireEvent.click(continueBtn);
    expect(onContinueMock).toHaveBeenCalledTimes(1);
  });
});
