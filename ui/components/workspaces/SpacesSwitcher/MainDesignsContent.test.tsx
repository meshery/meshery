import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import MainDesignsContent from './MainDesignsContent';

const { openModalMock, getDesignMock } = vi.hoisted(() => ({
  openModalMock: vi.fn(),
  getDesignMock: vi.fn(),
}));

vi.mock('@/rtk-query/design', () => ({
  getDesign: getDesignMock,
  useUpdatePatternFileMutation: () => [vi.fn()],
}));

vi.mock('@/rtk-query/user', () => ({
  getUserAccessToken: vi.fn(),
  getUserProfile: vi.fn(),
  useGetLoggedInUserQuery: () => ({ data: { id: 'user-1' } }),
}));

vi.mock('@/rtk-query/meshModel', () => ({
  useGetMeshModelsQuery: () => ({ data: { models: [] } }),
}));

vi.mock('@/rtk-query/workspace', () => ({
  useAssignDesignToWorkspaceMutation: () => [vi.fn()],
  useAssignViewToWorkspaceMutation: () => [vi.fn()],
  useGetWorkspacesQuery: vi.fn(),
}));

vi.mock('@/utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify: vi.fn() }),
}));

vi.mock('@/utils/utils', () => ({
  isDesignOpenInExtension: () => false,
  mergeDesignWithCurrent: vi.fn(),
  openDesignInExtension: vi.fn(),
  useIsDesignerEnabled: () => true,
}));

vi.mock('@/utils/context/WorkspaceModalContextProvider', async () => {
  const react = await import('react');
  return { WorkspaceModalContext: react.createContext(null) };
});

vi.mock('@/assets/icons/MoveFileIcon', () => ({ default: () => null }));

vi.mock('next/router', () => ({
  default: { push: vi.fn() },
  useRouter: () => ({ push: vi.fn() }),
}));

vi.mock('react-redux', () => ({
  useSelector: (selector) =>
    selector({ ui: { providerCapabilities: {}, organization: { id: 'org-1' } } }),
}));

vi.mock('./hooks', () => ({
  default: () => ({ loadingRef: { current: null } }),
  handleUpdatePatternVisibility: vi.fn(),
  useContentDelete: () => ({ handleDelete: vi.fn() }),
  useContentDownload: () => ({ handleDesignDownload: vi.fn() }),
}));

vi.mock('./styles', async () => {
  const react = await import('react');
  const box = react.forwardRef(({ children }: any, ref: any) => <div ref={ref}>{children}</div>);
  return {
    DesignList: box,
    GhostContainer: box,
    GhostImage: () => null,
    GhostText: box,
    LoadingContainer: box,
  };
});

vi.mock('./MenuComponent', () => ({
  MenuComponent: ({ options }) => (
    <div>
      {options.map((option) => (
        <button key={option.id} onClick={option.handler}>
          {option.id}
        </button>
      ))}
    </div>
  ),
}));

vi.mock('./DesignViewListItem', () => ({
  default: ({ MenuComponent }) => <div>{MenuComponent}</div>,
  DesignViewListItemSkeleton: () => null,
}));

vi.mock('../../designs/export/ExportDesignModal', () => ({ default: () => null }));
vi.mock('../ShareWorkspaceModal', () => ({ default: () => null }));
vi.mock('../../shared/Modal/Information/InfoModal', () => ({ default: () => null }));

vi.mock('@sistent/sistent', async (importOriginal) => {
  const actual: any = await importOriginal();
  const react = await import('react');
  return {
    ...actual,
    useModal: () => ({ openModal: openModalMock, closeModal: vi.fn() }),
    useRoomActivity: () => [{}],
    useHasPermission: () => true,
    useTheme: () => ({ palette: { icon: { default: '#000000' } } }),
    Modal: ({ children }) => <div>{children}</div>,
    PromptComponent: react.forwardRef(() => null),
  };
});

