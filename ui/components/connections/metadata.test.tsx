import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import FormatConnectionMetadata from './metadata';

const pingKubernetes = vi.fn();
const pingMesheryOperator = vi.fn();
const pingMeshSync = vi.fn();
const pingNats = vi.fn();
const getControllerStatesByConnectionID = vi.fn();
const openConsole = vi.fn();
const probeCapabilities = vi.fn();

vi.mock('@sistent/sistent', () => {
  const styled = (Component) => () => {
    const StyledComponent = ({ children, ...props }) => (
      <Component {...props}>{children}</Component>
    );
    StyledComponent.displayName = 'StyledSistentMock';
    return StyledComponent;
  };

  return {
    Grid2: ({ children }) => <div>{children}</div>,
    List: ({ children }) => <div>{children}</div>,
    ListItem: ({ children }) => <div>{children}</div>,
    ListItemText: ({ primary, secondary }) => (
      <div>
        <span>{primary}</span>
        <span>{secondary}</span>
      </div>
    ),
    InfoIcon: () => <svg data-testid="info-icon" />,
    ArticleIcon: () => <svg />,
    IconButton: ({ children, onClick, disabled, ...props }) => (
      <button type="button" aria-label={props['aria-label']} disabled={disabled} onClick={onClick}>
        {children}
      </button>
    ),
    Tooltip: ({ children }) => <>{children}</>,
    EventBus: class {
      publish() {}
      subscribe() {}
      on() {
        return { subscribe() {} };
      }
    },
    Box: ({ children }) => <div>{children}</div>,
    Typography: ({ children }) => <span>{children}</span>,
    styled,
    createTheme: () => ({
      breakpoints: {
        up: () => 'up',
        down: () => 'down',
      },
    }),
    useTheme: () => ({
      palette: { background: { card: 'black' }, text: { tertiary: 'gray' } },
    }),
  };
});

vi.mock('css/icons.styles', () => ({
  iconMedium: {},
  iconSmall: {},
}));

vi.mock('../../utils/utils', () => ({
  formatToTitleCase: (value) => value,
}));

vi.mock('../data-formatter', () => ({
  FormatId: ({ id }) => <span>{id}</span>,
  FormatStructuredData: ({ data }) => (
    <div data-testid="structured-data">{JSON.stringify(data || {})}</div>
  ),
  FormattedDate: ({ date }) => <span>{String(date)}</span>,
  KeyValue: ({ Key, Value }) => (
    <div>
      <span>{Key}</span>
      <span>{Value}</span>
    </div>
  ),
  Link: ({ href, title }) => <a href={href}>{title}</a>,
  createColumnUiSchema: ({ metadata }) => ({ fields: Object.keys(metadata || {}) }),
}));

vi.mock('@/utils/hooks/useKubernetesHook', () => ({
  default: () => pingKubernetes,
  useControllerStatus: () => ({ getControllerStatesByConnectionID }),
  useMesheryOperator: () => ({ ping: pingMesheryOperator }),
  useMeshsSyncController: () => ({ ping: pingMeshSync }),
  useNatsController: () => ({ ping: pingNats }),
}));

// ControllerDiagnosticsSection calls this RTK Query hook, which needs a Redux
// <Provider>. Stub it so the metadata component renders without a store.
const getControllerDiagnostics = vi.fn();
const getBrokerStatus = vi.fn();

vi.mock('@/rtk-query/connection', () => ({
  useGetControllerDiagnosticsQuery: () => getControllerDiagnostics(),
  useGetBrokerStatusQuery: () => getBrokerStatus(),
}));

vi.mock('@/components/console/ConsoleProvider', () => ({
  useConsole: () => ({ openConsole }),
}));

vi.mock('@meshery/schemas/mesheryApi', () => ({
  useLazyGetConsoleCapabilitiesQuery: () => [probeCapabilities],
}));

vi.mock('./ConnectionChip', () => ({
  TooltipWrappedConnectionChip: ({ title, handlePing, disabled, iconSrc, tooltip }) => (
    <button
      disabled={disabled}
      onClick={handlePing}
      data-icon-src={iconSrc || ''}
      data-tooltip={tooltip}
      type="button"
    >
      {String(title)}
    </button>
  ),
}));

