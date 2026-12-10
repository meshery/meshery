import React from 'react';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterAll, afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { configureStore } from '@reduxjs/toolkit';
import { Provider } from 'react-redux';
import api, { panelWrites } from '@/rtk-query/telemetryPrometheus';
import { SistentThemeProvider } from '@sistent/sistent';
import type { MetricPanel } from './types';

const useGetConnectionsQuery = vi.fn();
vi.hoisted(() => vi.stubEnv('RTK_MESHERY_ENDPOINT_PREFIX', 'http://localhost'));
afterAll(() => vi.unstubAllEnvs());
afterEach(() => vi.unstubAllGlobals());
const fetchPanels = vi.fn();
const updatePanels = vi.fn();
const useUpdatePanels = vi.fn();
const draft = { title: 'New panel', expr: 'up', type: 'timeseries' };

vi.mock('@/rtk-query/connection', () => ({
  useGetConnectionsQuery: (...args: unknown[]) => useGetConnectionsQuery(...args),
}));

vi.mock('@/rtk-query/telemetryPrometheus', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/rtk-query/telemetryPrometheus')>()),
  useQueryPrometheusRangeBatchQuery: () => ({}),
  useLazyQueryPrometheusRangeQuery: () => [vi.fn(), {}],
  useListPrometheusMetricsQuery: () => ({ data: ['process_cpu_seconds_total'] }),
  usePrometheusMetricMetadataQuery: () => ({}),
  usePingPrometheusConnectionQuery: () => ({ data: { reachable: true } }),
  useUpdatePrometheusPanelsMutation: () => useUpdatePanels(),
}));

vi.mock('@/utils/context/ConnectionWizardContextProvider', () => ({
  useConnectionWizardModal: () => ({ openCreateConnection: vi.fn() }),
}));

vi.mock('../../general/error-404/index', () => ({
  default: () => <div data-testid="default-error" />,
}));

vi.mock('../common/ConnectionPicker', () => ({
  default: ({ onChange }: { onChange: (id: string) => void }) => (
    <button onClick={() => onChange('prod')}>Select production</button>
  ),
}));
vi.mock('../common/PingStatus', () => ({ default: () => <div /> }));
vi.mock('../common/TimeRangePicker', () => ({ default: () => <div /> }));
vi.mock('../common/RefreshControl', () => ({ default: () => <div /> }));
vi.mock('../common/TimeSeriesChart', () => ({ default: () => null }));

vi.mock('@sistent/sistent', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@sistent/sistent')>()),
  useHasPermission: () => true,
}));

import TelemetryMetrics from './index';

const renderMetrics = () => {
  const store = configureStore({
    reducer: { [api.reducerPath]: api.reducer, panelWrites },
    middleware: (getDefaultMiddleware) => getDefaultMiddleware().concat(api.middleware),
  });
  const view = render(<TelemetryMetrics />, {
    wrapper: ({ children }) => (
      <Provider store={store}>
        <SistentThemeProvider initialMode="light">{children}</SistentThemeProvider>
      </Provider>
    ),
  });
  return { ...view, store };
};

const enterDraft = () => {
  fireEvent.change(screen.getByLabelText('Panel title'), { target: { value: draft.title } });
  fireEvent.change(screen.getByPlaceholderText('PromQL expression'), {
    target: { value: draft.expr },
  });
};

