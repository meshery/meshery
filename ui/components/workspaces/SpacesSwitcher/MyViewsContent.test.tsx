import React from 'react';
import { configureStore } from '@reduxjs/toolkit';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { Provider } from 'react-redux';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

vi.hoisted(() => {
  process.env.RTK_MESHERY_ENDPOINT_PREFIX = 'http://localhost';
});

vi.mock('@sistent/sistent', () => ({
  Box: ({ children }: any) => <div>{children}</div>,
  Grid2: ({ children }: any) => <div>{children}</div>,
  PromptComponent: React.forwardRef(() => null),
  StyledSearchBar: ({ endAdornment }: any) => <div>{endAdornment}</div>,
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

// Stands in for the list UI: it shows the views it is given, asks for the next
// page, and deletes a view then calls `refetch`, as useContentDelete does.
vi.mock('./MainViewsContent', async () => {
  const { useDeleteViewMutation } = await import('@/rtk-query/view');
  const MainViewsContent = ({ views, page, setPage, refetch }: any) => {
    const [deleteView] = useDeleteViewMutation();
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
              }}
            />
          </div>
        ))}
        <button onClick={() => setPage(page + 1)}>Load more</button>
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

const heldDeletes = new Map<string, Promise<void>>();

const holdDelete = (id: string) => {
  let release = () => {};
  heldDeletes.set(id, new Promise<void>((resolve) => (release = resolve)));
  return release;
};

const startProvider = (ids: string[]) => {
  let stored = ids;
  global.fetch = vi.fn(async (request: Request) => {
    const url = new URL(request.url);
    await new Promise((resolve) => setTimeout(resolve, RESPONSE_DELAY_MS));
    if (request.method === 'DELETE') {
      const deletedId = url.pathname.split('/').pop() as string;
      await heldDeletes.get(deletedId);
      stored = stored.filter((id) => id !== deletedId);
      return Response.json({});
    }
    const page = Number(url.searchParams.get('page'));
    return Response.json({
      page,
      pageSize: PAGE_SIZE,
      totalCount: stored.length,
      views: stored.slice(page * PAGE_SIZE, (page + 1) * PAGE_SIZE).map((id) => ({ id })),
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

const loadMore = () => fireEvent.click(screen.getByText('Load more'));
const deleteView = (id: string) => fireEvent.click(screen.getByLabelText(`Delete ${id}`));

describe('MyViewsContent refetch', () => {
  const realFetch = global.fetch;

  beforeEach(() => {
    startProvider(viewIds(1, 15));
  });

  afterEach(() => {
    heldDeletes.clear();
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
});
