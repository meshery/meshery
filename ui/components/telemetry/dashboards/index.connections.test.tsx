import React from 'react';
import { configureStore } from '@reduxjs/toolkit';
import { Provider } from 'react-redux';
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterAll, afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { SistentThemeProvider } from '@sistent/sistent';
import { api } from '@/rtk-query/index';
import { pinWrites } from '@/rtk-query/telemetryGrafana';
import TelemetryDashboards from './index';

const mocks = vi.hoisted(() => ({ allowed: vi.fn(() => true) }));
vi.hoisted(() => vi.stubEnv('RTK_MESHERY_ENDPOINT_PREFIX', 'http://localhost'));

vi.mock('@sistent/sistent', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@sistent/sistent')>()),
  useHasPermission: () => mocks.allowed(),
}));
vi.mock('@/store', () => ({ store: {} }));
vi.mock('@/utils/context/ConnectionWizardContextProvider', () => ({
  useConnectionWizardModal: () => ({ openCreateConnection: vi.fn() }),
}));
vi.mock('../../general/error-404/index', () => ({
  default: () => <div data-testid="default-error" />,
}));
vi.mock('@/components/shared/Modal/ConfirmModal', () => ({ default: () => null }));

const stores: ReturnType<typeof createStore>[] = [];
const createStore = () =>
  configureStore({
    reducer: { [api.reducerPath]: api.reducer, pinWrites },
    middleware: (defaults) => defaults().concat(api.middleware),
  });

type ConnectionsResponder = (url: URL) => Response | Promise<Response>;

function renderDashboards(respond: ConnectionsResponder) {
  const requests: URL[] = [];
  vi.stubGlobal('fetch', (req: Request) => {
    const url = new URL(req.url);
    requests.push(url);
    if (url.pathname.endsWith('/integrations/connections')) {
      return respond(url);
    }
    return Promise.resolve(Response.json([]));
  });
  const store = createStore();
  stores.push(store);
  render(
    <Provider store={store}>
      <SistentThemeProvider initialMode="light">
        <TelemetryDashboards />
      </SistentThemeProvider>
    </Provider>,
  );
  return { requests };
}

const connectionRequests = (requests: URL[]) =>
  requests.filter((url) => url.pathname.endsWith('/integrations/connections'));

beforeEach(() => {
  mocks.allowed.mockReturnValue(true);
});
afterEach(() => {
  cleanup();
  for (const store of stores.splice(0)) store.dispatch(api.util.resetApiState());
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});
afterAll(() => vi.unstubAllEnvs());

describe('TelemetryDashboards connections', () => {
  it('requests all Grafana connections with a plain kind filter', async () => {
    const { requests } = renderDashboards(() => Response.json({ connections: [] }));

    expect(await screen.findByTestId('telemetry-grafana-empty')).toBeInTheDocument();
    const request = connectionRequests(requests)[0];
    expect(request).toBeDefined();
    expect(request!.searchParams.getAll('kind')).toEqual(['grafana']);
    expect(request!.searchParams.get('pageSize')).toBe('all');
  });

  it('skips the connections query when permission is denied', () => {
    mocks.allowed.mockReturnValue(false);
    const { requests } = renderDashboards(() => Response.json({ connections: [] }));

    expect(screen.getByTestId('default-error')).toBeInTheDocument();
    expect(connectionRequests(requests)).toEqual([]);
  });

  it('shows the connections loading spinner, then error and retry', async () => {
    const first = Promise.withResolvers<Response>();
    let calls = 0;
    const { requests } = renderDashboards(() => {
      calls++;
      if (calls === 1) return first.promise;
      return Response.json({
        connections: [{ id: 'prod', name: 'Production', kind: 'grafana', status: 'connected' }],
      });
    });

    expect(screen.getByRole('progressbar')).toBeInTheDocument();
    expect(screen.queryByText('Loading saved dashboards…')).not.toBeInTheDocument();
    expect(screen.queryByTestId('telemetry-grafana-empty')).not.toBeInTheDocument();
    expect(screen.queryByText('Could not load Grafana connections')).not.toBeInTheDocument();

    await act(async () => {
      first.resolve(Response.json({ error: 'unable to get: connections' }, { status: 503 }));
    });
    expect(await screen.findByText('Could not load Grafana connections')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));

    expect(await screen.findByText('Production')).toBeVisible();
    expect(calls).toBe(2);
    expect(connectionRequests(requests)).toHaveLength(2);
  });

  it('shows a connect-first empty state when Grafana connections exist but none are connected', async () => {
    const { requests } = renderDashboards(() =>
      Response.json({
        connections: [
          { id: 'reg', name: 'Registered Grafana', kind: 'grafana', status: 'registered' },
        ],
      }),
    );

    expect(await screen.findByTestId('telemetry-grafana-no-connected')).toBeInTheDocument();
    expect(screen.getByText('No connected Grafana connections')).toBeInTheDocument();
    expect(screen.queryByTestId('telemetry-grafana-empty')).not.toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'Add a Grafana connection' }),
    ).not.toBeInTheDocument();
    expect(requests.some((url) => url.pathname.startsWith('/api/telemetry/grafana/reg/'))).toBe(
      false,
    );
  });

  it('offers only connected Grafana connections in the picker', async () => {
    const { requests } = renderDashboards(() =>
      Response.json({
        connections: [
          { id: 'reg', name: 'Registered Grafana', kind: 'grafana', status: 'registered' },
          {
            id: 'prod',
            name: 'Production',
            kind: 'grafana',
            status: 'connected',
            metadata: { url: 'https://grafana.example' },
          },
        ],
      }),
    );

    const picker = await screen.findByRole('combobox', { name: /Grafana connection/ });
    expect(picker).toHaveTextContent('Production');
    fireEvent.mouseDown(picker);
    expect(await screen.findByRole('option', { name: 'Production' })).toBeInTheDocument();
    expect(screen.queryByRole('option', { name: 'Registered Grafana' })).not.toBeInTheDocument();
    await waitFor(() =>
      expect(
        requests.some((url) => url.pathname.endsWith('/api/telemetry/grafana/prod/pinned')),
      ).toBe(true),
    );
    expect(requests.some((url) => url.pathname.startsWith('/api/telemetry/grafana/reg/'))).toBe(
      false,
    );
  });

  it('offers connections beyond the first 100 for selection', async () => {
    const connections = Array.from({ length: 101 }, (_, index) => ({
      id: `conn-${index + 1}`,
      name: `Connection ${index + 1}`,
      kind: 'grafana',
      status: 'connected',
      metadata: { url: 'https://grafana.example' },
    }));
    const { requests } = renderDashboards(() => Response.json({ connections }));

    const picker = await screen.findByRole('combobox', { name: /Grafana connection/ });
    fireEvent.mouseDown(picker);
    fireEvent.click(await screen.findByRole('option', { name: 'Connection 101' }));

    await waitFor(() => expect(picker).toHaveTextContent('Connection 101'));
    expect(
      requests.some((url) => url.pathname.endsWith('/api/telemetry/grafana/conn-101/pinned')),
    ).toBe(true);
  });
});
