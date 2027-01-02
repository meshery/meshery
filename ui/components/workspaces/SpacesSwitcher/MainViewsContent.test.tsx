import React from 'react';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const { notify, updateView } = vi.hoisted(() => ({ notify: vi.fn(), updateView: vi.fn() }));

vi.mock('@sistent/sistent', () => ({
  DeleteIcon: () => null,
  Divider: () => null,
  ExportIcon: () => null,
  InfoIcon: () => null,
  ListItem: () => null,
  ListItemText: () => null,
  PromptComponent: React.forwardRef(() => null),
  ShareIcon: () => null,
  WorkspaceContentMoveModal: () => null,
  useHasPermission: () => true,
  useRoomActivity: () => [{}],
  useTheme: () => ({ palette: { icon: {} } }),
}));
vi.mock('./DesignViewListItem', () => ({
  default: ({ selectedItem, onVisibilityChange }: any) => (
    <button onClick={() => onVisibilityChange('private', selectedItem)}>make private</button>
  ),
  DesignViewListItemSkeleton: () => null,
}));
vi.mock('./MenuComponent', () => ({ MenuComponent: () => null }));
vi.mock('./styles', () => ({
  DesignList: ({ children }: any) => <div>{children}</div>,
  LoadingContainer: ({ children }: any) => <div>{children}</div>,
  GhostContainer: () => null,
  GhostImage: () => null,
  GhostText: () => null,
}));
vi.mock('../ShareWorkspaceModal', () => ({ default: () => null }));
vi.mock('../ViewInfoModal', () => ({ ViewInfoModal: () => null }));
vi.mock('@/assets/icons/MoveFileIcon', () => ({ default: () => null }));
vi.mock('@/rtk-query/design', () => ({ useDeletePatternFileMutation: () => [vi.fn()] }));
vi.mock('@/rtk-query/user', () => ({
  getUserAccessToken: vi.fn(),
  getUserProfile: vi.fn(),
  useGetLoggedInUserQuery: () => ({ data: { id: 'user-1' } }),
}));
vi.mock('@/rtk-query/view', () => ({
  useDeleteViewMutation: () => [vi.fn()],
  useUpdateViewVisibilityMutation: () => [updateView],
}));
vi.mock('@/rtk-query/workspace', () => ({
  useAssignDesignToWorkspaceMutation: () => [vi.fn()],
  useAssignViewToWorkspaceMutation: () => [vi.fn()],
  useGetWorkspacesForMoveModalQuery: () => ({}),
}));
vi.mock('@/store/slices/mesheryUi', () => ({ updateProgress: vi.fn() }));
vi.mock('@/utils/context/WorkspaceModalContextProvider', () => ({
  WorkspaceModalContext: React.createContext({}),
}));
vi.mock('@/utils/hooks/useNotification', () => ({ useNotification: () => ({ notify }) }));
vi.mock('@/utils/utils', () => ({
  openViewInExtension: vi.fn(),
  useIsOperatorEnabled: () => true,
}));
vi.mock('css/icons.styles', () => ({ iconMedium: {} }));
vi.mock('next/router', () => ({ Router: {}, useRouter: () => ({}) }));
vi.mock('react-redux', () => ({ useSelector: (select: any) => select({ ui: {} }) }));

import MainViewsContent from './MainViewsContent';

describe('MainViewsContent visibility change', () => {
  const refetch = vi.fn();

  const makePrivate = async (name: string | undefined = 'Production') => {
    render(
      <MainViewsContent
        page={0}
        setPage={vi.fn()}
        isLoading={false}
        isFetching={false}
        views={[{ id: 'v1', name, userId: 'user-1', visibility: 'public' }]}
        hasMore={false}
        totalCount={1}
        workspace={undefined}
        refetch={refetch}
        isMultiSelectMode={false}
      />,
    );
    await userEvent.click(screen.getByText('make private'));
    await waitFor(() => expect(refetch).toHaveBeenCalledTimes(1));
  };

  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('shows the reason when the change fails', async () => {
    updateView.mockResolvedValue({ error: { status: 403, data: { error: 'not allowed' } } });
    await makePrivate();
    expect(notify).toHaveBeenCalledExactlyOnceWith({
      message: 'Error while updating the visibility of "Production": not allowed',
      event_type: expect.objectContaining({ type: 'error' }),
    });
  });

  it('names no view in the error when the view has no name', async () => {
    updateView.mockResolvedValue({ error: { status: 403, data: { error: 'not allowed' } } });
    await makePrivate('');
    expect(notify).toHaveBeenCalledWith(
      expect.objectContaining({
        message: 'Error while updating the visibility of "this view": not allowed',
      }),
    );
  });

  it('shows no error when the change succeeds', async () => {
    updateView.mockResolvedValue({ data: {} });
    await makePrivate();
    expect(updateView).toHaveBeenCalledWith({ id: 'v1', body: { visibility: 'private' } });
    expect(notify).not.toHaveBeenCalled();
  });
});