const baseProps = {
  page: 0,
  setPage: vi.fn(),
  isLoading: false,
  isFetching: false,
  hasMore: false,
  totalCount: 2,
  workspace: null,
  refetch: vi.fn(),
  isMultiSelectMode: false,
};

describe('MainDesignsContent info modal title', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('opens with the fetched design name on the first click', async () => {
    getDesignMock.mockResolvedValue({
      data: { id: 'design-1', name: 'Fetched Design', userId: 'user-1' },
    });

    render(
      <MainDesignsContent {...baseProps} designs={[{ id: 'design-1', name: 'List Design' }]} />,
    );

    fireEvent.click(screen.getByRole('button', { name: 'info' }));

    await waitFor(() => expect(openModalMock).toHaveBeenCalledTimes(1));
    expect(openModalMock).toHaveBeenCalledWith({ title: 'Fetched Design' });
  });

  it('shows the clicked design name, not the previously clicked one', async () => {
    getDesignMock.mockImplementation(async ({ design_id }) => ({
      data: { id: design_id, name: `Fetched ${design_id}`, userId: 'user-1' },
    }));

    render(
      <MainDesignsContent
        {...baseProps}
        designs={[
          { id: 'a', name: 'A' },
          { id: 'b', name: 'B' },
        ]}
      />,
    );

    const infoButtons = screen.getAllByRole('button', { name: 'info' });
    fireEvent.click(infoButtons[0]);
    await waitFor(() => expect(openModalMock).toHaveBeenCalledTimes(1));
    fireEvent.click(infoButtons[1]);
    await waitFor(() => expect(openModalMock).toHaveBeenCalledTimes(2));

    expect(openModalMock).toHaveBeenNthCalledWith(1, { title: 'Fetched a' });
    expect(openModalMock).toHaveBeenNthCalledWith(2, { title: 'Fetched b' });
  });

  it('falls back to the list design name when the fetched design has no name', async () => {
    getDesignMock.mockResolvedValue({ data: { id: 'design-1', userId: 'user-1' } });

    render(
      <MainDesignsContent {...baseProps} designs={[{ id: 'design-1', name: 'List Design' }]} />,
    );

    fireEvent.click(screen.getByRole('button', { name: 'info' }));

    await waitFor(() => expect(openModalMock).toHaveBeenCalledTimes(1));
    expect(openModalMock).toHaveBeenCalledWith({ title: 'List Design' });
  });

  it('falls back to the list design name when the fetched name is an empty string', async () => {
    getDesignMock.mockResolvedValue({ data: { id: 'design-1', name: '', userId: 'user-1' } });

    render(
      <MainDesignsContent {...baseProps} designs={[{ id: 'design-1', name: 'List Design' }]} />,
    );

    fireEvent.click(screen.getByRole('button', { name: 'info' }));

    await waitFor(() => expect(openModalMock).toHaveBeenCalledTimes(1));
    expect(openModalMock).toHaveBeenCalledWith({ title: 'List Design' });
  });

  it('falls back to the list design name when the fetched name is only whitespace', async () => {
    getDesignMock.mockResolvedValue({ data: { id: 'design-1', name: '   ', userId: 'user-1' } });

    render(
      <MainDesignsContent {...baseProps} designs={[{ id: 'design-1', name: 'List Design' }]} />,
    );
    fireEvent.click(screen.getByRole('button', { name: 'info' }));

    await waitFor(() => expect(openModalMock).toHaveBeenCalledWith({ title: 'List Design' }));
  });

  it('falls back to the list design name when getDesign returns undefined', async () => {
    getDesignMock.mockResolvedValue(undefined);

    render(
      <MainDesignsContent {...baseProps} designs={[{ id: 'design-1', name: 'List Design' }]} />,
    );
    fireEvent.click(screen.getByRole('button', { name: 'info' }));

    await waitFor(() => expect(openModalMock).toHaveBeenCalledWith({ title: 'List Design' }));
  });
});
