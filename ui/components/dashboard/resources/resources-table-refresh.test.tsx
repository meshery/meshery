import React from 'react';
import { configureStore } from '@reduxjs/toolkit';
import { Provider } from 'react-redux';
import { act, render, screen } from '@testing-library/react';
import { afterAll, afterEach, beforeEach, expect, it, vi } from 'vitest';
import { api } from '@/rtk-query';
import { rtkErrorMiddleware } from '@/store/middleware/rtkErrorMiddleware';
import events, { setEvents } from '@/store/slices/events';
import ResourcesTable from './resources-table';
import { buildDeploymentColumns } from './workloads/deployment-columns';

const { notify, query } = vi.hoisted(() => {
  // Node's Request requires absolute URLs.
  vi.stubEnv('RTK_MESHERY_ENDPOINT_PREFIX', 'http://localhost');
  return {
    notify: vi.fn(),
    query: { resourceCategory: 'Workload', resource: 'Deployment', resourceName: '' },
  };
});

vi.mock('@/components/layout/NotificationCenter/constants', () => ({
  STATUS: { UNREAD: 'unread' },
  SEVERITY: { INFO: 'info' },
}));
vi.mock('next/router', () => ({ useRouter: () => ({ isReady: true, query }) }));
vi.mock('@/utils/hooks/useNotification', () => ({ useNotification: () => ({ notify }) }));
vi.mock('@/utils/multi-ctx', () => ({ getK8sClusterIdsFromCtxId: (ids) => ids }));
vi.mock('@/utils/utils', () => ({ urlEncodeParams: () => '' }));
vi.mock('@/utils/k8s-utils', () => ({}));
vi.mock('@/utils/dimension', () => ({ useWindowDimensions: () => ({ width: 1024 }) }));
vi.mock('@/utils/responsive-column', () => ({ updateVisibleColumns: () => ({}) }));
vi.mock('@/assets/styles/general/tool.styles', () => ({ ToolWrapper: 'div' }));
vi.mock('@/components/connections/ConnectionChip', () => ({}));
vi.mock('@/components/data-formatter', () => ({}));
vi.mock('../view', () => ({ default: () => <div>Details</div> }));
vi.mock('./config', () => ({ ALL_VIEW: 'all', SINGLE_VIEW: 'single' }));
vi.mock('./sortable-table-cell', () => ({}));

// Keep the real table, endpoint, and Deployment renderers. Only render the two
// status cells in place of the responsive layout and its controls.
vi.mock('@sistent/sistent', () => ({
  CustomColumnVisibilityControl: () => null,
  SearchBar: () => null,
  UniversalFilter: () => null,
  Slide: ({ children, in: visible }) => visible && children,
  ResponsiveDataTable: ({ data, columns }) => (
    <table>
      <tbody>
        {data.map((row) => (
          <tr key={row.metadata.name}>
            {columns
              .filter((col) => col.name === 'status.attribute')
              .map((col) => (
                <td key={col.label}>{col.options.customBodyRender(row.status.attribute)}</td>
              ))}
          </tr>
        ))}
      </tbody>
    </table>
  ),
}));

function deployment(replicas: number) {
  return Response.json({
    resources: [
      {
        metadata: { name: 'nginx-demo' },
        status: { attribute: JSON.stringify({ replicas, availableReplicas: replicas }) },
      },
    ],
    page: 0,
    pageSize: 10,
    totalCount: 1,
  });
}

const list = vi.fn<(url: URL) => Response | Promise<Response>>();
function mountTable() {
  const store = configureStore({
    reducer: { ui: () => ({}), events, [api.reducerPath]: api.reducer },
    middleware: (defaults) => defaults().concat(api.middleware, rtkErrorMiddleware),
  });
  const table = (clusters: string[]) => (
    <Provider store={store}>
      <ResourcesTable
        k8sConfig={[]}
        workloadType={query.resource}
        selectedK8sContexts={clusters}
        useResourceConfig={(
          switchView,
          meshSyncResources,
          k8sConfig,
          connectionMetadataState,
          workloadType,
        ) =>
          buildDeploymentColumns({
            switchView,
            meshSyncResources,
            k8sConfig,
            connectionMetadataState,
            workloadType,
            ping: vi.fn(),
          })
        }
      />
    </Provider>
  );
  const { rerender, unmount } = render(table(['cluster-1']));
  return {
    eventCount: () => store.getState().events.ids.length,
    replaceEventsWithEmptyPage: () => store.dispatch(setEvents([])),
    select: (clusters: string[]) => rerender(table(clusters)),
    unmount,
  };
}

const advance = (ms: number) =>
  act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });

beforeEach(() => {
  vi.useFakeTimers();
  vi.spyOn(document, 'hasFocus').mockReturnValue(true);
  list.mockReset().mockImplementation(() => deployment(2));
  vi.stubGlobal('fetch', async (request: Request) =>
    new URL(request.url).pathname.endsWith('/summary')
      ? Response.json({})
      : list(new URL(request.url)),
  );
});