vi.mock('./styles', () => ({
  ColumnWrapper: ({ children }) => <div>{children}</div>,
  ContentContainer: ({ children }) => <div>{children}</div>,
  OperationButton: ({ children }) => <div>{children}</div>,
  FormatterWrapper: ({ children }) => <div>{children}</div>,
}));

describe('FormatConnectionMetadata', () => {
  beforeEach(() => {
    pingKubernetes.mockReset();
    pingMesheryOperator.mockReset();
    pingMeshSync.mockReset();
    pingNats.mockReset();
    getControllerStatesByConnectionID.mockReset();
    openConsole.mockReset();
    probeCapabilities.mockReset();
    probeCapabilities.mockResolvedValue({ data: { logs: true } });
    getControllerDiagnostics.mockReset();
    getControllerDiagnostics.mockReturnValue({
      data: { diagnostics: [] },
      isFetching: false,
      refetch: vi.fn(),
    });
    getBrokerStatus.mockReset();
    getBrokerStatus.mockReturnValue({ data: undefined });
    getControllerStatesByConnectionID.mockReturnValue({
      operatorState: 'DEPLOYED',
      meshSyncState: 'CONNECTED',
      natsState: 'RUNNING',
      operatorVersion: 'v1.0.0',
      meshSyncVersion: 'v2.0.0',
      natsVersion: 'v3.0.0',
    });
  });

  it('wires kubernetes metadata chips to the correct ping handlers', () => {
    render(
      <FormatConnectionMetadata
        meshsyncControllerState={{}}
        connection={{
          id: 'connection-1',
          kind: 'kubernetes',
          status: 'connected',
          metadata: {
            name: 'cluster-a',
            server: 'https://cluster-a.local',
            meshsync_deployment_mode: 'operator',
          },
        }}
      />,
    );

    fireEvent.click(screen.getByRole('button', { name: 'cluster-a' }));
    fireEvent.click(screen.getByRole('button', { name: 'Operator' }));
    fireEvent.click(screen.getByRole('button', { name: 'MeshSync' }));
    fireEvent.click(screen.getByRole('button', { name: 'BROKER' }));

    expect(pingKubernetes).toHaveBeenCalledWith(
      'cluster-a',
      'https://cluster-a.local',
      'connection-1',
    );
    expect(pingMesheryOperator).toHaveBeenCalledWith({ connectionID: 'connection-1' });
    expect(pingMeshSync).toHaveBeenCalledWith({ connectionID: 'connection-1' });
    expect(pingNats).toHaveBeenCalledWith({ connectionID: 'connection-1' });
  });

  it('uses connection.kindLogo or connectionMetadataState for the kubernetes connection chip', () => {
    const baseConnection = {
      id: 'connection-1',
      kind: 'kubernetes',
      status: 'connected',
      metadata: {
        name: 'cluster-a',
        server: 'https://cluster-a.local',
        meshsync_deployment_mode: 'operator',
      },
    };

    const { rerender } = render(
      <FormatConnectionMetadata
        meshsyncControllerState={{}}
        connection={{ ...baseConnection, kindLogo: 'static/img/from-row.svg' }}
        connectionMetadataState={{ kubernetes: { icon: 'static/img/from-def.svg' } }}
      />,
    );
    expect(screen.getByRole('button', { name: 'cluster-a' })).toHaveAttribute(
      'data-icon-src',
      '/static/img/from-row.svg',
    );

    rerender(
      <FormatConnectionMetadata
        meshsyncControllerState={{}}
        connection={baseConnection}
        connectionMetadataState={{ kubernetes: { icon: 'static/img/from-def.svg' } }}
      />,
    );
    expect(screen.getByRole('button', { name: 'cluster-a' })).toHaveAttribute(
      'data-icon-src',
      '/static/img/from-def.svg',
    );

    rerender(<FormatConnectionMetadata meshsyncControllerState={{}} connection={baseConnection} />);
    expect(screen.getByRole('button', { name: 'cluster-a' })).toHaveAttribute(
      'data-icon-src',
      '/static/img/integrations/kubernetes.svg',
    );
  });

  const kubernetesConnection = (mode = 'operator') => ({
    id: 'connection-1',
    kind: 'kubernetes',
    status: 'connected',
    metadata: {
      name: 'cluster-a',
      server: 'https://cluster-a.local',
      meshsync_deployment_mode: mode,
    },
  });

  it('opens a log console on the operator and MeshSync workloads', async () => {
    render(
      <FormatConnectionMetadata meshsyncControllerState={{}} connection={kubernetesConnection()} />,
    );

    fireEvent.click(screen.getByRole('button', { name: 'View Operator logs' }));
    fireEvent.click(screen.getByRole('button', { name: 'View MeshSync logs' }));

    await waitFor(() => expect(openConsole).toHaveBeenCalledTimes(2));
    expect(openConsole).toHaveBeenCalledWith({
      connectionId: 'connection-1',
      kind: 'logs',
      target: { resource: 'deployment', namespace: 'meshery', name: 'meshery-operator' },
    });
    expect(openConsole).toHaveBeenCalledWith({
      connectionId: 'connection-1',
      kind: 'logs',
      target: { resource: 'deployment', namespace: 'meshery', name: 'meshery-meshsync' },
    });
    // Single-named workloads need no probe; the panel resolves their capabilities.
    expect(probeCapabilities).not.toHaveBeenCalled();
  });

  it('opens broker logs on the legacy StatefulSet when meshery-nats does not exist', async () => {
    probeCapabilities
      .mockResolvedValueOnce({ error: { status: 404 } })
      .mockResolvedValueOnce({ data: { logs: true } });

    render(
      <FormatConnectionMetadata meshsyncControllerState={{}} connection={kubernetesConnection()} />,
    );
    fireEvent.click(screen.getByRole('button', { name: 'View Broker logs' }));

    await waitFor(() => expect(openConsole).toHaveBeenCalledTimes(1));
    expect(probeCapabilities).toHaveBeenNthCalledWith(1, {
      connectionId: 'connection-1',
      resource: 'statefulset',
      namespace: 'meshery',
      name: 'meshery-nats',
    });
    expect(openConsole).toHaveBeenCalledWith({
      connectionId: 'connection-1',
      kind: 'logs',
      target: { resource: 'statefulset', namespace: 'meshery', name: 'meshery-broker' },
    });
  });

  it('still opens the broker console when the capabilities probe rejects', async () => {
    probeCapabilities.mockRejectedValueOnce(new Error('network down'));

    render(
      <FormatConnectionMetadata meshsyncControllerState={{}} connection={kubernetesConnection()} />,
    );
    fireEvent.click(screen.getByRole('button', { name: 'View Broker logs' }));

    await waitFor(() => expect(openConsole).toHaveBeenCalledTimes(1));
    // A rejection is not a not-found answer, so the search stays on meshery-nats
    // and the panel is left to report the failure.
    expect(probeCapabilities).toHaveBeenCalledTimes(1);
    expect(openConsole).toHaveBeenCalledWith({
      connectionId: 'connection-1',
      kind: 'logs',
      target: { resource: 'statefulset', namespace: 'meshery', name: 'meshery-nats' },
    });
  });

  it.each(['DISABLED', 'UNDEPLOYED', 'NOTDEPLOYED'])(
    'labels the broker chip Not Available when the broker is %s',
    (natsState) => {
      getControllerStatesByConnectionID.mockReturnValue({
        operatorState: 'DEPLOYED',
        meshSyncState: 'CONNECTED',
        natsState,
      });
      render(
        <FormatConnectionMetadata
          meshsyncControllerState={{}}
          connection={kubernetesConnection()}
        />,
      );

      expect(screen.getByRole('button', { name: 'BROKER' })).toHaveAttribute(
        'data-tooltip',
        'Not Available',
      );
    },
  );

  it.each(['DISABLED', 'UNDEPLOYED', 'NOTDEPLOYED'])(
    'labels the MeshSync chip Not Available when MeshSync is %s',
    (meshSyncState) => {
      getControllerStatesByConnectionID.mockReturnValue({
        operatorState: 'DEPLOYED',
        meshSyncState,
        natsState: 'CONNECTED',
      });
      render(
        <FormatConnectionMetadata
          meshsyncControllerState={{}}
          connection={kubernetesConnection()}
        />,
      );

      expect(screen.getByRole('button', { name: 'MeshSync' })).toHaveAttribute(
        'data-tooltip',
        'Not Available',
      );
    },
  );

  it('offers to ping a running MeshSync', () => {
    render(
      <FormatConnectionMetadata meshsyncControllerState={{}} connection={kubernetesConnection()} />,
    );

    expect(screen.getByRole('button', { name: 'MeshSync' })).toHaveAttribute(
      'data-tooltip',
      'Ping MeshSync',
    );
  });

  it('offers to reconnect a running broker', () => {
    render(
      <FormatConnectionMetadata meshsyncControllerState={{}} connection={kubernetesConnection()} />,
    );

    expect(screen.getByRole('button', { name: 'BROKER' })).toHaveAttribute(
      'data-tooltip',
      'Reconnect NATS',
    );
  });

  it('offers no controller logs for a controller that is not deployed', () => {
    getControllerStatesByConnectionID.mockReturnValue({
      operatorState: 'UNDEPLOYED',
      meshSyncState: 'DISABLED',
      natsState: 'RUNNING',
    });
    render(
      <FormatConnectionMetadata meshsyncControllerState={{}} connection={kubernetesConnection()} />,
    );

    expect(screen.queryByRole('button', { name: 'View Operator logs' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'View MeshSync logs' })).toBeNull();
    expect(screen.getByRole('button', { name: 'View Broker logs' })).toBeInTheDocument();
  });

  it('offers no controller logs in embedded MeshSync mode', () => {
    render(
      <FormatConnectionMetadata
        meshsyncControllerState={{}}
        connection={kubernetesConnection('embedded')}
      />,
    );

    expect(screen.queryByRole('button', { name: /logs$/ })).toBeNull();
  });

  it('renders the well-known meshery server fields as labeled key-values', () => {
    render(
      <FormatConnectionMetadata
        connection={{
          kind: 'meshery',
          createdAt: '2026-05-08T10:00:00Z',
          updatedAt: '2026-05-09T10:00:00Z',
          metadata: {
            serverId: 'server-uuid-1',
            serverVersion: 'v0.9.0',
            serverBuildSha: 'abc1234',
            serverLocation: 'https://meshery.local:9081',
          },
        }}
      />,
    );

    expect(screen.getByText('Server ID')).toBeInTheDocument();
    expect(screen.getByText('server-uuid-1')).toBeInTheDocument();
    expect(screen.getByText('Server Version')).toBeInTheDocument();
    expect(screen.getByText('v0.9.0')).toBeInTheDocument();
    expect(screen.getByText('Server Build SHA')).toBeInTheDocument();
    expect(screen.getByText('abc1234')).toBeInTheDocument();
    expect(screen.getByText('Server Location')).toBeInTheDocument();
    // The location renders as a real, navigable link.
    expect(screen.getByRole('link', { name: 'https://meshery.local:9081' })).toHaveAttribute(
      'href',
      'https://meshery.local:9081',
    );
    expect(screen.getByText('Discovered At')).toBeInTheDocument();
    expect(screen.getByText('Updated At')).toBeInTheDocument();
    // Only well-known fields are present, so the generic fallback is omitted.
    expect(screen.queryByTestId('structured-data')).not.toBeInTheDocument();
  });

  it('tolerates snake_case metadata from older meshery connection records', () => {
    render(
      <FormatConnectionMetadata
        connection={{
          kind: 'meshery',
          metadata: {
            server_id: 'server-uuid-2',
            server_version: 'v0.8.0',
          },
        }}
      />,
    );

    expect(screen.getByText('server-uuid-2')).toBeInTheDocument();
    expect(screen.getByText('v0.8.0')).toBeInTheDocument();
  });

  it('still renders unrecognized meshery metadata through the structured formatter', () => {
    render(
      <FormatConnectionMetadata
        connection={{
          kind: 'meshery',
          metadata: { endpoint: 'https://meshery.local' },
        }}
      />,
    );

    expect(screen.getByTestId('structured-data')).toHaveTextContent('meshery.local');
  });

  it('shows a dash when kubernetes metadata.server is missing', () => {
    render(
      <FormatConnectionMetadata
        meshsyncControllerState={{}}
        connection={{
          id: 'connection-2',
          kind: 'kubernetes',
          status: 'connected',
          metadata: {
            name: 'cluster-b',
            // no server field
          },
        }}
      />,
    );

    // The Server row should render a plain dash, not an invalid link.
    expect(screen.queryByRole('link')).toBeNull();
    expect(screen.getByText('-')).toBeInTheDocument();
  });

  it('falls back to the generic structured formatter for other connection kinds', () => {
    render(
      <FormatConnectionMetadata
        connection={{
          kind: 'github',
          metadata: { owner: 'meshery' },
        }}
      />,
    );

    expect(screen.getByTestId('structured-data')).toHaveTextContent('meshery');
  });

  it('renders Broker Clients count when connections summary is complete', () => {
    getBrokerStatus.mockReturnValue({
      data: {
        connections: {
          totalClients: 5,
          reachableReplicas: 3,
          desiredReplicas: 3,
          partial: false,
        },
      },
    });
    render(
      <FormatConnectionMetadata meshsyncControllerState={{}} connection={kubernetesConnection()} />,
    );

    expect(screen.getByText('Broker Clients')).toBeInTheDocument();
    expect(screen.getByText('5')).toBeInTheDocument();
  });

  it('renders partial replica ratio when broker connections summary is partial', () => {
    getBrokerStatus.mockReturnValue({
      data: {
        connections: {
          totalClients: 4,
          reachableReplicas: 2,
          desiredReplicas: 3,
          partial: true,
        },
      },
    });
    render(
      <FormatConnectionMetadata meshsyncControllerState={{}} connection={kubernetesConnection()} />,
    );

    expect(screen.getByText('Broker Clients')).toBeInTheDocument();
    expect(screen.getByText('4 (partial: 2/3 replicas)')).toBeInTheDocument();
  });

  it('renders Unavailable instead of 0 when partial is true and reachableReplicas is 0', () => {
    getBrokerStatus.mockReturnValue({
      data: {
        connections: {
          totalClients: 0,
          reachableReplicas: 0,
          desiredReplicas: 3,
          partial: true,
        },
      },
    });
    render(
      <FormatConnectionMetadata meshsyncControllerState={{}} connection={kubernetesConnection()} />,
    );

    expect(screen.getByText('Broker Clients')).toBeInTheDocument();
    expect(screen.getByText('Unavailable')).toBeInTheDocument();
    expect(screen.queryByText('0')).toBeNull();
  });

  it('treats zero reachableReplicas with positive desiredReplicas as Unavailable even when partial is omitted', () => {
    getBrokerStatus.mockReturnValue({
      data: {
        connections: {
          totalClients: 0,
          reachableReplicas: 0,
          desiredReplicas: 3,
        },
      },
    });
    render(
      <FormatConnectionMetadata meshsyncControllerState={{}} connection={kubernetesConnection()} />,
    );

    expect(screen.getByText('Broker Clients')).toBeInTheDocument();
    expect(screen.getByText('Unavailable')).toBeInTheDocument();
    expect(screen.queryByText('0')).toBeNull();
  });

  it('omits Broker Clients when connections summary is absent', () => {
    getBrokerStatus.mockReturnValue({ data: { name: 'MesheryBroker', status: 'Connected' } });
    render(
      <FormatConnectionMetadata meshsyncControllerState={{}} connection={kubernetesConnection()} />,
    );

    expect(screen.queryByText('Broker Clients')).toBeNull();
  });
});
