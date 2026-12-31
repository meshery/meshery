import React from 'react';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterAll, afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { configureStore } from '@reduxjs/toolkit';
import { Provider } from 'react-redux';
import api, { panelWrites } from '@/rtk-query/telemetryPrometheus';
import { SistentThemeProvider } from '@sistent/sistent';
import type { MetricPanel } from './types';

const useGetConnectionsQuery = vi.fn();
const mocks = vi.hoisted(() => ({ allowed: vi.fn(() => true) }));
vi.hoisted(() => vi.stubEnv('RTK_MESHERY_ENDPOINT_PREFIX', 'http://localhost'));
afterAll(() => vi.unstubAllEnvs());
beforeEach(() => {
  useGetConnectionsQuery.mockClear();
  mocks.allowed.mockReturnValue(true);
});
afterEach(() => vi.unstubAllGlobals());

vi.mock('@/rtk-query/connection', () => ({
  useGetConnectionsQuery: (...args: unknown[]) => useGetConnectionsQuery(...args),
}));

vi.mock('@/rtk-query/telemetryPrometheus', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/rtk-query/telemetryPrometheus')>()),
  useQueryPrometheusRangeBatchQuery: () => ({}),
  useListPrometheusMetricsQuery: () => ({ data: ['process_cpu_seconds_total'] }),
}));

vi.mock('@/utils/context/ConnectionWizardContextProvider', () => ({
  useConnectionWizardModal: () => ({ openCreateConnection: vi.fn() }),
}));

vi.mock('../../general/error-404/index', () => ({
  default: () => <div data-testid="default-error" />,
}));

vi.mock('../common/PingStatus', () => ({ default: () => <div /> }));
vi.mock('../common/TimeRangePicker', () => ({ default: () => <div /> }));
vi.mock('../common/RefreshControl', () => ({ default: () => <div /> }));

vi.mock('@sistent/sistent', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@sistent/sistent')>()),
  useHasPermission: () => mocks.allowed(),
}));

import TelemetryMetrics from './index';

const draft = { title: 'New panel', expr: 'up', type: 'timeseries' };
const cpu = { ...draft, id: 'a', title: 'CPU', gridPos: { x: 0, y: 0, w: 12, h: 8 } };
const memory = { ...cpu, id: 'b', title: 'Memory' };
const endpoint = api.endpoints.getPrometheusPanels;
const args = { connectionID: 'prod' };
const button = (name: string) => screen.getByRole('button', { name });
const click = (name: string) => fireEvent.click(button(name));
const title = () => screen.getByLabelText('Panel title');
const expr = () => screen.getByPlaceholderText('PromQL expression');
const change = (field: HTMLElement, value: string) =>
  fireEvent.change(field, { target: { value } });
function openDraft(name = draft.title, entry = 'Add metric') {
  click(entry);
  expectDraft('', '');
  change(title(), name);
  change(expr(), draft.expr);
}
function expectDraft(name = draft.title, query = draft.expr) {
  expect(title()).toHaveValue(name);
  expect(expr()).toHaveValue(query);
  expect(button('Add panel')).toBeDisabled();
}

async function expectRefetchingDraft(name = draft.title) {
  await screen.findByLabelText('Loading saved panels');
  expectDraft(name);
  expect(title()).toBeEnabled();
  expect(expr()).toBeEnabled();
}

const draftPanel = (title = draft.title, id = expect.any(String)) =>
  expect.objectContaining({ ...draft, title, id });
class PanelServer {
  constructor(public panels: MetricPanel[] = []) {}
  get = vi.fn(async () => Response.json(this.panels));
  post = vi.fn(async (next: MetricPanel[]) => {
    this.panels = next;
    return Response.json(next);
  });
}
function deferNext(request: { mockReturnValueOnce(value: Promise<Response>): unknown }) {
  const response = Promise.withResolvers<Response>();
  request.mockReturnValueOnce(response.promise);
  return (body: unknown, status = 200) => response.resolve(Response.json(body, { status }));
}

async function expectPost(server: PanelServer, count: number, panels: unknown[]) {
  await waitFor(() => expect(server.post).toHaveBeenCalledTimes(count));
  expect(server.post).toHaveBeenNthCalledWith(count, panels);
  return server.post.mock.calls[count - 1]![0];
}
async function saveAndClose(server: PanelServer, count: number, panels: unknown[]) {
  await waitFor(() => expect(button('Add panel')).toBeEnabled());
  click('Add panel');
  await expectPost(server, count, panels);
  await waitFor(() => expect(screen.queryByLabelText('Panel title')).toBeNull());
}