afterAll(() => vi.unstubAllEnvs());

afterEach(() => {
  vi.restoreAllMocks();
  notify.mockClear();
  query.resourceName = '';
  query.resource = 'Deployment';
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

it('updates Pods and Replicas on scale-up and scale-down without user input', async () => {
  mountTable();
  await advance(100);
  expect(screen.getByText('2 / 2')).toBeVisible();

  list.mockImplementation(() => deployment(3));
  await advance(10_000);
  expect(screen.getByText('3 / 3')).toBeVisible();
  expect(screen.getByText('3')).toBeVisible();
  expect(list).toHaveBeenCalledTimes(2);
  expect(list.mock.calls[1][0].searchParams.has('deduplicateRefreshErrors')).toBe(false);

  list.mockImplementation(() => deployment(2));
  await advance(10_000);
  expect(screen.getByText('2 / 2')).toBeVisible();
  expect(screen.getByText('2')).toBeVisible();
});

it('keeps the last good rows through failed refreshes, reports once and recovers', async () => {
  vi.spyOn(console, 'error').mockImplementation(() => {});
  const { eventCount } = mountTable();
  await advance(100);
  list.mockImplementation(() => Response.json({ message: 'unavailable' }, { status: 503 }));
  await advance(20_000);
  expect(screen.getByText('2 / 2')).toBeVisible();
  expect(eventCount()).toBe(1);
  expect(notify).not.toHaveBeenCalled();

  list.mockImplementation(() => Response.json({ message: 'different failure' }, { status: 503 }));
  await advance(10_000);
  expect(eventCount()).toBe(2);

  list.mockImplementation(() => deployment(3));
  await advance(10_000);
  expect(screen.getByText('3 / 3')).toBeVisible();

  list.mockImplementation(() => Response.json({ message: 'different failure' }, { status: 503 }));
  await advance(10_000);
  expect(eventCount()).toBe(3);
});

it('reports the same refresh failure again after the notification list is replaced', async () => {
  vi.spyOn(console, 'error').mockImplementation(() => {});
  const { eventCount, replaceEventsWithEmptyPage } = mountTable();
  await advance(100);

  list.mockImplementation(() => Response.json({ message: 'unavailable' }, { status: 503 }));
  await advance(10_000);
  expect(eventCount()).toBe(1);

  act(() => {
    replaceEventsWithEmptyPage();
  });
  expect(eventCount()).toBe(0);

  await advance(10_000);
  expect(eventCount()).toBe(1);
  expect(screen.getByText('2 / 2')).toBeVisible();

  await advance(10_000);
  expect(eventCount()).toBe(1);
});

it('ignores late results from another cluster and stops when selection is cleared', async () => {
  const pending = Promise.withResolvers<Response>();
  list.mockReturnValueOnce(pending.promise);
  const { select } = mountTable();
  await advance(100);
  select(['cluster-2']);
  await advance(100);
  expect(screen.getByText('2 / 2')).toBeVisible();

  pending.resolve(deployment(3));
  await advance(100);
  expect(screen.getByText('2 / 2')).toBeVisible();
  select([]);
  await advance(30_000);
  expect(screen.queryByRole('row')).toBeNull();
  expect(list).toHaveBeenCalledTimes(2);
});

it('pauses while hidden, resumes when visible, and stops on unmount', async () => {
  const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(false);
  const { unmount } = mountTable();
  await advance(100);
  hidden.mockReturnValue(true);
  act(() => {
    document.dispatchEvent(new Event('visibilitychange'));
  });
  await advance(30_000);
  expect(list).toHaveBeenCalledTimes(1);
  hidden.mockReturnValue(false);
  act(() => {
    document.dispatchEvent(new Event('visibilitychange'));
  });
  await advance(10_100);
  expect(list).toHaveBeenCalledTimes(2);
  vi.mocked(document.hasFocus).mockReturnValue(false);
  act(() => {
    window.dispatchEvent(new Event('blur'));
  });
  await advance(20_000);
  expect(list).toHaveBeenCalledTimes(2);
  vi.mocked(document.hasFocus).mockReturnValue(true);
  act(() => {
    window.dispatchEvent(new Event('focus'));
  });
  await advance(10_100);
  expect(list).toHaveBeenCalledTimes(3);
  unmount();
  await advance(30_000);
  expect(list).toHaveBeenCalledTimes(3);
});

it('opens a deep-linked resource without polling the covered list', async () => {
  query.resourceName = 'nginx-demo';
  mountTable();
  await advance(100);
  expect(screen.getByText('Details')).toBeVisible();
  await advance(30_000);
  expect(list).toHaveBeenCalledTimes(1);
});

it('does not poll other resource kinds', async () => {
  query.resource = 'Pod';
  mountTable();
  await advance(30_000);
  expect(list).toHaveBeenCalledTimes(1);
  expect(list.mock.calls[0][0].searchParams.get('kind')).toBe('Pod');
});
