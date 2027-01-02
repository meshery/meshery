import React, { useEffect, useLayoutEffect, useState } from 'react';
import { configureStore } from '@reduxjs/toolkit';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { Provider } from 'react-redux';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

vi.hoisted(() => {
  process.env.RTK_MESHERY_ENDPOINT_PREFIX = 'http://localhost';
});

vi.mock('@sistent/sistent', () => ({
  Box: ({ children }: any) => <div>{children}</div>,
  Grid2: ({ children }: any) => <div>{children}</div>,
  PromptComponent: React.forwardRef(() => null),
  StyledSearchBar: ({ placeholder, value, onChange, endAdornment }: any) => (
    <div>
      <input placeholder={placeholder} value={value} onChange={onChange} />
      {endAdornment}
    </div>
  ),
  useTheme: () => ({ palette: { text: { default: '#000' } } }),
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
vi.mock('@/rtk-query/user', () => ({
  useGetLoggedInUserQuery: () => ({ data: { id: 'user-1' } }),
}));
vi.mock('@/rtk-query/utils', () => ({ initiateQuery: vi.fn() }));
vi.mock('@/utils/utils', () => ({
  urlEncodeArrayParam: () => '',
  urlEncodeParams: (params: any) => new URLSearchParams(params).toString(),
}));

// Pages on which the list was free to ask for the next one, in order.
const idlePages = vi.hoisted(() => [] as number[]);

// When set, a change finishes as the list moves to this page, before the page is requested.
const changeOnPage = vi.hoisted(() => ({ current: null as number | null }));

// Stands in for the list UI: it shows the views it is given, asks for the next
// page, and deletes a view then calls `refetch`, as useContentDelete does. It
// reports each finished delete, so a test can order it against a page load.
vi.mock('./MainViewsContent', async () => {
  const { useDeleteViewMutation } = await import('@/rtk-query/view');
  const MainViewsContent = ({ views, page, setPage, refetch, isFetching }: any) => {
    const [deleteView] = useDeleteViewMutation();
    const [deleted, setDeleted] = useState<string[]>([]);
    useEffect(() => {
      if (!isFetching) idlePages.push(page);
    }, [isFetching, page]);
    useLayoutEffect(() => {
      if (page !== changeOnPage.current) return;
      changeOnPage.current = null;
      refetch();
    }, [page, refetch]);
    return (
      <>
        {views.map((view: any, index: number) => (
          <div key={index}>
            <span data-testid="view">{view.id}</span>
            <button
              aria-label={`Delete ${view.id}`}
              onClick={async () => {
                await deleteView({ id: view.id }).unwrap();
                refetch();
                setDeleted((ids) => [...ids, view.id]);
              }}
            />
          </div>
        ))}
        {deleted.map((id) => (
          <span key={id}>Deleted {id}</span>
        ))}
        <button onClick={() => setPage(page + 1)}>Load more</button>
        <button onClick={refetch}>Refetch</button>
      </>
    );
  };
  return { default: MainViewsContent };
});

import { api } from '@/rtk-query/index';
import MyViewsContent from './MyViewsContent';

const PAGE_SIZE = 10;

// The list only goes wrong while a request is still pending when the page
// change renders, so an instant response would hide a regression.
const RESPONSE_DELAY_MS = 100;

const viewIds = (from: number, to: number) =>
  Array.from({ length: to - from + 1 }, (_, i) => `view-${from + i}`);

const heldResponses = new Map<string, Promise<void>>();

const holdResponse = (key: string) => {
  let release = () => {};
  heldResponses.set(key, new Promise<void>((resolve) => (release = resolve)));
  return () => {
    heldResponses.delete(key);
    release();
  };
};

const holdDelete = (id: string) => holdResponse(id);
const holdPage = (page: number) => holdResponse(`page-${page}`);

// A list response holds the matching views stored when its request arrived, so a
// delete that finishes while it is loading is missing from it.
const startProvider = (ids: string[]) => {
  let stored = ids;
  global.fetch = vi.fn(async (request: Request) => {
    const url = new URL(request.url);
    const search = url.searchParams.get('search') ?? '';
    const listed = stored.filter((id) => id.includes(search));
    await new Promise((resolve) => setTimeout(resolve, RESPONSE_DELAY_MS));
    if (request.method === 'DELETE') {
      const deletedId = url.pathname.split('/').pop() as string;
      await heldResponses.get(deletedId);
      stored = stored.filter((id) => id !== deletedId);
      return Response.json({});
    }
    const page = Number(url.searchParams.get('page'));
    await heldResponses.get(`page-${page}`);
    return Response.json({
      page,
      pageSize: PAGE_SIZE,
      totalCount: listed.length,
      views: listed.slice(page * PAGE_SIZE, (page + 1) * PAGE_SIZE).map((id) => ({ id })),
    });
  }) as unknown as typeof fetch;
};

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

const expectViews = (ids: string[], total: number) =>
  waitFor(
    () => {
      expect(screen.queryAllByTestId('view').map((row) => row.textContent)).toEqual(ids);
      expect(screen.getByText(`Total Views: ${total}`)).toBeInTheDocument();
    },
    { timeout: 3000 },
  );

const searchFor = (text: string) =>
  fireEvent.change(screen.getByPlaceholderText('Search Views'), { target: { value: text } });
const loadMore = () => fireEvent.click(screen.getByText('Load more'));
const deleteView = (id: string) => fireEvent.click(screen.getByLabelText(`Delete ${id}`));
const refetchList = () => fireEvent.click(screen.getByText('Refetch'));
const expectDeleted = (id: string) => screen.findByText(`Deleted ${id}`);

describe('MyViewsContent refetch', () => {
  const realFetch = global.fetch;

  beforeEach(() => {
    startProvider(viewIds(1, 15));
  });

  afterEach(() => {
    heldResponses.clear();
    changeOnPage.current = null;
    global.fetch = realFetch;
  });

  it('reloads from the first page when a view is deleted after scrolling', async () => {
    renderMyViews();
    await expectViews(viewIds(1, 10), 15);
    loadMore();
    await expectViews(viewIds(1, 15), 15);

    deleteView('view-13');

    await expectViews(viewIds(1, 10), 14);
    loadMore();
    await expectViews([...viewIds(1, 12), 'view-14', 'view-15'], 14);
  });

  it('reloads the first page when a view is deleted without scrolling', async () => {
    renderMyViews();
    await expectViews(viewIds(1, 10), 15);

    deleteView('view-3');

    await expectViews(['view-1', 'view-2', ...viewIds(4, 11)], 14);
  });

  it('reloads again when a second delete outlasts the reload after the first', async () => {
    const finishSecondDelete = holdDelete('view-3');
    renderMyViews();
    await expectViews(viewIds(1, 10), 15);
    loadMore();
    await expectViews(viewIds(1, 15), 15);

    deleteView('view-13');
    deleteView('view-3');
    await expectViews(viewIds(1, 10), 14);
    finishSecondDelete();

    await expectViews(['view-1', 'view-2', ...viewIds(4, 11)], 13);
    loadMore();
    await expectViews(['view-1', 'view-2', ...viewIds(4, 12), 'view-14', 'view-15'], 13);
  });

  it('reloads from the first page when the next page loads during a delete', async () => {
    const finishDelete = holdDelete('view-3');
    renderMyViews();
    await expectViews(viewIds(1, 10), 15);

    deleteView('view-3');
    loadMore();
    await expectViews(viewIds(1, 15), 15);
    finishDelete();

    await expectViews(['view-1', 'view-2', ...viewIds(4, 11)], 14);
    loadMore();
    await expectViews(['view-1', 'view-2', ...viewIds(4, 15)], 14);
  });

  it('reloads from the first page when a delete finishes while the next page is loading', async () => {
    startProvider(viewIds(1, 25));
    const finishPage = holdPage(2);
    renderMyViews();
    await expectViews(viewIds(1, 10), 25);
    loadMore();
    await expectViews(viewIds(1, 20), 25);

    loadMore();
    deleteView('view-3');
    await expectDeleted('view-3');
    idlePages.length = 0;
    finishPage();

    await expectViews(['view-1', 'view-2', ...viewIds(4, 11)], 24);
    // Otherwise scrolling could ask for page 3 before the reload starts.
    expect(idlePages).not.toContain(2);
    loadMore();
    await expectViews(['view-1', 'view-2', ...viewIds(4, 21)], 24);
  });

  it('reloads again when a second delete finishes during the reload after the first', async () => {
    renderMyViews();
    await expectViews(viewIds(1, 10), 15);
    const finishSecondDelete = holdDelete('view-3');
    const finishReload = holdPage(0);

    deleteView('view-5');
    deleteView('view-3');
    await expectDeleted('view-5');
    finishSecondDelete();
    await expectDeleted('view-3');
    finishReload();

    await expectViews(['view-1', 'view-2', 'view-4', ...viewIds(6, 12)], 13);
  });

  it('reloads from the first page when a change finishes as the next page is requested', async () => {
    renderMyViews();
    await expectViews(viewIds(1, 10), 15);
    startProvider(viewIds(2, 15));

    act(() => {
      loadMore();
      refetchList();
    });

    await expectViews(viewIds(2, 11), 14);
    loadMore();
    await expectViews(viewIds(2, 15), 14);
  });

  it('reloads from the first page when a change finishes just before the next page is requested', async () => {
    renderMyViews();
    await expectViews(viewIds(1, 10), 15);
    startProvider(viewIds(2, 15));
    changeOnPage.current = 1;

    loadMore();

    await expectViews(viewIds(2, 11), 14);
    loadMore();
    await expectViews(viewIds(2, 15), 14);
  });

  it('loads the next page when it is requested during a reload', async () => {
    renderMyViews();
    await expectViews(viewIds(1, 10), 15);
    const finishReload = holdPage(0);

    refetchList();
    loadMore();
    finishReload();

    await expectViews(viewIds(1, 15), 15);
  });

  it('shows the results of a search typed while the first page is loading', async () => {
    startProvider(viewIds(1, 25));
    const finishFirstPage = holdPage(0);
    renderMyViews();

    searchFor('view-1');
    finishFirstPage();

    await expectViews(['view-1', ...viewIds(10, 18)], 11);
    loadMore();
    await expectViews(['view-1', ...viewIds(10, 19)], 11);
  });
});