const makeStore = () =>
  configureStore({
    reducer: { [api.reducerPath]: api.reducer, panelWrites },
    middleware: (defaults) => defaults().concat(api.middleware),
    // The default animation-frame batching can fire after jsdom is torn down.
    enhancers: (defaults) => defaults({ autoBatch: { type: 'timer', timeout: 10 } }),
  });
let store: ReturnType<typeof makeStore>;
const readPanels = (connectionID: string, forceRefetch = false) =>
  store.dispatch(endpoint.initiate({ connectionID }, { subscribe: false, forceRefetch }));

function setConnections(...ids: string[]) {
  const connections = ids.map((id) => ({ id, name: id, kind: 'prometheus', status: 'connected' }));
  useGetConnectionsQuery.mockReturnValue({ data: { connections } });
}

function renderMetrics(
  servers: Record<string, PanelServer> = {},
  connectionsResult?: {
    data?: { connections: unknown[] } | undefined;
    isFetching?: boolean;
    isError?: boolean;
    refetch?: () => void;
  },
) {
  vi.stubGlobal('fetch', async (req: Request) => {
    const match = /^\/api\/telemetry\/prometheus\/([^/]+)\/panels$/.exec(new URL(req.url).pathname);
    const server = match && servers[match[1]!];
    if (server && req.method === 'GET') return server.get();
    if (server && req.method === 'POST') return server.post(await req.json());
    throw new Error(`Unexpected ${req.method} ${req.url}`);
  });

  if (connectionsResult) {
    useGetConnectionsQuery.mockReturnValue(connectionsResult);
  } else {
    setConnections(...Object.keys(servers));
  }
  store = makeStore();
  const wrapper = ({ children }: React.PropsWithChildren) => (
    <Provider store={store}>
      <SistentThemeProvider initialMode="light">{children}</SistentThemeProvider>
    </Provider>
  );
  return render(<TelemetryMetrics />, { wrapper });
}

