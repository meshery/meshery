import React from 'react';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { configureStore } from '@reduxjs/toolkit';
import { Provider } from 'react-redux';
import { afterAll, afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

// Pin the absolute base before the client loads, and restore it afterwards so
// suite order cannot start to matter.
const { previousEndpointPrefix } = vi.hoisted(() => {
  const previous = process.env.RTK_MESHERY_ENDPOINT_PREFIX;
  process.env.RTK_MESHERY_ENDPOINT_PREFIX = 'http://localhost';
  return { previousEndpointPrefix: previous };
});

afterAll(() => {
  if (previousEndpointPrefix === undefined) {
    delete process.env.RTK_MESHERY_ENDPOINT_PREFIX;
  } else {
    process.env.RTK_MESHERY_ENDPOINT_PREFIX = previousEndpointPrefix;
  }
});

vi.mock('@sistent/sistent', () => ({
  Box: ({ children }: any) => <div>{children}</div>,
  Grid2: ({ children }: any) => <div>{children}</div>,
  PromptComponent: React.forwardRef(() => null),
  StyledSearchBar: () => null,
  useTheme: () => ({ palette: { text: { default: '#000' } } }),
}));

// view.ts pulls in @/utils/utils (SVG-in-JS transitively) and, through
// ../utils, the app store. Mock the small surface it uses. The fetchViews
// endpoint itself is real: its merged cache entry is what these tests exercise.
vi.mock('@/utils/utils', () => ({
  urlEncodeArrayParam: (key: string, array: string[]) =>
    array.map((item) => `${key}=${item}`).join('&'),
  urlEncodeParams: (params: Record<string, unknown>) =>
    new URLSearchParams(
      Object.entries(params)
        .filter(([, v]) => v != null)
        .map(([k, v]) => [k, String(v)]),
    ).toString(),
}));
vi.mock('../../../store', () => ({ store: { dispatch: vi.fn() } }));

vi.mock('@/rtk-query/user', () => ({
  useGetLoggedInUserQuery: () => ({ data: { id: 'user-1' } }),
}));

vi.mock('./components', () => ({
  MultiContentSelectToolbar: () => null,
  SortBySelect: () => null,
  TableListHeader: () => null,
  VisibilitySelect: () => null,
}));
vi.mock('./hooks', () => ({
  useContentDelete: () => ({ handleDelete: vi.fn() }),
  useContentDownload: () => ({ handleViewDownload: vi.fn() }),
}));
vi.mock('../ShareWorkspaceModal', () => ({ default: () => null }));

let heldRefetch: () => void;

// Stands in for the list: "Load more" is what infinite scroll does, and
// "Refetch" is what the list calls after a view is deleted or changed.
// "Start change" keeps the refetch of that render, as a caller does while it
// awaits the request that deletes or changes a view.
vi.mock('./MainViewsContent', () => ({
  default: function MainViewsContentStub({
    views,
    page,
    setPage,
    refetch,
    isLoading,
    isFetching,
  }: any) {
    // Same dependencies as the real list, which keeps its page until the
    // loading state changes.
    const loadNextPage = React.useCallback(() => {
      if (isLoading || isFetching) return;
      setPage(page + 1);
    }, [isLoading, isFetching]);

    return (
      <div aria-busy={isFetching} data-testid="views">
        {views.map((view: { id: string }, index: number) => (
          <span data-testid="view" key={index}>
            {view.id}
          </span>
        ))}
        <button onClick={loadNextPage}>Load more</button>
        <button onClick={refetch}>Refetch</button>
        <button
          onClick={() => {
            heldRefetch = refetch;
          }}
        >
          Start change
        </button>
      </div>
    );
  },
}));

import { api } from '@/rtk-query/index';
import MyViewsContent from './MyViewsContent';

const PAGE_SIZE = 10;

// Longer than the animation frame RTK Query can take to report a request as
// pending, so the list always sees the loading state change.
const RESPONSE_DELAY_MS = 30;

const viewIds = (from: number, to: number) =>
  Array.from({ length: to - from + 1 }, (_, i) => `view-${from + i}`);

const shownViews = () => screen.queryAllByTestId('view').map((node) => node.textContent);

describe('MyViewsContent refetch', () => {
  // The views the remote provider currently holds, and the pages it was asked for.
  let serverViews: string[];
  let requestedPages: number[];
  let heldResponse: Promise<void> | null;

  beforeEach(() => {
    requestedPages = [];
    heldResponse = null;
    vi.stubGlobal(
      'fetch',
      vi.fn(async (request: Request) => {
        const page = Number(new URL(request.url).searchParams.get('page'));
        requestedPages.push(page);
        const body = JSON.stringify({
          page,
          pageSize: PAGE_SIZE,
          totalCount: serverViews.length,
          views: serverViews.slice(page * PAGE_SIZE, (page + 1) * PAGE_SIZE).map((id) => ({ id })),
        });
        const held = heldResponse;
        heldResponse = null;
        await (held ?? new Promise((resolve) => setTimeout(resolve, RESPONSE_DELAY_MS)));
        return new Response(body, {
          status: 200,
          headers: { 'content-type': 'application/json' },
        });
      }),
    );
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  const renderMyViews = () => {
    const store = configureStore({
      reducer: { [api.reducerPath]: api.reducer },
      middleware: (getDefault) => getDefault().concat(api.middleware),
    });
    render(
      <Provider store={store}>
        <MyViewsContent />
      </Provider>,
    );
  };

  // The next response is read from the provider when it is requested, but only
  // arrives once the returned function is called.
  const holdNextResponse = () => {
    let release = () => {};
    heldResponse = new Promise<void>((resolve) => {
      release = resolve;
    });
    return release;
  };

  const loading = () =>
    waitFor(() => expect(screen.getByTestId('views').getAttribute('aria-busy')).toBe('true'));

  const settled = async (requestCount: number) => {
    await waitFor(() => {
      expect(requestedPages).toHaveLength(requestCount);
      expect(screen.getByTestId('views').getAttribute('aria-busy')).toBe('false');
    });
  };

  it('reloads the list from the first page after a view on a later page is deleted', async () => {
    serverViews = viewIds(1, 15);
    renderMyViews();
    await settled(1);
    fireEvent.click(screen.getByText('Load more'));
    await settled(2);
    expect(shownViews()).toEqual(viewIds(1, 15));

    serverViews = serverViews.filter((id) => id !== 'view-13');
    fireEvent.click(screen.getByText('Refetch'));
    await settled(3);

    expect(shownViews()).toEqual(viewIds(1, 10));
    expect(requestedPages).toEqual([0, 1, 0]);
  });

  it('refetches in place while only the first page is loaded', async () => {
    serverViews = viewIds(1, 5);
    renderMyViews();
    await settled(1);

    serverViews = serverViews.filter((id) => id !== 'view-2');
    fireEvent.click(screen.getByText('Refetch'));
    await settled(2);

    expect(shownViews()).toEqual(['view-1', 'view-3', 'view-4', 'view-5']);
    expect(requestedPages).toEqual([0, 0]);
  });

  it('reloads from the first page when another page loads before a delete finishes', async () => {
    serverViews = viewIds(1, 15);
    renderMyViews();
    await settled(1);
    fireEvent.click(screen.getByText('Start change'));
    fireEvent.click(screen.getByText('Load more'));
    await settled(2);
    expect(shownViews()).toEqual(viewIds(1, 15));

    serverViews = serverViews.filter((id) => id !== 'view-3');
    act(() => heldRefetch());
    await settled(3);

    expect(shownViews()).toEqual(['view-1', 'view-2', ...viewIds(4, 11)]);
    expect(requestedPages).toEqual([0, 1, 0]);
  });

  it('shows the second of two changes started past the first page', async () => {
    serverViews = viewIds(1, 15);
    renderMyViews();
    await settled(1);
    fireEvent.click(screen.getByText('Load more'));
    await settled(2);
    fireEvent.click(screen.getByText('Start change'));

    serverViews = serverViews.filter((id) => id !== 'view-2');
    act(() => heldRefetch());
    await settled(3);
    expect(shownViews()).toEqual(['view-1', ...viewIds(3, 11)]);

    serverViews = serverViews.filter((id) => id !== 'view-5');
    act(() => heldRefetch());
    await settled(4);

    expect(shownViews()).toEqual(['view-1', 'view-3', 'view-4', ...viewIds(6, 12)]);
    expect(requestedPages).toEqual([0, 1, 0, 0]);
  });

  it('waits for a later page that is still loading, then reloads without repeating views', async () => {
    serverViews = viewIds(1, 35);
    renderMyViews();
    await settled(1);
    fireEvent.click(screen.getByText('Load more'));
    await settled(2);

    const release = holdNextResponse();
    fireEvent.click(screen.getByText('Load more'));
    await loading();
    serverViews = serverViews.filter((id) => id !== 'view-3');
    fireEvent.click(screen.getByText('Refetch'));
    release();
    await waitFor(() => expect(shownViews()).toEqual(['view-1', 'view-2', ...viewIds(4, 11)]));

    for (const requestCount of [5, 6, 7]) {
      fireEvent.click(screen.getByText('Load more'));
      await settled(requestCount);
    }

    expect(shownViews()).toEqual(['view-1', 'view-2', ...viewIds(4, 35)]);
    expect(requestedPages).toEqual([0, 1, 2, 0, 1, 2, 3]);
  });

  it('keeps loading further pages after a reload that waited for the second page', async () => {
    serverViews = viewIds(1, 25);
    renderMyViews();
    await settled(1);

    const release = holdNextResponse();
    fireEvent.click(screen.getByText('Load more'));
    await loading();
    serverViews = serverViews.filter((id) => id !== 'view-3');
    fireEvent.click(screen.getByText('Refetch'));
    release();
    await waitFor(() => expect(shownViews()).toEqual(['view-1', 'view-2', ...viewIds(4, 11)]));

    for (const requestCount of [4, 5]) {
      fireEvent.click(screen.getByText('Load more'));
      await settled(requestCount);
    }

    expect(shownViews()).toEqual(['view-1', 'view-2', ...viewIds(4, 25)]);
    expect(requestedPages).toEqual([0, 1, 0, 1, 2]);
  });

  it('reloads again when a second change finishes while the first reload is loading', async () => {
    serverViews = viewIds(1, 5);
    renderMyViews();
    await settled(1);

    serverViews = serverViews.filter((id) => id !== 'view-2');
    const release = holdNextResponse();
    fireEvent.click(screen.getByText('Refetch'));
    await loading();
    serverViews = serverViews.filter((id) => id !== 'view-4');
    fireEvent.click(screen.getByText('Refetch'));
    release();

    await waitFor(() => expect(shownViews()).toEqual(['view-1', 'view-3', 'view-5']));
    expect(requestedPages).toEqual([0, 0, 0]);
  });
});
