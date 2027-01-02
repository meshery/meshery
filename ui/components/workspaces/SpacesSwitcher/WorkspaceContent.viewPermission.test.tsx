import React from 'react';
import { render, screen } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { Keys } from '@meshery/schemas/permissions';

const isInOperatorMode = vi.fn();
const canViewViews = vi.fn();
const useGetDesignsOfWorkspaceQuery = vi.fn();
const useGetViewsOfWorkspaceQuery = vi.fn();

vi.mock('@/utils/Enum', () => ({
  APP_MODE: { DESIGN: 'design', OPERATOR: 'operator' },
  RESOURCE_TYPE: { DESIGN: 'design', VIEW: 'view', CATALOG: 'catalog' },
  VISIBILITY: { PUBLIC: 'public', PRIVATE: 'private' },
}));

vi.mock('@/utils/utils', () => ({
  isInOperatorMode: () => isInOperatorMode(),
  JsonParse: (s: string) => JSON.parse(s),
}));

vi.mock('@/rtk-query/workspace', () => ({
  useGetDesignsOfWorkspaceQuery: (...args: unknown[]) => useGetDesignsOfWorkspaceQuery(...args),
  useGetViewsOfWorkspaceQuery: (...args: unknown[]) => useGetViewsOfWorkspaceQuery(...args),
  useGetWorkspacesQuery: vi.fn(),
  useAssignDesignToWorkspaceMutation: () => [vi.fn()],
  useAssignViewToWorkspaceMutation: () => [vi.fn()],
}));

vi.mock('@/rtk-query/design', () => ({
  useDeletePatternFileMutation: () => [vi.fn()],
}));

vi.mock('@/rtk-query/view', () => ({
  useDeleteViewMutation: () => [vi.fn()],
}));

vi.mock('@/utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify: vi.fn() }),
}));

vi.mock('lib/event-types', () => ({
  EVENT_TYPES: { SUCCESS: 'SUCCESS', ERROR: 'ERROR', INFO: 'INFO' },
}));

vi.mock('css/icons.styles', () => ({ iconMedium: {} }));

vi.mock('@/store/slices/mesheryUi', () => ({ updateProgress: vi.fn() }));

vi.mock('@/utils/fileDownloader', () => ({
  default: vi.fn(),
  downloadFileFromContent: vi.fn(),
}));

vi.mock('@/utils/context/WorkspaceModalContextProvider', () => ({
  // Same default as the real context: no selection and a no-op setter.
  WorkspaceModalContext: React.createContext({
    multiSelectedContent: [],
    setMultiSelectedContent: () => {},
  }),
}));

vi.mock('../../designs/export/ExportDesignModal', () => ({ default: () => null }));

vi.mock('next/router', () => ({ useRouter: () => ({ push: vi.fn() }) }));

vi.mock('react-redux', () => ({
  useSelector: (selector: (state: unknown) => unknown) => selector({ ui: { organization: {} } }),
}));

vi.mock('@sistent/sistent', () => ({
  Box: ({ children }: any) => <div>{children}</div>,
  FormControl: ({ children }: any) => <div>{children}</div>,
  Grid2: ({ children }: any) => <div>{children}</div>,
  InputLabel: ({ children }: any) => <label>{children}</label>,
  MenuItem: ({ children, value }: any) => (
    <div data-testid={`type-option-${value}`}>{children}</div>
  ),
  Select: ({ children, value }: any) => (
    <div data-testid="type-select" data-value={value}>
      {children}
    </div>
  ),
  PromptComponent: () => null,
  WorkspaceContentMoveModal: () => null,
  StyledSearchBar: ({ placeholder }: any) => <input placeholder={placeholder} />,
  // Only the KanvasViewViews key varies; every other key is granted.
  useHasPermission: (key: unknown) => (key === Keys.KanvasViewViews ? canViewViews() : true),
  useTheme: () => ({ palette: { text: { default: 'text-default' }, icon: { brand: 'brand' } } }),
  DesignIcon: () => <svg />,
  ViewIcon: () => <svg />,
  PROMPT_VARIANTS: { DANGER: 'danger' },
}));

vi.mock('./components', () => ({
  ImportButton: () => null,
  MultiContentSelectToolbar: () => null,
  SortBySelect: () => null,
  TableListHeader: () => null,
  VisibilitySelect: () => null,
}));

vi.mock('./MainDesignsContent', () => ({
  default: () => <div data-testid="designs-content" />,
}));

vi.mock('./MainViewsContent', () => ({
  default: () => <div data-testid="views-content" />,
}));

import WorkspaceContent from './WorkspaceContent';
import { WorkspaceModalContext } from '@/utils/context/WorkspaceModalContextProvider';

const queryResult = { data: undefined, isLoading: false, isFetching: false, refetch: vi.fn() };
const workspace = { id: 'workspace-1', name: 'Workspace 1' };