describe('TelemetryMetrics', () => {
  it('shows the empty state and lists prometheus connections with a plain kind filter', () => {
    renderMetrics();

    expect(screen.getByTestId('telemetry-prometheus-empty')).toBeInTheDocument();
    expect(screen.getByText('No Prometheus connections yet')).toBeInTheDocument();
    // #20617: plain ?kind=prometheus, not JSON.stringify(['prometheus'])
    expect(useGetConnectionsQuery).toHaveBeenCalledWith(
      { kind: 'prometheus', pageSize: 'all' },
      { skip: false },
    );
  });

  it('skips the connections query when metrics permission is denied', () => {
    mocks.allowed.mockReturnValue(false);
    renderMetrics();

    expect(screen.getByTestId('default-error')).toBeInTheDocument();
    expect(useGetConnectionsQuery).toHaveBeenCalledWith(
      { kind: 'prometheus', pageSize: 'all' },
      { skip: true },
    );
  });

  it('shows connection loading and error states and retries the connection query', () => {
    const retry = vi.fn();
    const { rerender } = renderMetrics(
      {},
      { data: undefined, isFetching: true, isError: false, refetch: retry },
    );
    expect(screen.getByRole('progressbar')).toBeInTheDocument();
    expect(screen.queryByLabelText('Loading saved panels')).not.toBeInTheDocument();
    expect(screen.queryByTestId('telemetry-prometheus-empty')).not.toBeInTheDocument();
    expect(screen.queryByText('Could not load Prometheus connections')).not.toBeInTheDocument();

    useGetConnectionsQuery.mockReturnValue({
      data: undefined,
      isFetching: false,
      isError: true,
      refetch: retry,
    });
    rerender(<TelemetryMetrics />);
    expect(screen.getByText('Could not load Prometheus connections')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(retry).toHaveBeenCalledTimes(1);
  });

  it('distinguishes no connected Prometheus connections from no connections', () => {
    renderMetrics(
      {},
      {
        data: {
          connections: [
            { id: 'reg', name: 'Registered Prometheus', kind: 'prometheus', status: 'registered' },
          ],
        },
      },
    );

    expect(screen.getByTestId('telemetry-prometheus-no-connected')).toBeInTheDocument();
    expect(screen.getByText('No connected Prometheus connections')).toBeInTheDocument();
    expect(screen.queryByTestId('telemetry-prometheus-empty')).not.toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'Add a Prometheus connection' }),
    ).not.toBeInTheDocument();
  });

  it('offers only connected Prometheus connections in the picker', async () => {
    const prod = new PanelServer([]);
    renderMetrics(
      { prod },
      {
        data: {
          connections: [
            { id: 'reg', name: 'Registered Prometheus', kind: 'prometheus', status: 'registered' },
            { id: 'prod', name: 'Production', kind: 'prometheus', status: 'connected' },
          ],
        },
      },
    );

    await screen.findByText('No panels yet');
    expect(prod.get).toHaveBeenCalledTimes(1);
    const picker = screen.getByRole('combobox', { name: /Prometheus connection/ });
    expect(picker).toHaveTextContent('Production');
    fireEvent.mouseDown(picker);
    expect(await screen.findByRole('option', { name: 'Production' })).toBeInTheDocument();
    expect(screen.queryByRole('option', { name: 'Registered Prometheus' })).not.toBeInTheDocument();
  });

  it('offers connections beyond the first 100 for selection', async () => {
    const connections = Array.from({ length: 101 }, (_, index) => ({
      id: `conn-${index + 1}`,
      name: `conn-${index + 1}`,
      kind: 'prometheus',
      status: 'connected',
    }));
    const servers = {
      'conn-1': new PanelServer([]),
      'conn-101': new PanelServer([]),
    };
    renderMetrics(servers, { data: { connections } });

    expect(useGetConnectionsQuery).toHaveBeenCalledWith(
      { kind: 'prometheus', pageSize: 'all' },
      { skip: false },
    );
    await screen.findByText('No panels yet');
    fireEvent.mouseDown(screen.getByRole('combobox', { name: /Prometheus connection/ }));
    fireEvent.click(await screen.findByRole('option', { name: 'conn-101' }));
    await waitFor(() => expect(servers['conn-101'].get).toHaveBeenCalled());
    expect(screen.getByRole('combobox', { name: /Prometheus connection/ })).toHaveTextContent(
      'conn-101',
    );
  });

  it.each([
    ['HTTP 500', () => Response.json({ error: 'Write failed' }, { status: 500 }), 'Write failed'],
    [
      'network failure',
      () => {
        throw new TypeError('Failed to fetch');
      },
      'Try the Remove panel action again after the saved panels reload.',
    ],
    ['HTTP 200 error body', () => Response.json({ error: 'Invalid save' }), 'Invalid save'],
  ] as const)(
    'reports a failed panel removal (%s) and clears it after retry',
    async (_, fail, detail) => {
      const prod = new PanelServer([cpu, memory]);
      prod.post.mockImplementationOnce(async () => fail());
      renderMetrics({ prod });

      await screen.findByText('CPU');
      const removeCPU = () => screen.getAllByRole('button', { name: 'Remove panel' })[0]!;
      const reload = deferNext(prod.get);
      fireEvent.click(removeCPU());
      await expectPost(prod, 1, [memory]);
      await screen.findByLabelText('Loading saved panels');
      expect(prod.get).toHaveBeenCalledTimes(2);
      reload([cpu, memory]);

      await waitFor(() => expect(removeCPU()).toBeEnabled());
      expect(screen.getByText('CPU')).toBeInTheDocument();
      expect(screen.getByText('Memory')).toBeInTheDocument();
      const alert = screen.queryByRole('alert');
      expect(alert).toHaveTextContent('Could not save panel removal');
      expect(alert).toHaveTextContent(detail);

      fireEvent.click(removeCPU());
      await expectPost(prod, 2, [memory]);
      await waitFor(() => expect(screen.queryByText('CPU')).not.toBeInTheDocument());
      expect(screen.getByText('Memory')).toBeInTheDocument();
      expect(screen.queryByRole('alert')).not.toBeInTheDocument();
      expect(prod.get).toHaveBeenCalledTimes(3);
    },
  );

  it('keeps a successful panel removal free of error feedback', async () => {
    const prod = new PanelServer([cpu]);
    renderMetrics({ prod });

    fireEvent.click(await screen.findByRole('button', { name: 'Remove panel' }));
    await expectPost(prod, 1, []);
    await screen.findByText('No panels yet');
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(prod.get).toHaveBeenCalledTimes(2);
  });

  it('discards a pending panel removal error when the connection changes', async () => {
    const prod = new PanelServer([cpu]);
    const staging = new PanelServer([memory]);
    const fail = deferNext(prod.post);
    renderMetrics({ prod, staging });

    fireEvent.click(await screen.findByRole('button', { name: 'Remove panel' }));
    await expectPost(prod, 1, []);
    fireEvent.mouseDown(screen.getByRole('combobox', { name: /Prometheus connection/ }));
    fireEvent.click(await screen.findByRole('option', { name: 'staging' }));
    await screen.findByText('Memory');

    await act(async () => {
      fail({ error: 'Prod save failed' }, 500);
      await Promise.all(store.dispatch(api.util.getRunningMutationsThunk()));
    });
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();

    fireEvent.mouseDown(screen.getByRole('combobox', { name: /Prometheus connection/ }));
    fireEvent.click(await screen.findByRole('option', { name: 'prod' }));
    await screen.findByText('CPU');
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it.each([
    [500, false],
    [200, true],
  ])(
    'clears a panel removal error only after Add panel saves (failure: %s, dismissed: %s)',
    async (status, dismissed) => {
      const prod = new PanelServer([cpu, memory]);
      prod.post.mockResolvedValueOnce(Response.json({ error: 'Remove failed' }, { status: 500 }));
      renderMetrics({ prod });

      await screen.findByText('CPU');
      fireEvent.click(screen.getAllByRole('button', { name: 'Remove panel' })[0]!);
      expect(await screen.findByText('Could not save panel removal')).toBeInTheDocument();
      await waitFor(() => expect(button('Add metric')).toBeEnabled());

      openDraft();
      prod.post.mockResolvedValueOnce(Response.json({ error: 'Add failed' }, { status }));
      await waitFor(() => expect(button('Add panel')).toBeEnabled());
      click('Add panel');
      await screen.findByText('Add failed');
      expect(screen.getByText('Could not save panel removal')).toBeInTheDocument();

      await waitFor(() => expect(button('Add panel')).toBeEnabled());
      const save = deferNext(prod.post);
      click('Add panel');
      prod.panels = await expectPost(prod, 3, [cpu, memory, draftPanel()]);
      expect(screen.getByText('Could not save panel removal')).toBeInTheDocument();
      if (dismissed) fireEvent.keyDown(document.activeElement!, { key: 'Escape' });
      save(prod.panels);
      await waitFor(() => expect(screen.queryByLabelText('Panel title')).toBeNull());
      await waitFor(() => expect(screen.queryByText('Could not save panel removal')).toBeNull());
    },
  );

  it('shows a panel removal error in the open drawer and on the page after it closes', async () => {
    const prod = new PanelServer([cpu]);
    const fail = deferNext(prod.post);
    renderMetrics({ prod });

    fireEvent.click(await screen.findByRole('button', { name: 'Remove panel' }));
    await expectPost(prod, 1, []);
    openDraft();
    fail({ error: 'Remove failed' }, 500);
    await screen.findByText('Remove failed');
    const alert = screen.getByRole('alert');
    expect(alert).toHaveTextContent('Could not save panel removal');
    expect(screen.getByRole('presentation')).toContainElement(alert);
    expect(screen.getAllByText('Could not save panel removal')).toHaveLength(1);
    expect(title()).toHaveValue(draft.title);

    fireEvent.keyDown(document.activeElement!, { key: 'Escape' });
    await waitFor(() => expect(screen.queryByLabelText('Panel title')).toBeNull());
    expect(await screen.findByRole('alert')).toHaveTextContent('Remove failed');
    expect(screen.getAllByText('Could not save panel removal')).toHaveLength(1);
  });

  it('reports a panel removal error again when the retry fails', async () => {
    const prod = new PanelServer([cpu]);
    prod.post.mockResolvedValueOnce(Response.json({ error: 'First failure' }, { status: 500 }));
    renderMetrics({ prod });

    fireEvent.click(await screen.findByRole('button', { name: 'Remove panel' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('First failure');
    await waitFor(() => expect(button('Remove panel')).toBeEnabled());

    const fail = deferNext(prod.post);
    click('Remove panel');
    await expectPost(prod, 2, []);
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(button('Remove panel')).toBeDisabled();
    click('Remove panel');
    expect(prod.post).toHaveBeenCalledTimes(2);

    fail({ error: 'Second failure' }, 500);
    expect(await screen.findByRole('alert')).toHaveTextContent('Second failure');
    await waitFor(() => expect(button('Remove panel')).toBeEnabled());
    expect(screen.getByText('CPU')).toBeInTheDocument();
  });

  it('keeps a panel removal error when a save for the previous connection succeeds', async () => {
    const prod = new PanelServer([cpu]);
    const staging = new PanelServer([memory]);
    const removeFailure = () => Response.json({ error: 'Remove failed' }, { status: 500 });
    prod.post.mockResolvedValueOnce(removeFailure());
    renderMetrics({ prod, staging });

    fireEvent.click(await screen.findByRole('button', { name: 'Remove panel' }));
    await screen.findByText('Could not save panel removal');
    await waitFor(() => expect(button('Add metric')).toBeEnabled());
    openDraft();
    await waitFor(() => expect(button('Add panel')).toBeEnabled());
    const save = deferNext(prod.post);
    click('Add panel');
    const saved = await expectPost(prod, 2, [cpu, draftPanel()]);
    fireEvent.keyDown(document.activeElement!, { key: 'Escape' });
    fireEvent.mouseDown(await screen.findByRole('combobox', { name: /Prometheus connection/ }));
    fireEvent.click(await screen.findByRole('option', { name: 'staging' }));
    await screen.findByText('Memory');
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();

    staging.post.mockResolvedValueOnce(removeFailure());
    fireEvent.click(await screen.findByRole('button', { name: 'Remove panel' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Remove failed');

    await act(async () => {
      save(saved);
      await Promise.all(store.dispatch(api.util.getRunningMutationsThunk()));
    });
    expect(screen.getByRole('alert')).toHaveTextContent('Could not save panel removal');
  });

  it.each([false, true])('isolates connection writes (staging pending: %s)', async (pending) => {
    const staging = new PanelServer([cpu]);
    const survivor = { ...cpu, title: 'Prod CPU' };
    const prod = new PanelServer([memory]);
    const saved = deferNext(staging.post);
    const { rerender } = renderMetrics({ prod, staging });
    const selectConnection = async (name: string) => {
      fireEvent.mouseDown(screen.getByRole('combobox', { name: /Prometheus connection/ }));
      fireEvent.click(await screen.findByRole('option', { name }));
    };
    await screen.findByText('Memory');
    await selectConnection('staging');
    await screen.findByText('CPU');
    if (pending) {
      act(() => {
        button('Remove panel').click();
        button('Remove panel').click();
      });
      await expectPost(staging, 1, []);
    }
    const load = deferNext(prod.get);
    await selectConnection('prod');
    expect(button('Add metric')).toBeDisabled();
    expect(screen.queryByText('CPU')).toBeNull();
    expect(screen.queryByText('No panels yet')).toBeNull();
    load([memory, survivor]);
    await screen.findByText('Prod CPU');
    expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull();
    fireEvent.click(screen.getAllByRole('button', { name: 'Remove panel' })[0]!);
    await expectPost(prod, 1, [survivor]);
    expect(staging.post).toHaveBeenCalledTimes(Number(pending));
    if (pending) await readPanels('prod');
    else await waitFor(() => expect(screen.queryByText('Memory')).toBeNull());
    await screen.findByText('Prod CPU');
    if (!pending) return;
    openDraft('Discard me');
    const stagingTag = { type: 'PrometheusPanels' as const, id: 'staging' };
    const [cached] = api.util.selectInvalidatedBy(store.getState(), [stagingTag]);
    store.dispatch(api.internalActions.removeQueryResult(cached!));
    const stale = deferNext(staging.get);
    setConnections('staging');
    rerender(<TelemetryMetrics />);
    await waitFor(() => expect(staging.get).toHaveBeenCalledTimes(2));
    saved([]);
    await Promise.all(store.dispatch(api.util.getRunningMutationsThunk()));
    stale([cpu]);
    expect(await screen.findByRole('button', { name: 'Retry' })).toBeEnabled();
    expect(button('Remove panel')).toBeDisabled();
    openDraft();
    const fresh = deferNext(staging.get);
    click('Retry');
    await expectRefetchingDraft();
    fresh([]);
    await saveAndClose(staging, 2, [draftPanel()]);
  });

  it.each([['Add metric', 'Explore metrics'], ['Add panel'], ['Remove panel']])(
    'checks the live list on a stale %s click',
    async (...controls) => {
      const opening = controls.includes('Explore metrics');
      const adding = controls.includes('Add panel');
      const prod = new PanelServer(opening ? [] : [cpu]);
      renderMetrics({ prod });
      await screen.findByText(opening ? 'No panels yet' : 'CPU');
      if (adding) openDraft();
      const clickStale = () =>
        controls.forEach((name) => {
          expect(button(name)).toBeEnabled();
          button(name).click();
        });
      const failure = { error: 'Read failed' };
      prod.get.mockResolvedValueOnce(Response.json(failure));
      await act(async () => {
        store.dispatch(api.util.invalidateTags([{ type: 'PrometheusPanels', id: 'prod' }]));
        const read = endpoint.select(args);
        expect(read(store.getState()).isLoading).toBe(true);
        clickStale();
        await store.dispatch(api.util.getRunningQueryThunk('getPrometheusPanels', args));
        expect(read(store.getState()).error).toMatchObject({ status: 200, data: failure });
        clickStale();
        expect(prod.post).not.toHaveBeenCalled();
        if (opening) return;
        prod.panels = [cpu, memory];
        await readPanels('prod', true);
        expect(screen.queryByText('Memory')).toBeNull();
        clickStale();
      });
      if (opening) {
        expect(screen.queryByLabelText('Panel title')).toBeNull();
        expect(await screen.findByRole('alert')).toHaveTextContent('Read failed');
        expect(button('Add metric')).toBeDisabled();
        expect(screen.queryByText('No panels yet')).toBeNull();
        click('Retry');
        await screen.findByText('No panels yet');
        openDraft(draft.title, 'Explore metrics');
        await saveAndClose(prod, 1, [draftPanel()]);
      } else await expectPost(prod, 1, adding ? [cpu, memory, draftPanel()] : [memory]);
    },
  );

  async function submitDraft() {
    const prod = new PanelServer([cpu]);
    const staging = new PanelServer();
    const save = deferNext(prod.post);
    renderMetrics({ prod, staging });
    await screen.findByText('CPU');
    openDraft();
    button('Add panel').focus();
    click('Add panel');
    return { prod, staging, save, panels: await expectPost(prod, 1, [cpu, draftPanel()]) };
  }

  it.each([200, 500])('retries a failed save (%s) in place', async (status) => {
    const { prod, save, panels } = await submitDraft();
    const submitted = panels[1]!;
    expect(title()).toBeDisabled();
    expect(expr()).toBeDisabled();
    expect(screen.getByLabelText('Unit (optional)')).toBeDisabled();
    const chartType = screen.getByRole('combobox', { name: /Visualization/ });
    for (const control of [button('Add panel'), button('process_cpu_seconds_total'), chartType]) {
      expect(control).toHaveAttribute('aria-disabled', 'true');
    }
    const reread = deferNext(prod.get);
    save({ error: 'Write failed' }, status);
    await screen.findByText('Write failed');
    await expectRefetchingDraft();
    reread({ error: 'Read failed' }, 503);
    await screen.findByText('Read failed');
    expect(screen.queryByText('CPU')).toBeNull();
    expectDraft();
    const moved = { ...submitted, gridPos: { ...cpu.gridPos, y: 16 } };
    prod.panels = status === 500 ? [moved, memory] : [memory];
    click('Retry');
    change(title(), 'Revised');
    const added = draftPanel('Revised', submitted.id);
    const retry = status === 500 ? [{ ...moved, title: 'Revised' }, memory] : [memory, added];
    await saveAndClose(prod, 2, retry);
  });

  it.each([true, false])('preserves a new draft after dismissal (saved: %s)', async (success) => {
    const { prod, staging, save, panels } = await submitDraft();
    expect(button('Add panel')).not.toHaveAttribute('disabled');
    expect(button('Add panel')).toHaveFocus();
    click('Add panel');
    if (success) fireEvent.keyDown(document.activeElement!, { key: 'Escape' });
    else fireEvent.click(document.querySelector('.MuiBackdrop-root')!);
    const remove = await screen.findByRole('button', { name: 'Remove panel' });
    expect(remove).toBeDisabled();
    fireEvent.click(remove);
    openDraft('Another panel');
    expect(button('Add panel')).toBeDisabled();
    click('Add panel');
    expect(prod.post).toHaveBeenCalledTimes(1);
    const release = deferNext(staging.get);
    readPanels('staging');
    await readPanels('prod', true);
    if (success) prod.panels = panels;
    save(success ? panels : { error: 'Earlier write failed' }, success ? 200 : 503);
    await screen.findByText('CPU');
    expect(await screen.findByRole('button', { name: 'Retry' })).toBeEnabled();
    expect(button('Add panel')).toBeDisabled();
    const fresh = deferNext(prod.get);
    release([]);
    await expectRefetchingDraft('Another panel');
    expect(screen.queryByRole('alert')).toBeNull();
    fresh(prod.panels);
    await saveAndClose(prod, 2, [...prod.panels, draftPanel('Another panel')]);
  });
});
