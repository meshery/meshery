import React from 'react';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const mockCan = vi.fn(() => true);
let width = 1280;

vi.mock('@/utils/can', () => ({
  default: (...args: unknown[]) => mockCan(...args),
}));

vi.mock('@meshery/schemas/permissions', () => ({
  Keys: {
    WorkspaceManagementEditWorkspace: { id: 'edit', function: 'workspace' },
    WorkspaceManagementDeleteWorkspace: { id: 'delete', function: 'workspace' },
  },
}));

vi.mock('@sistent/sistent', async () => {
  const { default: Box } = await import('@mui/material/Box');
  const actual = await vi.importActual<typeof import('@sistent/sistent')>('@sistent/sistent');
  return {
    PermissionProvider: actual.PermissionProvider,
    SistentThemeProvider: actual.SistentThemeProvider,
    AccessTimeFilledIcon: () => <svg data-testid="time-icon" />,
    CustomTooltip: ({ children, title }: any) => (
      <div data-testid={`tooltip-${title}`}>{children}</div>
    ),
    DeleteIcon: () => <svg data-testid="delete-icon" />,
    EditIcon: () => <svg data-testid="edit-icon" />,
    GroupAddIcon: () => <svg data-testid="group-add-icon" />,
    IconButton: ({ children, onClick, disabled, permissionKey, ...props }: any) => (
      <button
        onClick={onClick}
        disabled={disabled}
        data-permission-key={permissionKey?.id ?? ''}
        {...props}
      >
        {children}
      </button>
    ),
    ListItemIcon: ({ children }: any) => <span>{children}</span>,
    Menu: ({ children, open }: any) =>
      open ? (
        <div data-testid="menu">
          <actual.MenuList>{children}</actual.MenuList>
        </div>
      ) : null,
    MenuItem: ({ children, onClick, disabled, permissionKey, sx }: any) =>
      permissionKey ? (
        <actual.MenuItem
          onClick={onClick}
          disabled={disabled}
          permissionKey={permissionKey}
          sx={sx}
          data-testid="menu-item"
          data-permission-key={permissionKey?.id ?? ''}
        >
          {children}
        </actual.MenuItem>
      ) : (
        <Box
          component="button"
          onClick={onClick}
          disabled={disabled}
          sx={sx}
          data-permission-key={permissionKey?.id ?? ''}
          data-testid="menu-item"
        >
          {children}
        </Box>
      ),
    MoreVertIcon: () => <svg data-testid="more-vert-icon" />,
    useTheme: () => ({ palette: { icon: { default: 'icon-default' } } }),
    useWindowDimensions: () => ({ width }),
    useHasPermission: (key: any) => mockCan(key?.id || key),
  };
});

vi.mock('./styles', () => ({
  TableIconsContainer: ({ children }: any) => <span data-testid="icons-container">{children}</span>,
  IconWrapper: ({ children }: any) => <div data-testid="icon-wrapper">{children}</div>,
}));

vi.mock('css/icons.styles', () => ({
  iconMedium: {},
}));

vi.mock('.', () => ({
  WORKSPACE_ACTION_TYPES: { CREATE: 'create', EDIT: 'edit' },
}));

import WorkspaceActionList from './WorkspaceActionList';
import { PermissionProvider, SistentThemeProvider } from '@sistent/sistent';

