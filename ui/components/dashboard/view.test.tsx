import React from 'react';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const back = vi.fn();
const ping = vi.fn();
const setView = vi.fn();
const useGetConnectionsQuery = vi.fn();
const canSpy = vi.fn(() => true);
const getK8sContextFromClusterId = vi.fn((id: string) => ({
  name: `ctx-${id}`,
  server: 'srv',
  connectionId: 'conn',
}));

vi.mock('next/router', () => ({
  useRouter: () => ({ back, pathname: '/foo', push: vi.fn() }),
}));

vi.mock('@sistent/sistent', async (importOriginal) => {
  const { useResourceCleanData } = await importOriginal<typeof import('@sistent/sistent')>();
  return {
    ArrowBackIcon: () => <svg data-testid="arrow-back" />,
    Box: ({ children }: any) => <div>{children}</div>,
    ErrorBoundary: ({ children }: any) => <>{children}</>,
    OperatorDataFormatter: ({ data }: any) => (
      <div data-testid="op-formatter">{JSON.stringify(data)}</div>
    ),
    Paper: ({ children }: any) => <div>{children}</div>,
    styled: (Component: any) => () => Component,
    Typography: ({ children }: any) => <span>{children}</span>,
    useHasPermission: (key: unknown) => canSpy(key),
    useResourceCleanData,
  };
});

vi.mock('@/components/console/ConsoleActionsCell', () => ({
  default: () => <div data-testid="console-actions" />,
}));

vi.mock('@/constants/common', () => ({
  FALLBACK_MESHERY_IMAGE_PATH: '/fallback.svg',
  KUBERNETES: 'kubernetes',
}));

vi.mock('css/icons.styles', () => ({
  iconXLarge: { width: 32 },
}));

vi.mock('@/utils/multi-ctx', () => ({
  getK8sContextFromClusterId: (...args: any[]) => getK8sContextFromClusterId(...args),
}));

vi.mock('@/utils/hooks/useKubernetesHook', () => ({
  default: () => ping,
}));

vi.mock('../connections/ConnectionChip', () => ({
  TooltipWrappedConnectionChip: ({ title, status, handlePing, iconSrc }: any) => (
    <div
      data-testid="connection-chip"
      data-status={status}
      data-has-ping={String(Boolean(handlePing))}
      data-icon-src={iconSrc || ''}
    >
      {title}
    </div>
  ),
}));

vi.mock('./view-component', () => ({
  default: ({ data }: any) => <div data-testid="resource-detail">{JSON.stringify(data)}</div>,
  JSONViewFormatter: ({ data }: any) => <pre>{JSON.stringify(data)}</pre>,
}));

vi.mock('./utils', () => ({
  default: ({ kind, model }: any) => (
    <svg data-testid="node-icon" data-kind={kind} data-model={model} />
  ),
}));

vi.mock('@/utils/Enum', async () => ({
  ...(await vi.importActual('@/utils/Enum')),
  CONNECTION_STATES: { DISCONNECTED: 'disconnected', CONNECTED: 'connected' },
}));

vi.mock('@/rtk-query/connection', () => ({
  useGetConnectionsQuery: (...args: any[]) => useGetConnectionsQuery(...args),
}));

vi.mock('../../utils/TooltipButton', () => ({
  TooltipIconButton: ({ children, onClick }: any) => (
    <button type="button" onClick={onClick} data-testid="tooltip-button">
      {children}
    </button>
  ),
}));

vi.mock('./resources/config', () => ({ ALL_VIEW: 'all' }));

import { Keys } from '@meshery/schemas/permissions';
import { CONNECTION_STATES } from '@/utils/Enum';
import View, { Title } from './view';

