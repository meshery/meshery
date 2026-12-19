import React from 'react';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import MyViewsContent from './MyViewsContent';
import SharedContent from './SharedContent';

const mocks = vi.hoisted(() => {
  const refetchDesigns = vi.fn();
  const refetchViews = vi.fn();
  const failedQuery = (refetch: () => void) => () => ({
    data: undefined,
    isLoading: false,
    isFetching: false,
    isError: true,
    refetch,
  });
  return {
    defaultType: { current: '' },
    refetchDesigns,
    refetchViews,
    useFailedDesignsQuery: failedQuery(refetchDesigns),
    useFailedViewsQuery: failedQuery(refetchViews),
  };
});

vi.mock('@/rtk-query/design', () => ({
  useGetUserDesignsQuery: mocks.useFailedDesignsQuery,
}));
vi.mock('@/rtk-query/view', () => ({
  useFetchViewsQuery: mocks.useFailedViewsQuery,
}));
vi.mock('@/rtk-query/user', () => ({
  useGetLoggedInUserQuery: () => ({ data: { id: 'user-1' } }),
}));

// Stands in for either list: it exposes the page the container asks for and the
// retry callback the container hands down.
const ListStub = vi.hoisted(() => ({ page, setPage, onRetry }: any) => (
  <div>
    <span data-testid="page">{page}</span>
    <button onClick={() => setPage(2)}>Load page 2</button>
    <button onClick={onRetry}>Retry</button>
  </div>
));
vi.mock('./MainDesignsContent', () => ({ default: ListStub }));
vi.mock('./MainViewsContent', () => ({ default: ListStub }));

vi.mock('./components', () => ({
  MultiContentSelectToolbar: () => null,
  SortBySelect: () => null,
  TableListHeader: () => null,
  UserSearchAutoComplete: () => null,
  VisibilitySelect: () => null,
}));
vi.mock('./hooks', () => ({
  getDefaultFilterType: () => mocks.defaultType.current,
  useContentDelete: () => ({ handleDelete: vi.fn() }),
  useContentDownload: () => ({ handleViewDownload: vi.fn() }),
}));
vi.mock('../ShareWorkspaceModal', () => ({ default: () => null }));

vi.mock('@sistent/sistent', () => ({
  Box: ({ children }: any) => <div>{children}</div>,
  FormControl: () => null,
  Grid2: ({ children }: any) => <div>{children}</div>,
  InputLabel: () => null,
  MenuItem: () => null,
  PromptComponent: React.forwardRef(() => null),
  Select: () => null,
  StyledSearchBar: () => null,
  useHasPermission: () => true,
  useTheme: () => ({ palette: { text: { default: '' } } }),
}));

describe.each([
  ['My Views', MyViewsContent, '', mocks.refetchViews],
  ['Shared With Me designs', SharedContent, 'design', mocks.refetchDesigns],
  ['Shared With Me views', SharedContent, 'view', mocks.refetchViews],
])('%s retry', (_name, Content, defaultType, refetch) => {
  beforeEach(() => {
    mocks.defaultType.current = defaultType;
    vi.clearAllMocks();
  });

  it('refetches the failed page without returning to the first one', async () => {
    render(<Content />);
    await userEvent.click(screen.getByRole('button', { name: 'Load page 2' }));

    await userEvent.click(screen.getByRole('button', { name: 'Retry' }));

    expect(refetch).toHaveBeenCalledTimes(1);
    expect(screen.getByTestId('page')).toHaveTextContent('2');
  });
});
