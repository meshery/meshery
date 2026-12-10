import React from 'react';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterAll, afterEach, describe, expect, it, vi } from 'vitest';
import { configureStore } from '@reduxjs/toolkit';
import { Provider } from 'react-redux';
import api, { panelWrites } from '@/rtk-query/telemetryPrometheus';
import { SistentThemeProvider } from '@sistent/sistent';
import type { MetricPanel } from './types';

const useGetConnectionsQuery = vi.fn();
vi.hoisted(() => vi.stubEnv('RTK_MESHERY_ENDPOINT_PREFIX', 'http://localhost'));
afterAll(() => vi.unstubAllEnvs());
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

vi.mock('@sistent/sistent', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@sistent/sistent')>()),
  useHasPermission: () => true,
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
  change(title(), name);
  change(expr(), draft.expr);
}
function expectDraft(name = draft.title) {
  expect(title()).toHaveValue(name);
  expect(expr()).toHaveValue(draft.expr);
}

const draftPanel = (name = draft.title) => expect.objectContaining({ ...draft, title: name });
function panelServer(...panels: MetricPanel[]) {
  const server = {
    panels,
    get: vi.fn(async (): Promise<Response> => Response.json(server.panels)),
    post: vi.fn(async (next: MetricPanel[]): Promise<Response> => {
      server.panels = next;
      return Response.json(next);
    }),
  };
  return server;
}
function deferNext(request: { mockReturnValueOnce(value: Promise<Response>): unknown }) {
  const response = Promise.withResolvers<Response>();
  request.mockReturnValueOnce(response.promise);
  return (body: unknown, status = 200) => response.resolve(Response.json(body, { status }));
}

type PanelServer = ReturnType<typeof panelServer>;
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
    middleware: (getDefaultMiddleware) => getDefaultMiddleware().concat(api.middleware),
  });
let store: ReturnType<typeof makeStore>;
const runningRead = (connectionID: string) =>
  store.dispatch(api.util.getRunningQueryThunk('getPrometheusPanels', { connectionID }));

const readPanels = (connectionID: string, forceRefetch = false) =>
  store.dispatch(endpoint.initiate({ connectionID }, { subscribe: false, forceRefetch }));
const runningWrites = () => Promise.all(store.dispatch(api.util.getRunningMutationsThunk()));

function renderMetrics(servers: Record<string, PanelServer> = {}) {
  vi.stubGlobal('fetch', async (request: Request) => {
    const path = new URL(request.url).pathname;
    if (!path.endsWith('/panels')) return Response.json({});
    const id = Object.keys(servers).find((id) => path === `/api/telemetry/prometheus/${id}/panels`);
    if (!id) return new Response(null, { status: 404 });
    if (request.method === 'GET') return servers[id]!.get();
    if (request.method === 'POST') return servers[id]!.post(await request.json());
    return new Response(null, { status: 405 });
  });
  const setConnections = (...ids: string[]) =>
    useGetConnectionsQuery.mockReturnValue({
      data: { connections: ids.map((id) => ({ id, name: id, kind: 'prometheus' })) },
    });
  setConnections(...Object.keys(servers));
  store = makeStore();
  const { rerender } = render(<TelemetryMetrics />, {
    wrapper: ({ children }) => (
      <Provider store={store}>
        <SistentThemeProvider initialMode="light">{children}</SistentThemeProvider>
      </Provider>
    ),
  });
  return (...ids: string[]) => {
    setConnections(...ids);
    rerender(<TelemetryMetrics />);
  };
}