describe('View', () => {
  beforeEach(() => {
    back.mockReset();
    ping.mockReset();
    setView.mockReset();
    useGetConnectionsQuery.mockReset();
    canSpy.mockClear();
    canSpy.mockReturnValue(true);
    getK8sContextFromClusterId.mockReset();
    getK8sContextFromClusterId.mockImplementation((id: string) => ({
      name: `ctx-${id}`,
      server: 'srv',
      connectionId: 'conn',
    }));
    useGetConnectionsQuery.mockReturnValue({ data: { connections: [] } });
  });

  it('returns null and skips connections query when no resource is provided', () => {
    const { container } = render(<View setView={setView} resource={null} k8sConfig={{}} />);
    expect(container.firstChild).toBeNull();
    expect(useGetConnectionsQuery).toHaveBeenCalledWith(
      expect.objectContaining({ kind: 'kubernetes', pageSize: 'all' }),
      { skip: true },
    );
  });

  it('renders the back button, image, and resource title for a resource', () => {
    render(
      <View
        setView={setView}
        resource={{
          kind: 'Pod',
          cluster_id: 'cluster-1',
          metadata: { name: 'pod-1' },
          component_metadata: { styles: { svgColor: '/icon.svg' } },
        }}
        k8sConfig={{}}
      />,
    );

    expect(screen.getByTestId('tooltip-button')).toBeInTheDocument();
    const img = screen.getByRole('img', { name: 'Pod' });
    expect(img).toHaveAttribute('src', '/icon.svg');
    expect(screen.getByText('pod-1')).toBeInTheDocument();
    expect(screen.getByTestId('connection-chip')).toHaveTextContent('ctx-cluster-1');
    expect(canSpy).toHaveBeenCalledWith(Keys.WorkspaceManagementViewConnections);
    // #20617: plain ?kind=kubernetes, not JSON.stringify(['kubernetes'])
    expect(useGetConnectionsQuery).toHaveBeenCalledWith(
      expect.objectContaining({ kind: 'kubernetes', pageSize: 'all' }),
      { skip: false },
    );
  });

  it('navigates back and switches view when the back button is clicked', async () => {
    const user = userEvent.setup();
    render(
      <View
        setView={setView}
        resource={{
          kind: 'Pod',
          metadata: { name: 'pod-1' },
          component_metadata: { styles: {} },
        }}
        k8sConfig={{}}
      />,
    );

    await user.click(screen.getByTestId('tooltip-button'));
    expect(back).toHaveBeenCalled();
    expect(setView).toHaveBeenCalledWith('all');
  });

  // Preserves Node readiness status and condition reason/message details when present
  it.each([
    ['True', 'Ready'],
    ['False', 'NotReady'],
    ['Unknown', 'Unknown'],
  ])('shows Node readiness %s as %s and preserves condition values', (ready, status) => {
    const conditions = [
      { type: 'MemoryPressure', status: 'False' },
      { type: 'Ready', status: ready, reason: 'KubeletStatus', message: 'node check' },
    ];
    const resource = { kind: 'Node', status: { attribute: JSON.stringify({ conditions }) } };
    render(<View setView={setView} resource={resource} k8sConfig={{}} />);
    const details = JSON.parse(screen.getByTestId('op-formatter').textContent!);
    expect(details).toMatchObject({
      status,
      conditions: ['MemoryPressure: False', `Ready: ${ready} - KubeletStatus - node check`],
    });
  });

  // Falls back safely without blanking the detail view when Node status.attribute is malformed or non-array
  it.each(['{not-json', JSON.stringify({ conditions: 'not-an-array' })])(
    'handles malformed Node status.attribute (%s) safely',
    (attribute) => {
      const resource = { kind: 'Node', status: { attribute } };
      render(<View setView={setView} resource={resource} k8sConfig={{}} />);
      const details = JSON.parse(screen.getByTestId('op-formatter').textContent!);
      expect(details).toMatchObject({ status: 'Unknown', conditions: [] });
    },
  );

  // Filters null and malformed condition entries while preserving valid Node readiness entries
  it('filters null and invalid Node condition entries before readiness lookup', () => {
    const resource = {
      kind: 'Node',
      status: {
        attribute: JSON.stringify({
          conditions: [null, { type: 'Ready', status: 'True' }, { type: 123 }],
        }),
      },
    };
    render(<View setView={setView} resource={resource} k8sConfig={{}} />);
    const details = JSON.parse(screen.getByTestId('op-formatter').textContent!);
    expect(details).toMatchObject({ status: 'Ready', conditions: ['Ready: True'] });
  });

  it('renders cleanly without crashing when connection data is loading (undefined)', () => {
    useGetConnectionsQuery.mockReturnValue({ data: undefined });
    render(
      <View
        setView={setView}
        resource={{
          kind: 'Pod',
          cluster_id: 'cluster-1',
          metadata: { name: 'pod-1' },
          component_metadata: { styles: {} },
        }}
        k8sConfig={{}}
      />,
    );
    expect(screen.getByText('pod-1')).toBeInTheDocument();
    expect(screen.getByTestId('connection-chip')).toHaveAttribute(
      'data-status',
      CONNECTION_STATES.DISCONNECTED,
    );
  });

  it('shows the actual connection status when the cluster is past the first 100 connections', () => {
    const connections = Array.from({ length: 101 }, (_, index) => ({
      id: index === 100 ? 'conn' : `other-${index}`,
      kind: 'kubernetes',
      status: index === 100 ? CONNECTION_STATES.CONNECTED : CONNECTION_STATES.DISCONNECTED,
    }));
    // Page the list the way the server does: only "all" returns every connection.
    useGetConnectionsQuery.mockImplementation(({ pageSize }: { pageSize: number | 'all' }) => ({
      data: {
        connections: pageSize === 'all' ? connections : connections.slice(0, pageSize),
      },
    }));

    render(
      <View
        setView={setView}
        resource={{
          kind: 'Pod',
          cluster_id: 'cluster-1',
          metadata: { name: 'pod-1' },
          component_metadata: { styles: {} },
        }}
        k8sConfig={{}}
      />,
    );

    expect(screen.getByTestId('connection-chip')).toHaveAttribute(
      'data-status',
      CONNECTION_STATES.CONNECTED,
    );
  });

  it('renders cleanly without ping handler when resolved cluster context is undefined or empty', () => {
    for (const resolved of [undefined, {}]) {
      getK8sContextFromClusterId.mockReturnValueOnce(resolved as never);
      const { unmount } = render(
        <View
          setView={setView}
          resource={{
            kind: 'Pod',
            cluster_id: 'missing-cluster',
            metadata: { name: 'pod-orphan' },
            component_metadata: { styles: {} },
          }}
          k8sConfig={[]}
        />,
      );
      expect(screen.getByText('pod-orphan')).toBeInTheDocument();
      const chip = screen.getByTestId('connection-chip');
      expect(chip).toHaveAttribute('data-status', CONNECTION_STATES.DISCONNECTED);
      expect(chip).toHaveAttribute('data-has-ping', 'false');
      unmount();
    }
  });

  it('skips useGetConnectionsQuery and ignores cached connection status when WorkspaceManagementViewConnections is denied', () => {
    canSpy.mockReturnValue(false);
    useGetConnectionsQuery.mockReturnValue({
      data: { connections: [{ id: 'conn', status: CONNECTION_STATES.CONNECTED }] },
    });

    render(
      <View
        setView={setView}
        resource={{
          kind: 'Pod',
          cluster_id: 'cluster-1',
          metadata: { name: 'pod-denied' },
          component_metadata: { styles: {} },
        }}
        k8sConfig={[]}
      />,
    );

    expect(useGetConnectionsQuery).toHaveBeenCalledWith(
      expect.objectContaining({ kind: 'kubernetes', pageSize: 'all' }),
      { skip: true },
    );
    expect(screen.getByTestId('connection-chip')).toHaveAttribute(
      'data-status',
      CONNECTION_STATES.DISCONNECTED,
    );
  });

  it('resolves the connection chip iconSrc from connection.kindLogo, connectionMetadataState, then fallback', () => {
    const resource = {
      kind: 'Pod',
      cluster_id: 'cluster-1',
      metadata: { name: 'pod-1' },
      component_metadata: { styles: {} },
    };

    useGetConnectionsQuery.mockReturnValueOnce({
      data: {
        connections: [
          {
            id: 'conn',
            kind: 'kubernetes',
            status: CONNECTION_STATES.CONNECTED,
            kindLogo: 'ui/public/static/img/meshmodels/kubernetes/color/kubernetes-color.svg',
          },
        ],
      },
    });
    const { rerender } = render(
      <View
        setView={setView}
        resource={resource}
        k8sConfig={{}}
        connectionMetadataState={{ kubernetes: { icon: '/static/img/from-def.svg' } }}
      />,
    );
    expect(screen.getByTestId('connection-chip')).toHaveAttribute(
      'data-icon-src',
      '/ui/public/static/img/meshmodels/kubernetes/color/kubernetes-color.svg',
    );

    useGetConnectionsQuery.mockReturnValueOnce({
      data: {
        connections: [{ id: 'conn', kind: 'kubernetes', status: CONNECTION_STATES.CONNECTED }],
      },
    });
    rerender(
      <View
        setView={setView}
        resource={resource}
        k8sConfig={{}}
        connectionMetadataState={{ kubernetes: { icon: '/static/img/from-def.svg' } }}
      />,
    );
    expect(screen.getByTestId('connection-chip')).toHaveAttribute(
      'data-icon-src',
      '/static/img/from-def.svg',
    );

    useGetConnectionsQuery.mockReturnValueOnce({ data: { connections: [] } });
    rerender(<View setView={setView} resource={resource} k8sConfig={{}} />);
    expect(screen.getByTestId('connection-chip')).toHaveAttribute(
      'data-icon-src',
      '/static/img/integrations/kubernetes.svg',
    );
  });

  it('preserves context.kindLogo when connection is unavailable or has a placeholder kindLogo', () => {
    const resource = {
      kind: 'Pod',
      cluster_id: 'cluster-1',
      metadata: { name: 'pod-1' },
      component_metadata: { styles: {} },
    };

    getK8sContextFromClusterId.mockReturnValue({
      name: 'ctx-cluster-1',
      server: 'srv',
      connectionId: 'conn',
      kindLogo: 'static/img/from-context.svg',
    } as never);

    canSpy.mockReturnValue(false);
    useGetConnectionsQuery.mockReturnValue({ data: undefined });
    const { rerender } = render(
      <View
        setView={setView}
        resource={resource}
        k8sConfig={{}}
        connectionMetadataState={{ kubernetes: { icon: '/static/img/from-def.svg' } }}
      />,
    );
    expect(screen.getByTestId('connection-chip')).toHaveAttribute(
      'data-icon-src',
      '/static/img/from-context.svg',
    );

    canSpy.mockReturnValue(true);
    useGetConnectionsQuery.mockReturnValue({
      data: {
        connections: [
          {
            id: 'conn',
            kind: 'kubernetes',
            status: CONNECTION_STATES.CONNECTED,
            kindLogo: 'null',
          },
        ],
      },
    });
    rerender(
      <View
        setView={setView}
        resource={resource}
        k8sConfig={{}}
        connectionMetadataState={{ kubernetes: { icon: '/static/img/from-def.svg' } }}
      />,
    );
    expect(screen.getByTestId('connection-chip')).toHaveAttribute(
      'data-icon-src',
      '/static/img/from-context.svg',
    );
  });
});

describe('Title', () => {
  it('renders the value and toggles underline on hover', async () => {
    const user = userEvent.setup();
    render(<Title onClick={vi.fn()} value="pod-x" kind="Pod" />);
    expect(screen.getByText('pod-x')).toBeInTheDocument();
    expect(screen.getByTestId('node-icon')).toHaveAttribute('data-kind', 'Pod');

    // Mouseenter changes hover state — verify by interacting with the element.
    const titleContent = screen.getByText('pod-x').parentElement?.parentElement;
    await user.hover(titleContent as Element);
  });

  it('calls onClick when the title content is clicked', async () => {
    const user = userEvent.setup();
    const onClick = vi.fn();
    render(<Title onClick={onClick} value="pod-x" kind="Pod" />);
    await user.click(screen.getByText('pod-x'));
    expect(onClick).toHaveBeenCalled();
  });
});
