import React from 'react';
import { configureStore } from '@reduxjs/toolkit';
import { Provider } from 'react-redux';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterAll, afterEach, expect, it, vi } from 'vitest';
import { SistentThemeProvider } from '@sistent/sistent';
import { api } from '@/rtk-query';
import { panelWrites } from '@/rtk-query/telemetryPrometheus';
import { pinWrites } from '@/rtk-query/telemetryGrafana';
import Metrics from '../metrics';
import Dashboards from '../dashboards';

vi.hoisted(() => vi.stubEnv('RTK_MESHERY_ENDPOINT_PREFIX', 'http://localhost'));
vi.mock('@sistent/sistent', async (load) => ({
  ...(await load<typeof import('@sistent/sistent')>()),
  useHasPermission: () => true,
}));
vi.mock('@/store', () => ({ store: {} }));
vi.mock('@/utils/context/ConnectionWizardContextProvider', () => ({
  useConnectionWizardModal: () => ({ openCreateConnection: vi.fn() }),
}));
vi.mock('../../general/error-404/index', () => ({ default: () => null }));
vi.mock('@/components/shared/Modal/ConfirmModal', () => ({ default: () => null }));

afterAll(() => vi.unstubAllEnvs());
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

it.each([
  ['grafana', Dashboards, 'Could not load Grafana connections'],
  ['prometheus', Metrics, 'Could not load Prometheus connections'],
] as const)(
  'retries a failed %s connection list and selects the returned connection',
  async (kind, Page, message) => {
    const remediation = 'Make sure to pass the query parameter in the request';
    const list = vi
      .fn()
      .mockResolvedValueOnce(
        Response.json(
          { error: 'unable to get: connections', suggestedRemediation: [remediation] },
          { status: 503 },
        ),
      )
      .mockResolvedValueOnce(
        Response.json({
          connections: [{ id: 'prod', name: 'Production', kind, status: 'connected' }],
        }),
      );
    vi.stubGlobal('fetch', (req: Request) => {
      const url = new URL(req.url);
      if (url.searchParams.get('kind') === kind) return list();
      return Promise.resolve(Response.json([]));
    });
    const store = configureStore({
      reducer: { [api.reducerPath]: api.reducer, panelWrites, pinWrites },
      middleware: (defaults) => defaults().concat(api.middleware),
    });
    const view = render(
      <Provider store={store}>
        <SistentThemeProvider initialMode="light">
          <Page />
        </SistentThemeProvider>
      </Provider>,
    );
    expect(await screen.findByRole('alert')).toHaveTextContent(message);
    expect(screen.queryByText(remediation)).not.toBeInTheDocument();
    expect(screen.queryByTestId(`telemetry-${kind}-empty`)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(await screen.findByText('Production')).toBeVisible();
    expect(list).toHaveBeenCalledTimes(2);
    view.unmount();
    store.dispatch(api.util.resetApiState());
  },
);
