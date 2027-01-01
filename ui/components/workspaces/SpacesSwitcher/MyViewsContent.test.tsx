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
  default: ({ views, page, setPage, refetch, isFetching }: any) => (
    <div aria-busy={isFetching} data-testid="views">
      {views.map((view: { id: string }, index: number) => (
        <span data-testid="view" key={index}>
          {view.id}
        </span>
      ))}
      <button onClick={() => setPage(page + 1)}>Load more</button>
      <button onClick={refetch}>Refetch</button>
      <button
        onClick={() => {
          heldRefetch = refetch;
        }}
      >
        Start change
      </button>
    </div>
  ),
}));

import { api } from '@/rtk-query/index';
import MyViewsContent from './MyViewsContent';

const PAGE_SIZE = 10;

const viewIds = (from: number, to: number) =>
  Array.from({ length: to - from + 1 }, (_, i) => `view-${from + i}`);

const shownViews = () => screen.queryAllByTestId('view').map((node) => node.textContent);

describe('MyViewsContent refetch', () => {
  // The views the remote provider currently holds, and the pages it was asked for.
  let serverViews: string[];
  let requestedPages: number[];

  beforeEach(() => {
    requestedPages = [];
    vi.stubGlobal(
      'fetch',
      vi.fn(async (request: Request) => {
        const page = Number(new URL(request.url).searchParams.get('page'));
        requestedPages.push(page);
        return new Response(
          JSON.stringify({
            page,
            pageSize: PAGE_SIZE,
            totalCount: serverViews.length,
            views: serverViews
              .slice(page * PAGE_SIZE, (page + 1) * PAGE_SIZE)
              .map((id) => ({ id })),
          }),
          { status: 200, headers: { 'content-type': 'application/json' } },
        );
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
});