describe('TelemetryMetrics', () => {
  beforeEach(() => {
    vi.stubGlobal('fetch', fetchPanels.mockReset());
    updatePanels.mockReset().mockReturnValue({ unwrap: () => Promise.resolve() });
    useUpdatePanels.mockReset().mockReturnValue([updatePanels]);
    useGetConnectionsQuery.mockReset();
    useGetConnectionsQuery.mockReturnValue({ data: { connections: [] }, isLoading: false });
  });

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

  function setConnections(...ids: string[]) {
    useGetConnectionsQuery.mockReturnValue({
      data: { connections: ids.map((id) => ({ id, name: id, kind: 'prometheus' })) },
    });
  }

  it('blocks edits until the selected connection loads, then removes only its own panel', async () => {
    setConnections('staging', 'prod');
    useUpdatePanels.mockImplementation(api.useUpdatePrometheusPanelsMutation);
    const staging = [{ id: 'a', title: 'Staging CPU' }];
    const prod = [
      { id: 'b', title: 'Prod CPU' },
      { id: 'c', title: 'Prod memory' },
    ];
    const stagingPath = '/api/telemetry/prometheus/staging/panels';
    const prodPath = '/api/telemetry/prometheus/prod/panels';
    const prodRead = Promise.withResolvers<void>();
    const post = vi.fn();
    let prodPanels = prod;
    fetchPanels.mockImplementation(async (request: Request) => {
      const path = new URL(request.url).pathname;
      if (request.method === 'POST') {
        const body = await request.json();
        post(path, body);
        if (path === prodPath) prodPanels = body;
        return Response.json(body);
      }
      if (request.method === 'GET' && path === stagingPath) return Response.json(staging);
      if (request.method === 'GET' && path === prodPath) {
        await prodRead.promise;
        return Response.json(prodPanels);
      }
      return new Response(null, { status: 404 });
    });
    renderMetrics();
    expect(await screen.findByText('Staging CPU')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Remove panel' })).toBeEnabled();
    fireEvent.click(screen.getByRole('button', { name: 'Select production' }));
    expect(screen.queryByText('Staging CPU')).toBeNull();
    expect(screen.getByRole('button', { name: 'Add metric' })).toBeDisabled();
    expect(screen.queryByText('No panels yet')).toBeNull();
    expect(post).not.toHaveBeenCalled();

    prodRead.resolve();
    await screen.findByText('Prod CPU');
    fireEvent.click(screen.getAllByRole('button', { name: 'Remove panel' })[0]!);
    await waitFor(() => expect(post).toHaveBeenCalledExactlyOnceWith(prodPath, [prod[1]]));
    await waitFor(() => expect(screen.queryByText('Prod CPU')).not.toBeInTheDocument());
    expect(await screen.findByText('Prod memory')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Remove panel' })).toBeEnabled();
  });

  it('blocks a second remove synchronously and lets another connection write', async () => {
    setConnections('staging', 'prod');
    useUpdatePanels.mockImplementation(api.useUpdatePrometheusPanelsMutation);
    const stagingSave = Promise.withResolvers<void>();
    const post = vi.fn();
    const saved: Record<string, { id: string; title: string }[]> = {
      staging: [{ id: 'a', title: 'Staging CPU' }],
      prod: [{ id: 'b', title: 'Prod CPU' }],
    };
    fetchPanels.mockImplementation(async (request: Request) => {
      const connection = new URL(request.url).pathname.split('/').at(-2)!;
      if (request.method === 'POST') {
        const body = await request.json();
        post(connection, body);
        if (connection === 'staging') await stagingSave.promise;
        saved[connection] = body;
      }
      return Response.json(saved[connection]);
    });
    renderMetrics();
    const remove = await screen.findByRole('button', { name: 'Remove panel' });
    act(() => {
      remove.click();
      remove.click();
    });
    fireEvent.click(screen.getByRole('button', { name: 'Select production' }));
    await screen.findByText('Prod CPU');
    fireEvent.click(screen.getByRole('button', { name: 'Remove panel' }));
    await waitFor(() =>
      expect(post.mock.calls).toEqual([
        ['staging', []],
        ['prod', []],
      ]),
    );
    stagingSave.resolve();
    expect(await screen.findByText('No panels yet')).toBeInTheDocument();
  });

  it('keeps both editor entry points closed when a refetch precedes the click', async () => {
    setConnections('prod');
    fetchPanels
      .mockResolvedValueOnce(Response.json([]))
      .mockResolvedValueOnce(Response.json({}, { status: 503 }));
    const { store } = renderMetrics();
    await screen.findByRole('button', { name: 'Explore metrics' });
    const endpoint = api.endpoints.getPrometheusPanels;
    const args = { connectionID: 'prod' };
    const select = endpoint.select(args);
    const clickBoth = () => {
      for (const name of ['Add metric', 'Explore metrics']) {
        const button = screen.getByRole('button', { name });
        expect(button).toBeEnabled();
        button.click();
      }
    };

    await act(async () => {
      const read = store.dispatch(
        endpoint.initiate(args, { subscribe: false, forceRefetch: true }),
      );
      expect(select(store.getState()).status).toBe('pending');
      clickBoth();
      await read;
      expect(select(store.getState()).status).toBe('rejected');
      clickBoth();
    });
    expect(screen.queryByLabelText('Panel title')).not.toBeInTheDocument();
    expect(await screen.findByRole('button', { name: 'Retry' })).toBeEnabled();
  });

  it('allows the first panel only after a successful empty read', async () => {
    setConnections('prod');
    const initialRead = Promise.withResolvers<Response>();
    fetchPanels.mockReturnValueOnce(initialRead.promise).mockResolvedValueOnce(Response.json([]));
    renderMetrics();
    expect(screen.getByRole('button', { name: 'Add metric' })).toBeDisabled();
    expect(screen.queryByText('No panels yet')).toBeNull();

    initialRead.resolve(Response.json({}, { status: 503 }));
    expect(await screen.findByRole('alert')).toHaveTextContent(/panels/i);
    expect(screen.getByRole('button', { name: 'Add metric' })).toBeDisabled();
    expect(screen.queryByText('No panels yet')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(updatePanels).not.toHaveBeenCalled();

    fireEvent.click(await screen.findByRole('button', { name: 'Explore metrics' }));
    enterDraft();
    fireEvent.click(screen.getByRole('button', { name: 'Add panel' }));
    expect(updatePanels).toHaveBeenCalledExactlyOnceWith({
      connectionID: 'prod',
      panels: [expect.objectContaining(draft)],
    });
  });

  it('keeps the draft and blocks replacements until Retry loads fresh panels', async () => {
    setConnections('prod');
    const cached = [{ id: 'a', title: 'Cached CPU' }];
    const fresh = [{ id: 'b', title: 'Fresh memory' }];
    const refetch = Promise.withResolvers<Response>();
    fetchPanels
      .mockResolvedValueOnce(Response.json(cached))
      .mockReturnValueOnce(refetch.promise)
      .mockResolvedValueOnce(Response.json(fresh));
    const { store } = renderMetrics();
    await screen.findByRole('button', { name: 'Remove panel' });
    fireEvent.click(screen.getByRole('button', { name: 'Add metric' }));
    enterDraft();
    const read = store.dispatch(
      api.endpoints.getPrometheusPanels.initiate({ connectionID: 'prod' }, { forceRefetch: true }),
    );
    await waitFor(() => expect(screen.getByRole('button', { name: 'Add panel' })).toBeDisabled());

    const expectDraftBlocked = () => {
      expect(screen.getByLabelText('Panel title')).toBeEnabled();
      expect(screen.getByPlaceholderText('PromQL expression')).toBeEnabled();
      expect(screen.getByLabelText('Panel title')).toHaveValue(draft.title);
      expect(screen.getByPlaceholderText('PromQL expression')).toHaveValue(draft.expr);
      expect(screen.getByText('Add metric').closest('button')).toBeDisabled();
      expect(screen.queryByText('Cached CPU')).not.toBeInTheDocument();
      const save = screen.getByRole('button', { name: 'Add panel' });
      expect(save).toBeDisabled();
      fireEvent.click(save);
      expect(updatePanels).not.toHaveBeenCalled();
    };
    expectDraftBlocked();
    refetch.resolve(Response.json({}, { status: 503 }));
    await screen.findByRole('button', { name: 'Retry' });
    expectDraftBlocked();
    read.unsubscribe();

    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Add panel' })).toBeEnabled());
    fireEvent.click(screen.getByRole('button', { name: 'Add panel' }));
    expect(updatePanels).toHaveBeenCalledExactlyOnceWith({
      connectionID: 'prod',
      panels: [...fresh, expect.objectContaining(draft)],
    });
  });

  it.each(['add', 'remove'])(
    'checks the live panel list before a stale %s click',
    async (action) => {
      setConnections('prod');
      const cpu = { id: 'a', title: 'CPU' };
      const memory = { id: 'b', title: 'Memory' };
      fetchPanels
        .mockResolvedValueOnce(Response.json([cpu]))
        .mockResolvedValueOnce(Response.json({}, { status: 503 }))
        .mockResolvedValueOnce(Response.json([cpu, memory]));
      const { store } = renderMetrics();
      await screen.findByRole('button', { name: 'Remove panel' });
      if (action === 'add') {
        fireEvent.click(screen.getByRole('button', { name: 'Add metric' }));
        enterDraft();
      }
      const args = { connectionID: 'prod' };
      const endpoint = api.endpoints.getPrometheusPanels;
      const select = endpoint.select(args);
      const refetch = () =>
        store.dispatch(endpoint.initiate(args, { subscribe: false, forceRefetch: true }));
      const clickEdit = () => {
        const button = screen.getByRole('button', {
          name: action === 'add' ? 'Add panel' : 'Remove panel',
        });
        expect(button).toBeEnabled();
        button.click();
      };

      await act(async () => {
        const failedRead = refetch();
        expect(select(store.getState()).status).toBe('pending');
        clickEdit();
        expect(updatePanels).not.toHaveBeenCalled();
        await failedRead;
        expect(select(store.getState()).status).toBe('rejected');
        clickEdit();
        expect(updatePanels).not.toHaveBeenCalled();
        if (action === 'add') {
          expect(screen.getByLabelText('Panel title')).toHaveValue(draft.title);
          expect(screen.getByPlaceholderText('PromQL expression')).toHaveValue(draft.expr);
        }

        await refetch();
        expect(select(store.getState()).status).toBe('fulfilled');
        expect(screen.queryByText('Memory')).not.toBeInTheDocument();
        clickEdit();
      });
      expect(updatePanels).toHaveBeenCalledExactlyOnceWith({
        connectionID: 'prod',
        panels: action === 'add' ? [cpu, memory, expect.objectContaining(draft)] : [memory],
      });
    },
  );

  it.each([
    { status: 200, written: false },
    { status: 500, written: true },
  ])('keeps the draft and retries once after a $status save error', async ({ status, written }) => {
    setConnections('prod');
    useUpdatePanels.mockImplementation(api.useUpdatePrometheusPanelsMutation);
    const sibling = {
      ...draft,
      id: 'other',
      title: 'Memory',
      gridPos: { x: 0, y: 0, w: 12, h: 8 },
    };
    const moved = { x: 0, y: 16, w: 24, h: 8 };
    let saved: MetricPanel[] = [];
    const firstSave = Promise.withResolvers<Response>();
    const retrySave = Promise.withResolvers<Response>();
    const post = vi
      .fn()
      .mockReturnValueOnce(firstSave.promise)
      .mockReturnValueOnce(retrySave.promise);
    fetchPanels.mockImplementation(async (request: Request) => {
      if (request.method === 'GET') return Response.json(saved);
      const panels = await request.json();
      return post(panels);
    });
    renderMetrics();
    fireEvent.click(await screen.findByRole('button', { name: 'Explore metrics' }));
    enterDraft();
    fireEvent.click(screen.getByRole('button', { name: 'Add panel' }));
    await waitFor(() => expect(post).toHaveBeenCalledTimes(1));
    expect(screen.getByRole('button', { name: 'Add panel' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'process_cpu_seconds_total' })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
    expect(screen.getByRole('combobox', { name: /Visualization/ })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
    expect(screen.getByLabelText('Panel title')).toBeDisabled();
    expect(screen.getByPlaceholderText('PromQL expression')).toBeDisabled();
    expect(screen.getByLabelText('Unit (optional)')).toBeDisabled();
    const [submitted] = post.mock.calls[0][0] as MetricPanel[];
    expect(submitted).toMatchObject({ ...draft, id: expect.any(String) });
    saved = written ? [{ ...submitted, gridPos: moved }, sibling] : [sibling];
    firstSave.resolve(Response.json({ error: 'Panel write failed' }, { status }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Panel write failed');
    expect(screen.getByLabelText('Panel title')).toHaveValue(draft.title);
    expect(screen.getByPlaceholderText('PromQL expression')).toHaveValue(draft.expr);
    await waitFor(() => expect(screen.getByRole('button', { name: 'Add panel' })).toBeEnabled());
    const revised = { ...draft, id: submitted.id, title: 'Revised panel' };
    fireEvent.change(screen.getByLabelText('Panel title'), { target: { value: revised.title } });
    fireEvent.click(screen.getByRole('button', { name: 'Add panel' }));
    await waitFor(() => expect(post).toHaveBeenCalledTimes(2));
    expect(post).toHaveBeenLastCalledWith(
      written
        ? [{ ...revised, gridPos: moved }, sibling]
        : [sibling, expect.objectContaining(revised)],
    );
    expect(screen.getByLabelText('Panel title')).toHaveValue(revised.title);
    saved = post.mock.calls[1][0];
    retrySave.resolve(Response.json(saved));
    await waitFor(() => expect(screen.queryByLabelText('Panel title')).not.toBeInTheDocument());
  });

  it.each(['success', 'failure'])('ignores late %s from a dismissed draft', async (outcome) => {
    setConnections('prod');
    useUpdatePanels.mockImplementation(api.useUpdatePrometheusPanelsMutation);
    const cpu = { ...draft, id: 'a', title: 'CPU', gridPos: { x: 0, y: 0, w: 12, h: 8 } };
    const save = Promise.withResolvers<Response>();
    const batch = Promise.withResolvers<Response>();
    const earlyRead = Promise.withResolvers<Response>();
    const refresh = Promise.withResolvers<void>();
    const post = vi.fn();
    let saved = [cpu];
    const read = vi
      .fn()
      .mockResolvedValueOnce(Response.json(saved))
      .mockReturnValueOnce(earlyRead.promise)
      .mockImplementation(async () => {
        await refresh.promise;
        return Response.json(saved);
      });
    fetchPanels.mockImplementation(async (request: Request) => {
      if (new URL(request.url).pathname.endsWith('/query_range_batch')) return batch.promise;
      if (request.method === 'GET') return read();
      const body = await request.json();
      post(body);
      if (post.mock.calls.length === 1) return save.promise;
      saved = body;
      return Response.json(saved);
    });
    const { store, rerender } = renderMetrics();
    await screen.findByRole('button', { name: 'Remove panel' });
    fireEvent.click(screen.getByRole('button', { name: 'Add metric' }));
    enterDraft();
    fireEvent.click(screen.getByRole('button', { name: 'Add panel' }));
    expect(screen.getByRole('button', { name: 'Add panel' })).toBeDisabled();
    if (outcome === 'success') {
      fireEvent.keyDown(screen.getByRole('button', { name: 'Preview' }), { key: 'Escape' });
    } else {
      fireEvent.click(document.querySelector('.MuiBackdrop-root')!);
    }
    const remove = await screen.findByRole('button', { name: 'Remove panel' });
    expect(remove).toBeDisabled();
    fireEvent.click(remove);
    fireEvent.click(screen.getByRole('button', { name: 'Add metric' }));
    enterDraft();
    fireEvent.change(screen.getByLabelText('Panel title'), { target: { value: 'Another panel' } });
    const add = screen.getByRole('button', { name: 'Add panel' });
    expect(add).toBeDisabled();
    fireEvent.click(add);
    await waitFor(() => expect(post).toHaveBeenCalledTimes(1));
    const firstWrite = post.mock.calls[0]![0];
    expect(firstWrite).toEqual([cpu, expect.objectContaining(draft)]);
    const args = { connectionID: 'prod' };
    const pendingBatch = store.dispatch(
      api.endpoints.queryPrometheusRangeBatch.initiate({
        ...args,
        start: 1,
        end: 2,
        step: 1,
        queries: [],
      }),
    );
    const overlappingRead = store.dispatch(
      api.endpoints.getPrometheusPanels.initiate(args, { forceRefetch: true, subscribe: false }),
    );
    await waitFor(() => expect(read).toHaveBeenCalledTimes(2));
    const [pendingWrite] = store.dispatch(api.util.getRunningMutationsThunk());
    expect(pendingWrite).toBeDefined();
    await act(async () => {
      if (outcome === 'success') {
        earlyRead.resolve(Response.json([cpu]));
        await overlappingRead;
        saved = firstWrite;
        save.resolve(Response.json(saved));
        await pendingWrite;
      } else {
        save.resolve(Response.json({ error: 'Earlier write failed' }, { status: 503 }));
        await pendingWrite;
        earlyRead.resolve(Response.json([cpu]));
        await overlappingRead;
      }
    });
    rerender(<TelemetryMetrics />);
    expect(screen.getByText('CPU')).toBeInTheDocument();
    expect(screen.queryByLabelText('Loading saved panels')).not.toBeInTheDocument();
    expect(add).toBeDisabled();
    fireEvent.click(add);
    expect(post).toHaveBeenCalledTimes(1);
    batch.resolve(Response.json({ results: [] }));
    await pendingBatch;
    pendingBatch.unsubscribe();
    await waitFor(() => expect(screen.getByLabelText('Loading saved panels')).toBeInTheDocument());
    expect(add).toBeDisabled();
    expect(screen.getByLabelText('Panel title')).toHaveValue('Another panel');
    expect(screen.getByPlaceholderText('PromQL expression')).toHaveValue(draft.expr);
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    const expected = [...saved, expect.objectContaining({ ...draft, title: 'Another panel' })];
    refresh.resolve();
    await waitFor(() => expect(add).toBeEnabled());
    fireEvent.click(add);
    await waitFor(() => expect(post).toHaveBeenNthCalledWith(2, expected));
    await waitFor(() => expect(screen.queryByLabelText('Panel title')).not.toBeInTheDocument());
  });

  it('retries an evicted list when the returning connection read overlaps its save', async () => {
    setConnections('staging', 'prod');
    useUpdatePanels.mockImplementation(api.useUpdatePrometheusPanelsMutation);
    const cpu = { id: 'a', title: 'Staging CPU' };
    const save = Promise.withResolvers<Response>();
    const staleRead = Promise.withResolvers<Response>();
    const retry = Promise.withResolvers<Response>();
    const stagingReads = vi
      .fn()
      .mockResolvedValueOnce(Response.json([cpu]))
      .mockReturnValueOnce(staleRead.promise)
      .mockReturnValueOnce(retry.promise)
      .mockImplementation(async () => Response.json([]));
    const post = vi.fn();
    fetchPanels.mockImplementation(async (request: Request) => {
      if (new URL(request.url).pathname.endsWith('/prod/panels')) return Response.json([]);
      if (request.method === 'GET') return stagingReads();
      const body = await request.json();
      post(body);
      return post.mock.calls.length === 1 ? save.promise : Response.json(body);
    });

    const { store, rerender } = renderMetrics();
    const endpoint = api.endpoints.getPrometheusPanels;
    await screen.findByText('Staging CPU');
    await store.dispatch(endpoint.initiate({ connectionID: 'prod' }, { subscribe: false }));
    fireEvent.click(screen.getByRole('button', { name: 'Remove panel' }));
    await waitFor(() => expect(post).toHaveBeenCalledExactlyOnceWith([]));
    fireEvent.click(screen.getByRole('button', { name: 'Select production' }));
    await screen.findByText('No panels yet');
    const [cached] = api.util.selectInvalidatedBy(store.getState(), [
      { type: 'PrometheusPanels', id: 'staging' },
    ]);
    store.dispatch(api.internalActions.removeQueryResult({ queryCacheKey: cached!.queryCacheKey }));
    expect(endpoint.select({ connectionID: 'staging' })(store.getState()).isUninitialized).toBe(
      true,
    );
    expect(screen.queryByRole('button', { name: 'Retry' })).not.toBeInTheDocument();

    setConnections('staging');
    rerender(<TelemetryMetrics />);
    await waitFor(() => expect(stagingReads).toHaveBeenCalledTimes(2));
    const [pendingWrite] = store.dispatch(api.util.getRunningMutationsThunk());
    const returningRead = store.dispatch(
      api.util.getRunningQueryThunk('getPrometheusPanels', { connectionID: 'staging' }),
    );
    await act(async () => {
      save.resolve(Response.json([]));
      await pendingWrite;
      staleRead.resolve(Response.json([cpu]));
      await returningRead;
    });
    expect(await screen.findByRole('button', { name: 'Retry' })).toBeEnabled();
    expect(screen.getByRole('button', { name: 'Remove panel' })).toBeDisabled();

    fireEvent.click(screen.getByRole('button', { name: 'Add metric' }));
    enterDraft();
    const add = screen.getByRole('button', { name: 'Add panel' });
    expect(add).toBeDisabled();
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    await waitFor(() => expect(stagingReads).toHaveBeenCalledTimes(3));
    expect(add).toBeDisabled();
    expect(screen.getByLabelText('Panel title')).toHaveValue(draft.title);
    retry.resolve(Response.json([]));
    await waitFor(() => expect(add).toBeEnabled());
    fireEvent.click(add);
    await waitFor(() => expect(post).toHaveBeenNthCalledWith(2, [expect.objectContaining(draft)]));
    await waitFor(() => expect(screen.queryByLabelText('Panel title')).not.toBeInTheDocument());
  });

  it('blocks a still-visible remove button during tag invalidation of the subscribed list', async () => {
    setConnections('prod');
    useUpdatePanels.mockImplementation(api.useUpdatePrometheusPanelsMutation);
    const refetch = Promise.withResolvers<Response>();
    fetchPanels
      .mockResolvedValueOnce(Response.json([{ id: 'a', title: 'CPU' }]))
      .mockReturnValueOnce(refetch.promise);
    const { store } = renderMetrics();
    const remove = await screen.findByRole('button', { name: 'Remove panel' });
    const args = { connectionID: 'prod' };
    act(() => {
      store.dispatch(api.util.invalidateTags([{ type: 'PrometheusPanels', id: 'prod' }]));
      expect(api.endpoints.getPrometheusPanels.select(args)(store.getState()).status).toBe(
        'pending',
      );
      expect(remove).toBeEnabled();
      remove.click();
    });
    refetch.resolve(Response.json([{ id: 'b', title: 'Memory' }]));
    expect(await screen.findByText('Memory')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Remove panel' })).toBeEnabled();
    expect(fetchPanels.mock.calls.map(([request]) => request.method)).toEqual(['GET', 'GET']);
  });

  it('discards an open draft when the selected connection disappears', async () => {
    setConnections('staging', 'prod');
    fetchPanels.mockImplementation(async () => Response.json([]));
    const { rerender } = renderMetrics();
    await screen.findByRole('button', { name: 'Explore metrics' });
    fireEvent.click(screen.getByRole('button', { name: 'Add metric' }));
    enterDraft();

    setConnections('prod');
    rerender(<TelemetryMetrics />);
    await screen.findByRole('button', { name: 'Explore metrics' });
    fireEvent.click(screen.getByRole('button', { name: 'Add metric' }));
    expect(screen.getByLabelText('Panel title')).toHaveValue('');
    expect(screen.getByPlaceholderText('PromQL expression')).toHaveValue('');
    expect(screen.getByRole('button', { name: 'Add panel' })).toBeDisabled();
    expect(updatePanels).not.toHaveBeenCalled();
  });
});
