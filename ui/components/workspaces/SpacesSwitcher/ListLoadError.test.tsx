import React from 'react';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import MainDesignsContent from './MainDesignsContent';
import MainViewsContent from './MainViewsContent';

const useInfiniteScroll = vi.hoisted(() => vi.fn(() => ({ loadingRef: { current: null } })));

vi.mock('./hooks', () => ({
  default: useInfiniteScroll,
  handleUpdatePatternVisibility: vi.fn(),
  handleUpdateViewVisibility: vi.fn(),
  useContentDelete: () => ({ handleDelete: vi.fn() }),
  useContentDownload: () => ({ handleDesignDownload: vi.fn(), handleViewDownload: vi.fn() }),
}));

vi.mock('@sistent/sistent', () => {
  const Empty = () => null;
  return {
    Box: ({ children, role }: any) => <div role={role}>{children}</div>,
    Button: ({ children, onClick }: any) => <button onClick={onClick}>{children}</button>,
    Typography: ({ children }: any) => <span>{children}</span>,
    ListItem: ({ children }: any) => <div>{children}</div>,
    ListItemText: ({ primary, secondary }: any) => <span>{primary ?? secondary}</span>,
    Divider: Empty,
    DeleteIcon: Empty,
    ExportIcon: Empty,
    InfoIcon: Empty,
    MergeOutlinedIcon: Empty,
    Modal: Empty,
    OutlinedPatternIcon: Empty,
    PromptComponent: React.forwardRef(() => null),
    ShareIcon: Empty,
    WorkspaceContentMoveModal: Empty,
    useModal: () => ({ openModal: vi.fn(), closeModal: vi.fn() }),
    useRoomActivity: () => [{}],
    useTheme: () => ({ palette: { icon: { default: '' } } }),
    useHasPermission: () => true,
  };
});

vi.mock('./styles', () => ({
  DesignList: ({ children }: any) => <div>{children}</div>,
  LoadingContainer: React.forwardRef(({ children }: any, ref: any) => (
    <div ref={ref}>{children}</div>
  )),
  GhostContainer: React.forwardRef(() => null),
  GhostImage: () => null,
  GhostText: React.forwardRef(() => null),
}));

vi.mock('./DesignViewListItem', () => ({
  default: () => null,
  DesignViewListItemSkeleton: () => <div data-testid="skeleton" />,
}));
vi.mock('./MenuComponent', () => ({ MenuComponent: () => null }));
vi.mock('../../designs/export/ExportDesignModal', () => ({ default: () => null }));
vi.mock('../ShareWorkspaceModal', () => ({ default: () => null }));
vi.mock('../../shared/Modal/Information/InfoModal', () => ({ default: () => null }));
vi.mock('../ViewInfoModal', () => ({ ViewInfoModal: () => null }));
vi.mock('@/assets/icons/MoveFileIcon', () => ({ default: () => null }));

vi.mock('@/rtk-query/design', () => ({
  getDesign: vi.fn(),
  useUpdatePatternFileMutation: () => [vi.fn()],
}));
vi.mock('@/rtk-query/view', () => ({ useUpdateViewVisibilityMutation: () => [vi.fn()] }));
vi.mock('@/rtk-query/user', () => ({
  getUserAccessToken: vi.fn(),
  getUserProfile: vi.fn(),
  useGetLoggedInUserQuery: () => ({ data: { id: 'user-1' } }),
}));
vi.mock('@/rtk-query/meshModel', () => ({ useGetMeshModelsQuery: () => ({ data: undefined }) }));
vi.mock('@/rtk-query/workspace', () => ({
  useAssignDesignToWorkspaceMutation: () => [vi.fn()],
  useAssignViewToWorkspaceMutation: () => [vi.fn()],
  useGetWorkspacesQuery: vi.fn(),
}));
vi.mock('@/utils/utils', () => ({
  isDesignOpenInExtension: vi.fn(),
  mergeDesignWithCurrent: vi.fn(),
  openDesignInExtension: vi.fn(),
  openViewInExtension: vi.fn(),
  useIsDesignerEnabled: () => true,
  useIsOperatorEnabled: () => true,
}));
vi.mock('@/utils/hooks/useNotification', () => ({ useNotification: () => ({ notify: vi.fn() }) }));
vi.mock('@/utils/context/WorkspaceModalContextProvider', () => ({
  WorkspaceModalContext: React.createContext({}),
}));
vi.mock('lib/event-types', () => ({ EVENT_TYPES: {} }));
vi.mock('next/router', () => ({ default: {}, Router: {}, useRouter: () => ({}) }));
vi.mock('react-redux', () => ({ useSelector: (select: any) => select({ ui: {} }) }));

describe.each([
  ['designs', MainDesignsContent, 'designs', 'No Designs found'],
  ['views', MainViewsContent, 'views', 'No Views found'],
])('Spaces switcher %s list', (noun, List: any, itemsProp, emptyMessage) => {
  const renderList = (props: Record<string, unknown>) => {
    const refetch = vi.fn();
    const onRetry = vi.fn();
    render(
      <List
        page={0}
        setPage={vi.fn()}
        isLoading={false}
        isFetching={false}
        isError={false}
        hasMore={false}
        refetch={refetch}
        onRetry={onRetry}
        {...{ [itemsProp]: undefined }}
        {...props}
      />,
    );
    return { refetch, onRetry };
  };

  beforeEach(() => {
    useInfiniteScroll.mockClear();
  });

  it('shows an error with a retry action when the request fails', async () => {
    const { refetch, onRetry } = renderList({ isError: true });

    expect(screen.getByRole('alert')).toHaveTextContent(`Unable to load ${noun}.`);
    expect(screen.queryByText(emptyMessage)).not.toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(onRetry).toHaveBeenCalledTimes(1);
  });

  it('retries the failed page instead of resetting the list', async () => {
    const { refetch, onRetry } = renderList({ isError: true, page: 2, totalCount: 40 });

    await userEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(onRetry).toHaveBeenCalledTimes(1);
    expect(refetch).not.toHaveBeenCalled();
  });

  it('does not report a failed request as an empty list', () => {
    renderList({ isError: true, totalCount: 0 });

    expect(screen.getByRole('alert')).toBeInTheDocument();
    expect(screen.queryByText(emptyMessage)).not.toBeInTheDocument();
  });

  it('keeps the empty message for a successful empty response', () => {
    renderList({ totalCount: 0 });

    expect(screen.getByText(emptyMessage)).toBeInTheDocument();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('shows the loading state instead of the error while a retry is in flight', () => {
    renderList({ isError: true, isFetching: true });

    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(screen.getAllByTestId('skeleton').length).toBeGreaterThan(0);
  });

  it('shows the loading state instead of the empty message while a retry is in flight', () => {
    renderList({ isFetching: true, totalCount: 0 });

    expect(screen.queryByText(emptyMessage)).not.toBeInTheDocument();
    expect(screen.getAllByTestId('skeleton').length).toBeGreaterThan(0);
  });

  it('stops loading further pages after a failure', () => {
    renderList({ isError: true, hasMore: true, totalCount: 20 });

    expect(useInfiniteScroll).toHaveBeenLastCalledWith(expect.objectContaining({ hasMore: false }));
  });
});
