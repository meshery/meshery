import React from 'react';
import { render, screen } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { Keys } from '@meshery/schemas/permissions';

const { useHasPermission, useGetConnectionsQuery, EMPTY_PANELS_QUERY, NOOP_MUTATION } = vi.hoisted(
  () => ({
    useHasPermission: vi.fn(),
    useGetConnectionsQuery: vi.fn(() => ({ data: { connections: [] }, isLoading: false })),
    EMPTY_PANELS_QUERY: { data: undefined, isFetching: false, isSuccess: false, error: null },
    NOOP_MUTATION: [vi.fn(), { isLoading: false }],
  }),
);

vi.mock('@sistent/sistent', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@sistent/sistent')>()),
  useHasPermission: (...args: unknown[]) => useHasPermission(...args),
}));

vi.mock('../../../components/general/MesheryPage', () => ({
  MesheryPage: ({ title, children }: { title: string; children: React.ReactNode }) => (
    <div data-testid="meshery-page" data-title={title}>
      {children}
    </div>
  ),
  PageContainer: ({ children }: { children: React.ReactNode }) => (
    <div data-testid="page-container">{children}</div>
  ),
}));

vi.mock('../../../components/general/error-404/index', () => ({
  default: ({ permissionKey }: { permissionKey: { id: string } }) => (
    <div data-testid="default-error">{permissionKey?.id}</div>
  ),
}));

vi.mock('@/rtk-query/connection', () => ({
  useGetConnectionsQuery: (...args: unknown[]) => useGetConnectionsQuery(...args),
}));

vi.mock('@/rtk-query/telemetryPrometheus', () => ({
  default: { endpoints: { getPrometheusPanels: { select: () => () => EMPTY_PANELS_QUERY } } },
  useGetPrometheusPanelsQuery: () => EMPTY_PANELS_QUERY,
  usePingPrometheusConnectionQuery: () => ({}),
  useUpdatePrometheusPanelsMutation: () => NOOP_MUTATION,
}));

vi.mock('react-redux', () => ({
  useSelector: (selector: (state: unknown) => unknown) =>
    selector({ panelWrites: {}, [Symbol.for('test')]: undefined }),
  useStore: () => ({ getState: () => ({ panelWrites: {} }) }),
}));

vi.mock('@/utils/context/ConnectionWizardContextProvider', () => ({
  useConnectionWizardModal: () => ({ openCreateConnection: vi.fn() }),
}));

import { SistentThemeProvider } from '@sistent/sistent';
import TelemetryMetricsPage from '../../../pages/telemetry/metrics';

describe('TelemetryMetricsPage access gate', () => {
  beforeEach(() => {
    useHasPermission.mockReset();
    useGetConnectionsQuery.mockClear();
  });

  it('renders DefaultError inside MesheryPage and skips connections query when View Metrics is denied', () => {
    useHasPermission.mockReturnValue(false);

    render(
      <SistentThemeProvider>
        <TelemetryMetricsPage />
      </SistentThemeProvider>,
    );

    expect(useHasPermission).toHaveBeenCalledWith(Keys.MesherySystemViewMetrics);
    expect(useGetConnectionsQuery).toHaveBeenCalledWith(
      expect.objectContaining({ kind: 'prometheus' }),
      { skip: true },
    );
    expect(screen.getByTestId('meshery-page')).toContainElement(
      screen.getByTestId('default-error'),
    );
    expect(screen.getByTestId('default-error')).toHaveTextContent(Keys.MesherySystemViewMetrics.id);
    expect(screen.queryByTestId('telemetry-prometheus-empty')).not.toBeInTheDocument();
  });

  it('renders telemetry metrics content when View Metrics is granted', () => {
    useHasPermission.mockReturnValue(true);

    render(
      <SistentThemeProvider>
        <TelemetryMetricsPage />
      </SistentThemeProvider>,
    );

    expect(useGetConnectionsQuery).toHaveBeenCalledWith(
      expect.objectContaining({ kind: 'prometheus' }),
      { skip: false },
    );
    expect(screen.getByTestId('telemetry-prometheus-empty')).toBeInTheDocument();
    expect(screen.queryByTestId('default-error')).not.toBeInTheDocument();
  });
});
