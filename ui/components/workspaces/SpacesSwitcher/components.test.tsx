import React from 'react';
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, fireEvent } from '@testing-library/react';
import { WorkspaceModalContext } from '@/utils/context/WorkspaceModalContextProvider';
import { MultiContentSelectToolbar } from './components';

vi.mock('@/utils/context/WorkspaceModalContextProvider', () => ({
  WorkspaceModalContext: React.createContext({
    multiSelectedContent: [],
    setMultiSelectedContent: vi.fn(),
  }),
}));

vi.mock('@/utils/can', () => ({
  __esModule: true,
  default: () => true,
}));

vi.mock('@/rtk-query/user', () => ({
  getAllUsers: vi.fn(),
}));

vi.mock('@/components/designs/ImportDesignModal', () => ({
  ImportDesignModal: () => null,
}));

vi.mock('@/utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify: vi.fn() }),
}));

vi.mock('@/components/layout/Navigator/Navigator', () => ({
  __esModule: true,
  default: () => null,
  DesignIcon: () => <svg />,
}));

vi.mock('@/store/slices/mesheryUi', () => ({
  updateProgress: vi.fn(),
}));

vi.mock('@/rtk-query/design', () => ({
  useImportDesignMutation: () => [vi.fn()],
}));

vi.mock('@/rtk-query/workspace', () => ({
  useAssignDesignToWorkspaceMutation: () => [vi.fn()],
}));

vi.mock('@/components/designs/import-design-request', () => ({
  buildImportDesignRequestBody: vi.fn(),
}));

vi.mock('./styles', () => ({
  StyledMuiDoubleCheckbox: () => null,
  StyledResponsiveButton: ({
    children,
    startIcon: _startIcon,
    permissionKey: _permissionKey,
    ...props
  }: React.ComponentProps<'button'> & { startIcon?: React.ReactNode; permissionKey?: unknown }) => (
    <button type="button" {...props}>
      {children}
    </button>
  ),
}));

vi.mock('@sistent/sistent', () => ({
  Autocomplete: () => null,
  Avatar: () => null,
  Box: ({ children }: { children?: React.ReactNode }) => <div>{children}</div>,
  Button: ({ children, ...props }: React.ComponentProps<'button'>) => (
    <button type="button" {...props}>
      {children}
    </button>
  ),
  Checkbox: () => null,
  CircularProgress: () => null,
  CloseIcon: () => <svg data-testid="close-icon" />,
  DeleteIcon: () => <svg />,
  ExportIcon: () => <svg />,
  FileUploadIcon: () => <svg />,
  FormControl: ({ children }: { children?: React.ReactNode }) => <div>{children}</div>,
  FormControlLabel: () => null,
  FormGroup: ({ children }: { children?: React.ReactNode }) => <div>{children}</div>,
  Grid2: ({ children }: { children?: React.ReactNode }) => <div>{children}</div>,
  IconButton: ({ children, ...props }: React.ComponentProps<'button'>) => (
    <button type="button" {...props}>
      {children}
    </button>
  ),
  InputLabel: () => null,
  ListItemText: () => null,
  MenuItem: () => null,
  MoveFileIcon: () => <svg />,
  OutlinedInput: () => null,
  PersonIcon: () => <svg />,
  Select: () => null,
  SettingsIcon: () => <svg />,
  ShareIcon: () => <svg />,
  TextField: () => null,
  Typography: ({ children }: { children?: React.ReactNode }) => <span>{children}</span>,
  styled: (Component: React.ElementType) => () => Component,
  useTheme: () => ({
    palette: {
      background: { default: '#fff' },
      common: { white: '#fff' },
      error: { dark: '#b71c1c' },
      icon: { default: '#000', secondary: '#666' },
      text: { default: '#000' },
    },
  }),
}));

describe('MultiContentSelectToolbar', () => {
  const setMultiSelectedContent = vi.fn();

  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('renders an accessible Clear selection button that clears selected content', () => {
    render(
      <WorkspaceModalContext.Provider
        value={{
          multiSelectedContent: [{ id: 'design-1' }],
          setMultiSelectedContent,
        }}
      >
        <MultiContentSelectToolbar
          type="design"
          handleContentMove={vi.fn()}
          handleDownload={vi.fn()}
          handleViewDownload={vi.fn()}
          handleDelete={vi.fn()}
          handleShare={vi.fn()}
          refetch={vi.fn()}
        />
      </WorkspaceModalContext.Provider>,
    );

    expect(screen.getByText('1 design selected')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Move' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Download' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Share' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Delete' })).toBeTruthy();

    const clearBtn = screen.getByRole('button', { name: 'Clear selection' });
    fireEvent.click(clearBtn);
    expect(setMultiSelectedContent).toHaveBeenCalledWith([]);
  });
});