// The options of the most recent call to a query hook.
const lastQueryOptions = (hook: ReturnType<typeof vi.fn>) => hook.mock.calls.at(-1)?.[1];

describe('WorkspaceContent view permission', () => {
  beforeEach(() => {
    isInOperatorMode.mockReturnValue(true);
    useGetDesignsOfWorkspaceQuery.mockReset().mockReturnValue(queryResult);
    useGetViewsOfWorkspaceQuery.mockReset().mockReturnValue(queryResult);
  });

  it('shows designs and skips the views query in operator mode without the permission', () => {
    canViewViews.mockReturnValue(false);

    render(<WorkspaceContent workspace={workspace} />);

    expect(screen.getByTestId('type-select')).toHaveAttribute('data-value', 'design');
    expect(screen.queryByTestId('type-option-view')).not.toBeInTheDocument();
    expect(lastQueryOptions(useGetViewsOfWorkspaceQuery)).toEqual({ skip: true });
    expect(lastQueryOptions(useGetDesignsOfWorkspaceQuery)).toEqual({ skip: false });
    expect(screen.getByTestId('designs-content')).toBeInTheDocument();
    expect(screen.queryByTestId('views-content')).not.toBeInTheDocument();
  });

  it('keeps defaulting to views in operator mode with the permission', () => {
    canViewViews.mockReturnValue(true);

    render(<WorkspaceContent workspace={workspace} />);

    expect(screen.getByTestId('type-select')).toHaveAttribute('data-value', 'view');
    expect(screen.getByTestId('type-option-view')).toBeInTheDocument();
    expect(lastQueryOptions(useGetViewsOfWorkspaceQuery)).toEqual({ skip: false });
    expect(lastQueryOptions(useGetDesignsOfWorkspaceQuery)).toEqual({ skip: true });
    expect(screen.getByTestId('views-content')).toBeInTheDocument();
    expect(screen.queryByTestId('designs-content')).not.toBeInTheDocument();
  });

  it('switches to views once the permission loads late', () => {
    canViewViews.mockReturnValue(false);
    const { rerender } = render(<WorkspaceContent workspace={workspace} />);
    expect(screen.getByTestId('designs-content')).toBeInTheDocument();

    canViewViews.mockReturnValue(true);
    rerender(<WorkspaceContent workspace={workspace} />);

    expect(screen.getByTestId('type-select')).toHaveAttribute('data-value', 'view');
    expect(lastQueryOptions(useGetViewsOfWorkspaceQuery)).toEqual({ skip: false });
    expect(screen.getByTestId('views-content')).toBeInTheDocument();
  });

  it('falls back to designs when the permission is revoked mid-session', () => {
    canViewViews.mockReturnValue(true);
    const { rerender } = render(<WorkspaceContent workspace={workspace} />);
    expect(screen.getByTestId('views-content')).toBeInTheDocument();

    canViewViews.mockReturnValue(false);
    rerender(<WorkspaceContent workspace={workspace} />);

    expect(screen.getByTestId('type-select')).toHaveAttribute('data-value', 'design');
    expect(lastQueryOptions(useGetViewsOfWorkspaceQuery)).toEqual({ skip: true });
    expect(screen.getByTestId('designs-content')).toBeInTheDocument();
    expect(screen.queryByTestId('views-content')).not.toBeInTheDocument();
  });

  it('clears the selection when the permission is revoked while views are selected', () => {
    const setMultiSelectedContent = vi.fn();
    const withSelectedView = (ui: React.ReactNode) => (
      <WorkspaceModalContext.Provider
        value={{ multiSelectedContent: [{ id: 'view-1' }], setMultiSelectedContent } as any}
      >
        {ui}
      </WorkspaceModalContext.Provider>
    );

    canViewViews.mockReturnValue(true);
    const { rerender } = render(withSelectedView(<WorkspaceContent workspace={workspace} />));
    expect(setMultiSelectedContent).not.toHaveBeenCalled();

    canViewViews.mockReturnValue(false);
    rerender(withSelectedView(<WorkspaceContent workspace={workspace} />));

    expect(setMultiSelectedContent).toHaveBeenCalledTimes(1);
    expect(setMultiSelectedContent).toHaveBeenCalledWith([]);
  });

  it('keeps the selection while the shown type does not change', () => {
    const setMultiSelectedContent = vi.fn();
    const withSelectedView = (ui: React.ReactNode) => (
      <WorkspaceModalContext.Provider
        value={{ multiSelectedContent: [{ id: 'view-1' }], setMultiSelectedContent } as any}
      >
        {ui}
      </WorkspaceModalContext.Provider>
    );

    canViewViews.mockReturnValue(true);
    const { rerender } = render(withSelectedView(<WorkspaceContent workspace={workspace} />));
    rerender(withSelectedView(<WorkspaceContent workspace={workspace} />));

    expect(setMultiSelectedContent).not.toHaveBeenCalled();
  });
});