describe('TelemetryMetrics', () => {
  it('shows the empty state and lists prometheus connections with a plain kind filter', () => {
    renderMetrics();

    expect(screen.getByTestId('telemetry-prometheus-empty')).toBeInTheDocument();
    expect(screen.getByText('No Prometheus connections yet')).toBeInTheDocument();
    // #20617: plain ?kind=prometheus, not JSON.stringify(['prometheus'])
    expect(useGetConnectionsQuery).toHaveBeenCalledWith(
      { kind: 'prometheus', pageSize: 100 },
      { skip: false },
    );
  });

  it.each([false, true])('isolates connection writes (staging pending: %s)', async (pending) => {
    const staging = panelServer(cpu);
    const survivor = { ...cpu, title: 'Prod CPU' };
    const prod = panelServer(memory, survivor);
    const load = deferNext(prod.get);
    const saved = deferNext(staging.post);
    const connections = renderMetrics({ staging, prod });
    await screen.findByText('CPU');
    if (pending) {
      const remove = button('Remove panel');
      act(() => {
        remove.click();
        remove.click();
      });
      await expectPost(staging, 1, []);
    }
    fireEvent.mouseDown(screen.getByRole('combobox', { name: /Prometheus connection/ }));
    fireEvent.click(await screen.findByRole('option', { name: 'prod' }));
    expect(button('Add metric')).toBeDisabled();
    expect(screen.queryByText('CPU')).toBeNull();
    expect(screen.queryByText('No panels yet')).toBeNull();
    expect(prod.post).not.toHaveBeenCalled();
    load(prod.panels);
    await screen.findByText('Memory');
    expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull();
    fireEvent.click(screen.getAllByRole('button', { name: 'Remove panel' })[0]!);
    await expectPost(prod, 1, [survivor]);
    expect(staging.post).toHaveBeenCalledTimes(Number(pending));
    if (!pending) {
      await waitFor(() => expect(screen.queryByText('Memory')).toBeNull());
      expect(await screen.findByText('Prod CPU')).toBeInTheDocument();
      return;
    }

    await readPanels('prod');
    await waitFor(() => expect(button('Add metric')).toBeEnabled());
    openDraft('Discard me');
    const [cached] = api.util.selectInvalidatedBy(store.getState(), [
      { type: 'PrometheusPanels', id: 'staging' },
    ]);
    store.dispatch(api.internalActions.removeQueryResult({ queryCacheKey: cached!.queryCacheKey }));
    const stale = deferNext(staging.get);
    connections('staging');
    await waitFor(() => expect(staging.get).toHaveBeenCalledTimes(2));
    const writing = runningWrites();
    saved([]);
    await writing;
    stale([cpu]);
    expect(await screen.findByRole('button', { name: 'Retry' })).toBeEnabled();
    expect(button('Remove panel')).toBeDisabled();
    click('Add metric');
    expect(title()).toHaveValue('');
    expect(expr()).toHaveValue('');
    change(title(), draft.title);
    change(expr(), draft.expr);
    const fresh = deferNext(staging.get);
    click('Retry');
    await screen.findByLabelText('Loading saved panels');
    expect(button('Add panel')).toBeDisabled();
    expectDraft();
    fresh([]);
    await saveAndClose(staging, 2, [draftPanel()]);
  });

  it.each([['Add metric', 'Explore metrics'], ['Add panel'], ['Remove panel']])(
    'checks the live list on a stale %s click',
    async (...controls) => {
      const opening = controls.includes('Explore metrics');
      const adding = controls.includes('Add panel');
      const prod = opening ? panelServer() : panelServer(cpu);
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
        await runningRead('prod');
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
      } else {
        const expected = adding ? [cpu, memory, draftPanel()] : [memory];
        await expectPost(prod, 1, expected);
      }
    },
  );

  it.each([200, 500])(
    'preserves the draft and retries a %s save error in place',
    async (status) => {
      const prod = panelServer(cpu);
      const save = deferNext(prod.post);
      renderMetrics({ prod });
      await screen.findByText('CPU');
      openDraft();
      click('Add panel');
      const submitted = (await expectPost(prod, 1, [cpu, draftPanel()]))[1]!;
      expect(submitted.id).toEqual(expect.any(String));
      expect(title()).toBeDisabled();
      expect(expr()).toBeDisabled();
      expect(button('Add panel')).toBeDisabled();
      expect(screen.getByLabelText('Unit (optional)')).toBeDisabled();
      const visualization = screen.getByRole('combobox', { name: /Visualization/ });
      for (const control of [button('process_cpu_seconds_total'), visualization]) {
        expect(control).toHaveAttribute('aria-disabled', 'true');
      }
      const reread = deferNext(prod.get);
      save({ error: 'Write failed' }, status);
      expect(await screen.findByText('Write failed')).toBeInTheDocument();
      await screen.findByLabelText('Loading saved panels');
      expectDraft();
      expect(title()).toBeEnabled();
      expect(expr()).toBeEnabled();
      expect(button('Add panel')).toBeDisabled();
      reread({ error: 'Read failed' }, 503);
      await screen.findByText('Read failed');
      expect(screen.queryByText('CPU')).toBeNull();
      expectDraft();
      expect(button('Add panel')).toBeDisabled();
      const moved = { ...submitted, gridPos: { ...cpu.gridPos, y: 16 } };
      prod.panels = status === 500 ? [moved, memory] : [memory];
      click('Retry');
      await waitFor(() => expect(button('Add panel')).toBeEnabled());
      change(title(), 'Revised');
      const revised = { ...draft, title: 'Revised', id: submitted.id };
      const expected =
        status === 500
          ? [{ ...moved, ...revised }, memory]
          : [memory, expect.objectContaining(revised)];
      await saveAndClose(prod, 2, expected);
    },
  );

  it.each(['success', 'failure'])('ignores late %s after explicit dismissal', async (outcome) => {
    const prod = panelServer(cpu);
    const save = deferNext(prod.post);
    const staging = panelServer();
    renderMetrics({ prod, staging });
    await screen.findByText('CPU');
    openDraft();
    click('Add panel');
    if (outcome === 'success') fireEvent.keyDown(button('Preview'), { key: 'Escape' });
    else fireEvent.click(document.querySelector('.MuiBackdrop-root')!);
    const remove = await screen.findByRole('button', { name: 'Remove panel' });
    expect(remove).toBeDisabled();
    fireEvent.click(remove);
    openDraft('Another panel');
    expect(button('Add panel')).toBeDisabled();
    click('Add panel');
    const submitted = await expectPost(prod, 1, [cpu, draftPanel()]);
    const release = deferNext(staging.get);
    const otherRead = readPanels('staging');
    await readPanels('prod', true);
    const success = outcome === 'success';
    if (success) prod.panels = submitted;
    save(success ? submitted : { error: 'Earlier write failed' }, success ? 200 : 503);
    await screen.findByText('CPU');
    expect(await screen.findByRole('button', { name: 'Retry' })).toBeEnabled();
    expect(button('Add panel')).toBeDisabled();
    const fresh = deferNext(prod.get);
    release([]);
    await otherRead;
    await screen.findByLabelText('Loading saved panels');
    expectDraft('Another panel');
    expect(screen.queryByRole('alert')).toBeNull();
    expect(button('Add panel')).toBeDisabled();
    fresh(prod.panels);
    await saveAndClose(prod, 2, [...prod.panels, draftPanel('Another panel')]);
  });
});
