import React from 'react';
import { act, render, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const {
  mockUseHasPermission,
  mockUseGetMeshModelsQuery,
  mockUseGetComponentsQuery,
  mockUseGetRelationshipsQuery,
  mockUseGetRegistrantsQuery,
  mockUseGetConnectionDefinitionsQuery,
  mockGetMeshModelsData,
  mockGetComponentsData,
  mockGetRelationshipsData,
  mockGetRegistrantsData,
  mockGetConnectionDefinitionsData,
} = vi.hoisted(() => ({
  mockUseHasPermission: vi.fn(),
  mockUseGetMeshModelsQuery: vi.fn(),
  mockUseGetComponentsQuery: vi.fn(),
  mockUseGetRelationshipsQuery: vi.fn(),
  mockUseGetRegistrantsQuery: vi.fn(),
  mockUseGetConnectionDefinitionsQuery: vi.fn(),
  mockGetMeshModelsData: vi.fn(),
  mockGetComponentsData: vi.fn(),
  mockGetRelationshipsData: vi.fn(),
  mockGetRegistrantsData: vi.fn(),
  mockGetConnectionDefinitionsData: vi.fn(),
}));

let modelsResState: any;
let componentsResState: any;
let relationshipsResState: any;
let registrantsResState: any;
let connectionsResState: any;

function createControllableQueryPromise<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  }) as Promise<T> & { abort: ReturnType<typeof vi.fn>; unsubscribe: ReturnType<typeof vi.fn> };
  promise.abort = vi.fn();
  promise.unsubscribe = vi.fn();
  return { promise, resolve, reject };
}

vi.mock('next/router', () => ({
  useRouter: () => ({ query: {}, pathname: '/settings', push: vi.fn(), isReady: true }),
}));

vi.mock('@sistent/sistent', () => ({
  Button: ({ startIcon: _startIcon, children, ...rest }: any) => (
    <button {...rest}>{children}</button>
  ),
  NoSsr: ({ children }: any) => <>{children}</>,
  AddCircleIcon: () => <svg />,
  ExternalLinkIcon: () => <svg />,
  FileUploadIcon: () => <svg />,
  useHasPermission: (permissionKey: any) => mockUseHasPermission(permissionKey),
  useMediaQuery: () => false,
}));

vi.mock('@/theme', () => ({
  styled:
    (Component: any) =>
    () =>
    ({ children, ...rest }: any) =>
      React.createElement(Component || 'div', rest, children),
  useTheme: () => ({
    breakpoints: { down: () => '@media (max-width:600px)' },
  }),
}));

vi.mock('css/icons.styles', () => ({
  iconSmall: {},
}));

vi.mock('../general/error-404/index', () => ({
  default: ({ permissionKey }: any) => (
    <div data-testid="default-error" data-permission-key={JSON.stringify(permissionKey)} />
  ),
}));

vi.mock('@/assets/styles/general/tool.styles', () => {
  const Div = ({ children, ...rest }: any) => <div {...rest}>{children}</div>;
  return {
    MeshModelToolbar: Div,
    MainContainer: Div,
    TreeWrapper: Div,
    DetailsContainer: ({ isEmpty: _isEmpty, children, ...rest }: any) => (
      <div {...rest}>{children}</div>
    ),
    InnerContainer: Div,
    WorkloadsContainer: Div,
  };
});

vi.mock('./TabCard', () => ({
  default: ({ label, count }: any) => (
    <div data-testid={`tab-card-${label}`} data-count={count}>
      {label}: {count}
    </div>
  ),
}));

// The real tree's onScroll handler bumps `page[view]` through setPage when the
// list reaches the bottom; keep setPage so a test can do the same.
let treeSetPage: (updater: any) => void = () => {};
vi.mock('./MesheryTreeView', () => ({
  default: ({ data, view, setPage }: any) => {
    treeSetPage = setPage;
    return <div data-testid="meshery-tree-view" data-view={view} data-count={data?.length ?? 0} />;
  },
}));
const treeScrolledToBottom = (view: string) =>
  act(() => {
    treeSetPage((prev: any) => ({ ...prev, [view]: Number(prev[view]) + 1 }));
  });

vi.mock('./MeshModelDetails', () => ({
  default: () => <div data-testid="mesh-model-details" />,
}));

vi.mock('./MeshModelMobileDetails', () => ({
  default: () => <div data-testid="mesh-model-mobile-details" />,
}));

vi.mock('./ImportModelModal', () => ({
  default: () => null,
}));

vi.mock('./CreateModelModal', () => ({
  default: () => null,
}));

vi.mock('./CreateRelationshipModal', () => ({
  default: () => null,
}));

// useInfiniteScrollRef is called once per tab on every render, in the order
// models, components, relationships, registrants, connections. Keep the latest
// components callback so the test can play the role of the scroll observer.
let scrollRefCalls = 0;
let loadNextComponentsPage: () => void = () => {};
let routerSearchQuery: string | null = null;

