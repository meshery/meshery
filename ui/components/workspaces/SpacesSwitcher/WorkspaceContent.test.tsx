import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const { getViewsQuerySpy, getDesignsQuerySpy } = vi.hoisted(() => ({
  getViewsQuerySpy: vi.fn(),
  getDesignsQuerySpy: vi.fn(),
}));

vi.mock('@meshery/schemas/permissions', () => ({
  Keys: new Proxy({}, { get: () => ({ id: 'id', function: 'fn' }) }),
}));

vi.mock('@sistent/sistent', () => ({
  Box: ({ children }: any) => <div>{children}</div>,
  FormControl: ({ children }: any) => <div>{children}</div>,
  Grid2: ({ children }: any) => <div>{children}</div>,
  InputLabel: ({ children }: any) => <label>{children}</label>,
  MenuItem: ({ value, children }: any) => <option value={value}>{children}</option>,
  PromptComponent: React.forwardRef(() => null),
  Select: ({ value, label, onChange, children }: any) => (
    <select aria-label={label || 'Type'} value={value} onChange={onChange}>
      {children}
    </select>
  ),
  StyledSearchBar: () => null,
  WorkspaceContentMoveModal: () => null,
  useHasPermission: () => true,
  useTheme: () => ({ palette: { icon: { default: '#000' }, text: { default: '#000' } } }),
}));

vi.mock('./MainDesignsContent', () => ({ default: () => <div data-testid="designs-content" /> }));
vi.mock('./MainViewsContent', () => ({ default: () => <div data-testid="views-content" /> }));

vi.mock('./components', () => ({
  ImportButton: () => null,
  MultiContentSelectToolbar: () => null,
  SortBySelect: ({ sortBy, handleSortByChange, includeVisibility }: any) => (
    <select
      aria-label="Sort By"
      data-testid="sort-by-select"
      value={sortBy}
      onChange={handleSortByChange}
    >
      <option value="updated_at desc">Last Modified</option>
      <option value="name asc">A to Z</option>
      <option value="created_at asc">Oldest</option>
      {includeVisibility && (
        <>
          <option value="visibility asc">Visibility A to Z</option>
          <option value="visibility desc">Visibility Z to A</option>
        </>
      )}
    </select>
  ),
  TableListHeader: () => null,
  VisibilitySelect: () => null,
}));

vi.mock('@/rtk-query/workspace', () => ({
  useGetDesignsOfWorkspaceQuery: (args: any) => {
    getDesignsQuerySpy(args);
    return {
      data: { designs: [], totalCount: 0 },
      isLoading: false,
      isFetching: false,
      refetch: vi.fn(),
    };
  },
  useGetViewsOfWorkspaceQuery: (args: any) => {
    getViewsQuerySpy(args);
    return {
      data: { views: [], totalCount: 0 },
      isLoading: false,
      isFetching: false,
      refetch: vi.fn(),
    };
  },
  useGetWorkspacesForMoveModalQuery: () => ({ data: { workspaces: [] } }),
  useAssignDesignToWorkspaceMutation: () => [vi.fn()],
  useAssignViewToWorkspaceMutation: () => [vi.fn()],
}));

vi.mock('./hooks', () => ({
  getDefaultFilterType: () => 'design',
  useContentDelete: () => ({ handleDelete: vi.fn() }),
  useContentDownload: () => ({ handleDesignDownload: vi.fn(), handleViewDownload: vi.fn() }),
}));

vi.mock('../../designs/export/ExportDesignModal', () => ({ default: () => null }));
vi.mock('@/utils/context/WorkspaceModalContextProvider', () => ({
  WorkspaceModalContext: React.createContext({ setSelectedWorkspace: vi.fn() }),
}));
vi.mock('next/router', () => ({ useRouter: () => ({ push: vi.fn() }) }));
vi.mock('react-redux', () => ({
  useSelector: (fn: any) => fn({ ui: { organization: { id: 'org-1' } } }),
}));
vi.mock('@/utils/hooks/useNotification', () => ({ useNotification: () => ({ notify: vi.fn() }) }));

import WorkspaceContent from './WorkspaceContent';

describe('WorkspaceContent sort order', () => {
  beforeEach(() => {
    getViewsQuerySpy.mockClear();
    getDesignsQuerySpy.mockClear();
  });

  it('uses updated_at desc by default for both Designs and Views', () => {
    render(<WorkspaceContent workspace={{ id: 'ws-1', name: 'Test Workspace' }} />);

    expect(getDesignsQuerySpy.mock.calls.at(-1)?.[0]).toMatchObject({
      workspaceId: 'ws-1',
      order: 'updated_at desc',
    });
    expect(getViewsQuerySpy.mock.calls.at(-1)?.[0]).toMatchObject({
      workspaceId: 'ws-1',
      order: 'updated_at desc',
    });
  });

  it('passes selected Sort By option to the Views query without hardcoding updated_at desc', () => {
    render(<WorkspaceContent workspace={{ id: 'ws-1', name: 'Test Workspace' }} />);

    fireEvent.change(screen.getByLabelText('Type'), { target: { value: 'view' } });
    fireEvent.change(screen.getByTestId('sort-by-select'), { target: { value: 'name asc' } });

    expect(getViewsQuerySpy.mock.calls.at(-1)?.[0]).toMatchObject({
      workspaceId: 'ws-1',
      order: 'name asc',
      page: 0,
    });
    expect(getDesignsQuerySpy.mock.calls.at(-1)?.[0]).toMatchObject({
      workspaceId: 'ws-1',
      order: 'name asc',
    });
  });

  it('passes visibility sort to the Designs query', () => {
    render(<WorkspaceContent workspace={{ id: 'ws-1', name: 'Test Workspace' }} />);

    fireEvent.change(screen.getByTestId('sort-by-select'), {
      target: { value: 'visibility desc' },
    });

    expect(getDesignsQuerySpy.mock.calls.at(-1)?.[0]).toMatchObject({
      workspaceId: 'ws-1',
      order: 'visibility desc',
      page: 0,
    });
  });

  it('resets visibility sort when switching from Designs to Views', () => {
    render(<WorkspaceContent workspace={{ id: 'ws-1', name: 'Test Workspace' }} />);

    fireEvent.change(screen.getByTestId('sort-by-select'), {
      target: { value: 'visibility desc' },
    });
    fireEvent.change(screen.getByLabelText('Type'), { target: { value: 'view' } });

    expect(getViewsQuerySpy.mock.calls.at(-1)?.[0]).toMatchObject({
      workspaceId: 'ws-1',
      order: 'updated_at desc',
    });
  });
});