describe('WorkspaceActionList', () => {
  const handleTeamsModalOpen = vi.fn();
  const handleActivityModalOpen = vi.fn();
  const handleWorkspaceModalOpen = vi.fn();
  const handleDeleteWorkspaceConfirm = vi.fn();
  const workspace = { id: 'ws-1', name: 'devspace' };

  beforeEach(() => {
    handleTeamsModalOpen.mockReset();
    handleActivityModalOpen.mockReset();
    handleWorkspaceModalOpen.mockReset();
    handleDeleteWorkspaceConfirm.mockReset();
    mockCan.mockReset();
    mockCan.mockReturnValue(true);
    width = 1280;
  });

  const renderComponent = (wrapper?: React.ComponentType<{ children: React.ReactNode }>) =>
    render(
      <WorkspaceActionList
        handleTeamsModalOpen={handleTeamsModalOpen}
        handleActivityModalOpen={handleActivityModalOpen}
        handleWorkspaceModalOpen={handleWorkspaceModalOpen}
        handleDeleteWorkspaceConfirm={handleDeleteWorkspaceConfirm}
        workspaceId={workspace.id}
        workspaceName={workspace.name}
        selectedWorkspace={workspace}
      />,
      { wrapper },
    );

  it('renders four direct-action buttons on desktop widths', () => {
    renderComponent();
    // 4 actions on desktop: teams, activity, edit, delete
    const buttons = screen.getAllByRole('button');
    expect(buttons.length).toBe(4);
    expect(screen.getByTestId('tooltip-Assign Teams')).toBeInTheDocument();
    expect(screen.getByTestId('tooltip-Recent Activity')).toBeInTheDocument();
    expect(screen.getByTestId('tooltip-Edit Workspace')).toBeInTheDocument();
    expect(screen.getByTestId('tooltip-Delete Workspace')).toBeInTheDocument();
  });

  it('calls handleTeamsModalOpen with the workspace id and name', async () => {
    const user = userEvent.setup();
    renderComponent();

    const teamsButton = screen.getByRole('button', { name: /assign-teams/i });
    await user.click(teamsButton);
    expect(handleTeamsModalOpen).toHaveBeenCalledWith(expect.anything(), 'ws-1', 'devspace');
  });

  it('calls handleActivityModalOpen when activity button is clicked', async () => {
    const user = userEvent.setup();
    renderComponent();
    await user.click(screen.getByRole('button', { name: /recent-activity/i }));
    expect(handleActivityModalOpen).toHaveBeenCalledWith(expect.anything(), 'ws-1', 'devspace');
  });

  it('calls handleWorkspaceModalOpen with the edit action and selected workspace', async () => {
    const user = userEvent.setup();
    renderComponent();
    await user.click(screen.getByRole('button', { name: /edit-workspace/i }));
    expect(handleWorkspaceModalOpen).toHaveBeenCalledWith(expect.anything(), 'edit', workspace);
  });

  it('calls handleDeleteWorkspaceConfirm when delete button is clicked', async () => {
    const user = userEvent.setup();
    renderComponent();
    await user.click(screen.getByRole('button', { name: /delete-workspace/i }));
    expect(handleDeleteWorkspaceConfirm).toHaveBeenCalledWith(expect.anything(), workspace);
  });

  it('passes the correct permission keys to edit/delete actions', () => {
    renderComponent();
    expect(screen.getByRole('button', { name: /edit-workspace/i })).toHaveAttribute(
      'data-permission-key',
      'edit',
    );
    expect(screen.getByRole('button', { name: /delete-workspace/i })).toHaveAttribute(
      'data-permission-key',
      'delete',
    );
  });

  it('switches to a mobile menu when the viewport is narrow', async () => {
    width = 800;
    const user = userEvent.setup();
    renderComponent();

    const trigger = screen.getByRole('button', { name: 'Actions for workspace devspace' });
    expect(trigger).toHaveAttribute('aria-haspopup', 'menu');
    expect(trigger).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByTestId('menu')).not.toBeInTheDocument();

    await user.click(trigger);
    expect(trigger).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByTestId('menu')).toBeInTheDocument();
    // Each of the 4 actions should be rendered as a menu item
    expect(screen.getAllByTestId('menu-item')).toHaveLength(4);
  });

  it('uses a fallback aria-label on the mobile menu trigger when workspaceName is omitted', () => {
    width = 800;
    render(
      <WorkspaceActionList
        handleTeamsModalOpen={handleTeamsModalOpen}
        handleActivityModalOpen={handleActivityModalOpen}
        handleWorkspaceModalOpen={handleWorkspaceModalOpen}
        handleDeleteWorkspaceConfirm={handleDeleteWorkspaceConfirm}
        workspaceId={workspace.id}
        workspaceName={undefined}
        selectedWorkspace={workspace}
      />,
    );

    const trigger = screen.getByRole('button', { name: 'Workspace actions' });
    expect(trigger).toHaveAttribute('aria-haspopup', 'menu');
    expect(trigger).toHaveAttribute('aria-expanded', 'false');
  });

  it('uses the fallback aria-label when workspaceName is whitespace-only', () => {
    width = 800;
    render(
      <WorkspaceActionList
        handleTeamsModalOpen={handleTeamsModalOpen}
        handleActivityModalOpen={handleActivityModalOpen}
        handleWorkspaceModalOpen={handleWorkspaceModalOpen}
        handleDeleteWorkspaceConfirm={handleDeleteWorkspaceConfirm}
        workspaceId={workspace.id}
        workspaceName="   "
        selectedWorkspace={workspace}
      />,
    );

    const trigger = screen.getByRole('button', { name: 'Workspace actions' });
    expect(trigger).toHaveAttribute('aria-haspopup', 'menu');
    expect(trigger).toHaveAttribute('aria-expanded', 'false');
  });

  it('reserves shield clearance on every rendered mobile action', async () => {
    width = 800;
    const user = userEvent.setup();
    renderComponent();
    await user.click(screen.getByRole('button', { name: 'Actions for workspace devspace' }));
    for (const item of screen.getAllByTestId('menu-item')) {
      expect(item).toHaveStyle({ minWidth: '160px', paddingRight: '36px' });
    }
  });
  it('reserves label gutters beside the real shields for denied mobile workspace actions', async () => {
    width = 800;
    const can = vi.fn(() => false);
    const user = userEvent.setup();
    renderComponent(({ children }) => (
      <SistentThemeProvider>
        <PermissionProvider userHasPermission={can}>{children}</PermissionProvider>
      </SistentThemeProvider>
    ));
    await user.click(screen.getByRole('button', { name: 'Actions for workspace devspace' }));
    expect(screen.getAllByTestId('SecurityIcon')).toHaveLength(2);
    for (const name of ['Edit Workspace', 'Delete Workspace']) {
      const item = screen.getByRole('menuitem', { name });
      const surface = item.parentElement?.parentElement;
      const shield = within(surface!).getByTestId('SecurityIcon');
      expect(item).toHaveAttribute('aria-disabled', 'true');
      expect(item).toHaveStyle({ minWidth: '160px', paddingRight: '36px' });
      expect(shield.parentElement).toHaveStyle({ position: 'absolute', right: '8px' });
      expect(surface).toContainElement(item);
      expect(surface).toHaveStyle({ position: 'relative' });
    }
    expect(can).toHaveBeenCalledWith({ id: 'edit', function: 'workspace' });
    expect(can).toHaveBeenCalledWith({ id: 'delete', function: 'workspace' });
  });
});