vi.mock('./hooks', () => ({
  useInfiniteScrollRef: (callback: () => void) => {
    if (scrollRefCalls++ % 5 === 1) {
      loadNextComponentsPage = callback;
    }
    return vi.fn();
  },
  useMeshModelComponentRouter: () => ({
    searchQuery: routerSearchQuery,
    selectedPageSize: 25,
    selectedTab: 'Components',
  }),
}));

vi.mock('./helper', () => ({
  groupRelationshipsByKind: (items: any[]) => items,
  removeDuplicateVersions: (items: any[]) => items,
}));

vi.mock('@/rtk-query/meshModel', () => ({
  useGetMeshModelsQuery: (...args: any[]) => mockUseGetMeshModelsQuery(...args),
  useGetComponentsQuery: (...args: any[]) => mockUseGetComponentsQuery(...args),
  useGetRelationshipsQuery: (...args: any[]) => mockUseGetRelationshipsQuery(...args),
  useGetRegistrantsQuery: (...args: any[]) => mockUseGetRegistrantsQuery(...args),
  useGetConnectionDefinitionsQuery: (...args: any[]) =>
    mockUseGetConnectionDefinitionsQuery(...args),
  useLazyGetMeshModelsQuery: () => [mockGetMeshModelsData, modelsResState],
  useLazyGetComponentsQuery: () => [mockGetComponentsData, componentsResState],
  useLazyGetRelationshipsQuery: () => [mockGetRelationshipsData, relationshipsResState],
  useLazyGetRegistrantsQuery: () => [mockGetRegistrantsData, registrantsResState],
  useLazyGetConnectionDefinitionsQuery: () => [
    mockGetConnectionDefinitionsData,
    connectionsResState,
  ],
}));

import MeshModelComponent from './MeshModelComponent';

const component = (id: string) => ({ id, displayName: id });

describe('MeshModelComponent components infinite scroll', () => {
  beforeEach(() => {
    scrollRefCalls = 0;
    loadNextComponentsPage = () => {};
    routerSearchQuery = null;

    modelsResState = { data: undefined, isLoading: false, isFetching: false };
    relationshipsResState = { data: undefined, isLoading: false, isFetching: false };
    registrantsResState = { data: undefined, isLoading: false, isFetching: false };
    connectionsResState = { data: undefined, isLoading: false, isFetching: false };
    // The last components response: page 0 of 60 at 25 per page, so there is more to load.
    componentsResState = {
      data: { page: 0, pageSize: 25, totalCount: 60 },
      isLoading: false,
      isFetching: false,
    };

    mockUseHasPermission.mockReset();
    mockUseHasPermission.mockReturnValue(true);
    for (const hook of [
      mockUseGetMeshModelsQuery,
      mockUseGetComponentsQuery,
      mockUseGetRelationshipsQuery,
      mockUseGetRegistrantsQuery,
      mockUseGetConnectionDefinitionsQuery,
    ]) {
      hook.mockReset();
      hook.mockReturnValue({ data: { totalCount: 60 } });
    }
    for (const trigger of [
      mockGetMeshModelsData,
      mockGetRelationshipsData,
      mockGetRegistrantsData,
      mockGetConnectionDefinitionsData,
    ]) {
      trigger.mockReset();
      trigger.mockResolvedValue({ data: {} });
    }
    mockGetComponentsData.mockReset();
    mockGetComponentsData
      .mockResolvedValueOnce({ data: { components: [component('c-1')] } })
      .mockResolvedValueOnce({ data: { components: [component('c-26')] } });
  });

  it('requests the next components page when the list is scrolled to the end', async () => {
    const { getByTestId } = render(<MeshModelComponent />);

    await waitFor(() => expect(mockGetComponentsData).toHaveBeenCalledTimes(1));
    expect(mockGetComponentsData.mock.calls[0][0].params).toMatchObject({ page: 0 });
    await waitFor(() =>
      expect(getByTestId('meshery-tree-view')).toHaveAttribute('data-count', '1'),
    );

    act(() => {
      loadNextComponentsPage();
    });

    await waitFor(() => expect(mockGetComponentsData).toHaveBeenCalledTimes(2));
    expect(mockGetComponentsData.mock.calls[1][0].params).toMatchObject({ page: 1 });
    // The second page is appended to the first, not swapped in for it.
    await waitFor(() =>
      expect(getByTestId('meshery-tree-view')).toHaveAttribute('data-count', '2'),
    );
  });

  it('does not repeat the search request when the list is scrolled during a search', async () => {
    routerSearchQuery = 'istio';
    const { getByTestId } = render(<MeshModelComponent />);

    await waitFor(() => expect(mockGetComponentsData).toHaveBeenCalledTimes(1));
    expect(mockGetComponentsData.mock.calls[0][0].params).toMatchObject({
      page: 0,
      pagesize: 'all',
      search: 'istio',
    });
    await waitFor(() =>
      expect(getByTestId('meshery-tree-view')).toHaveAttribute('data-count', '1'),
    );

    act(() => {
      loadNextComponentsPage();
    });

    // A search already returns every match, so scrolling has nothing more to load.
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(mockGetComponentsData).toHaveBeenCalledTimes(1);
  });

  // The real scroll observer is created in a setTimeout and can fire with a
  // callback captured on an earlier render. Such a stale call must not advance
  // past a page that has not arrived yet, or it cancels the in-flight fetch and
  // the list never grows.
  it('does not skip ahead or cancel the in-flight page when a stale scroll callback fires', async () => {
    const pageOne = createControllableQueryPromise<any>();
    mockGetComponentsData.mockReset();
    mockGetComponentsData
      .mockResolvedValueOnce({ data: { components: [component('c-1')] } })
      .mockReturnValueOnce(pageOne.promise)
      .mockResolvedValue({ data: { components: [component('c-extra')] } });
    const { getByTestId } = render(<MeshModelComponent />);

    await waitFor(() =>
      expect(getByTestId('meshery-tree-view')).toHaveAttribute('data-count', '1'),
    );
    const staleCallback = loadNextComponentsPage;

    act(() => {
      staleCallback();
    });
    await waitFor(() => expect(mockGetComponentsData).toHaveBeenCalledTimes(2));
    expect(mockGetComponentsData.mock.calls[1][0].params).toMatchObject({ page: 1 });

    // The observer fires again with the callback from before page 1 was requested.
    act(() => {
      staleCallback();
    });
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(mockGetComponentsData).toHaveBeenCalledTimes(2);
    expect(pageOne.promise.abort).not.toHaveBeenCalled();

    await act(async () => {
      pageOne.resolve({ data: { components: [component('c-26')] } });
    });
    await waitFor(() =>
      expect(getByTestId('meshery-tree-view')).toHaveAttribute('data-count', '2'),
    );
  });

  it('does not repeat the search request when a stale scroll callback fires during a search', async () => {
    mockGetComponentsData.mockResolvedValue({ data: { components: [component('c-x')] } });
    const { rerender } = render(<MeshModelComponent />);
    await waitFor(() => expect(mockGetComponentsData).toHaveBeenCalledTimes(1));
    // Captured before the search started, so its closure has no search text.
    const staleCallback = loadNextComponentsPage;

    rerender(<MeshModelComponent externalSearchText="istio-ingress" />);
    await waitFor(() =>
      expect(mockGetComponentsData.mock.lastCall?.[0].params).toMatchObject({
        search: 'istio-ingress',
      }),
    );
    const callsAfterSearch = mockGetComponentsData.mock.calls.length;

    act(() => {
      staleCallback();
    });
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(mockGetComponentsData).toHaveBeenCalledTimes(callsAfterSearch);
  });

  it('does not abort or repeat the search request when the tree reaches the bottom', async () => {
    const search = createControllableQueryPromise<any>();
    mockGetComponentsData.mockReset();
    mockGetComponentsData
      .mockResolvedValueOnce({ data: { components: [component('c-1')] } })
      .mockReturnValueOnce(search.promise)
      .mockResolvedValue({ data: { components: [component('c-other')] } });
    const { rerender, getByTestId } = render(<MeshModelComponent />);
    await waitFor(() => expect(mockGetComponentsData).toHaveBeenCalledTimes(1));

    // Scrolled to the bottom before searching.
    treeScrolledToBottom('Components');
    rerender(<MeshModelComponent externalSearchText="Gateway" />);
    await waitFor(() => expect(mockGetComponentsData).toHaveBeenCalledTimes(2));
    expect(mockGetComponentsData.mock.calls[1][0].params).toMatchObject({
      page: 0,
      pagesize: 'all',
      search: 'Gateway',
    });

    // Scrolled to the bottom again while the search is active.
    treeScrolledToBottom('Components');
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(mockGetComponentsData).toHaveBeenCalledTimes(2);
    expect(search.promise.abort).not.toHaveBeenCalled();

    await act(async () => {
      search.resolve({ data: { components: [component('gw-1'), component('gw-2')] } });
    });
    await waitFor(() =>
      expect(getByTestId('meshery-tree-view')).toHaveAttribute('data-count', '2'),
    );
  });

  it('starts again from the first components page after a search is cleared', async () => {
    mockGetComponentsData.mockResolvedValue({ data: { components: [component('c-x')] } });
    const { rerender } = render(<MeshModelComponent />);

    await waitFor(() => expect(mockGetComponentsData).toHaveBeenCalledTimes(1));
    act(() => {
      loadNextComponentsPage();
    });
    await waitFor(() => expect(mockGetComponentsData).toHaveBeenCalledTimes(2));
    expect(mockGetComponentsData.mock.calls[1][0].params).toMatchObject({ page: 1 });

    rerender(<MeshModelComponent externalSearchText="istio" />);
    await waitFor(() =>
      expect(mockGetComponentsData.mock.lastCall?.[0].params).toMatchObject({ search: 'istio' }),
    );

    rerender(<MeshModelComponent externalSearchText="" />);
    await waitFor(() =>
      expect(mockGetComponentsData.mock.lastCall?.[0].params).toMatchObject({ search: '' }),
    );
    expect(mockGetComponentsData.mock.lastCall?.[0].params).toMatchObject({
      page: 0,
      pagesize: 25,
    });
  });
});
