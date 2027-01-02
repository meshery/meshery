import React from 'react';
import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';

const mockNotify = vi.fn();
const mockUpdateSelectedOrg = vi.fn();

const mockOrgs = [
  { id: 'org-old', name: 'Old Org' },
  { id: 'org-new', name: 'New Org' },
];

vi.mock('next/router', () => ({
  useRouter: () => ({ push: vi.fn(), pathname: '/' }),
}));

vi.mock('react-redux', () => ({
  useSelector: () => ({ organization: mockOrgs[0], isBeta: false, title: 'Dashboard' }),
}));

vi.mock('@/utils/context/dynamicContext', () => ({
  useDynamicComponent: () => ({ DynamicComponent: null }),
}));

vi.mock('@/utils/context/WorkspaceModalContextProvider', async () => {
  const ReactActual = await vi.importActual<typeof import('react')>('react');
  return {
    WorkspaceModalContext: ReactActual.createContext({
      open: false,
      closeModal: vi.fn(),
      currentLoadedResource: null,
    }),
  };
});

vi.mock('@/utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify: mockNotify }),
}));

vi.mock('@/rtk-query/organization', () => ({
  useGetOrgsQuery: () => ({ data: { organizations: mockOrgs }, isSuccess: true }),
}));

vi.mock('@/rtk-query/user', () => ({
  useGetSelectedOrganization: () => ({ selectedOrganization: mockOrgs[0] }),
  useUpdateSelectedOrganizationMutation: () => [mockUpdateSelectedOrg, { isLoading: false }],
}));

vi.mock('@/assets/icons/OrgOutlinedIcon', () => ({
  default: () => <span />,
}));

vi.mock('css/icons.styles', () => ({
  iconLarge: {},
  iconXLarge: {},
}));

vi.mock('./WorkspaceSwitcher', () => ({
  default: () => null,
}));

vi.mock('./MobileViewSwitcher', () => ({
  MobileOrgWksSwither: () => null,
}));

vi.mock('../WorkspaceFormModal', () => ({
  default: () => null,
}));

vi.mock('./BottomSheetInlineSelect', () => ({
  BottomSheetInlineSelect: () => null,
}));

vi.mock('@sistent/sistent', () => ({
  Button: ({ children, onClick }: { children: React.ReactNode; onClick?: () => void }) => (
    <button type="button" onClick={onClick}>
      {children}
    </button>
  ),
  Box: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  FormControl: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  FormControlLabel: ({ control }: { control: React.ReactNode }) => <div>{control}</div>,
  FormGroup: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  Grid2: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  MenuItem: ({ value }: { children: React.ReactNode; value: string }) => (
    <option value={value}>{value}</option>
  ),
  styled: (Comp: React.ComponentType<any> | string) => () => {
    const MockStyled = ({ children, ...rest }: any) => {
      if (typeof Comp === 'string') {
        return <div {...rest}>{children}</div>;
      }
      return <Comp {...rest}>{children}</Comp>;
    };
    return MockStyled;
  },
  TextField: () => <input />,
  Typography: ({ children }: { children: React.ReactNode }) => <span>{children}</span>,
  Select: ({
    value,
    onChange,
    children,
  }: {
    value: string;
    onChange: (e: { target: { value: string } }) => void;
    children: React.ReactNode;
  }) => (
    <select
      data-testid="org-select"
      value={value}
      onChange={(e) => onChange({ target: { value: e.target.value } })}
    >
      {children}
    </select>
  ),
  useTheme: () => ({
    breakpoints: { down: () => false },
    palette: {
      common: { white: '#fff' },
      background: { brand: { default: '#00b39f' }, constant: { white: '#fff' } },
      icon: { default: '#000' },
      text: { default: '#000', secondary: '#555' },
      action: { selected: '#eee' },
    },
    spacing: () => '8px',
  }),
  WorkspaceIcon: () => <span />,
  CircularProgress: () => <div data-testid="loading" />,
  CustomTooltip: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  useMediaQuery: () => false,
  NoSsr: ({ children }: { children: React.ReactNode }) => <>{children}</>,
}));

import { OrgMenu } from './SpaceSwitcher';
import { getSessionStorageItem } from '@/utils/sessionStorage';
import { EVENT_TYPES } from 'lib/event-types';

describe('OrgMenu organization switch sessionStorage handling', () => {
  const originalLocation = window.location;
  const originalSessionStorageDescriptor = Object.getOwnPropertyDescriptor(
    window,
    'sessionStorage',
  );
  let reloadMock: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    mockNotify.mockReset();
    mockUpdateSelectedOrg.mockReset();
    reloadMock = vi.fn();

    Object.defineProperty(window, 'location', {
      configurable: true,
      writable: true,
      value: { ...originalLocation, reload: reloadMock },
    });

    if (originalSessionStorageDescriptor) {
      Object.defineProperty(window, 'sessionStorage', originalSessionStorageDescriptor);
    }
    window.sessionStorage.clear();
    window.sessionStorage.setItem('currentOrg', JSON.stringify(mockOrgs[0]));
    window.sessionStorage.setItem('keys', JSON.stringify([{ id: 'old-key', function: 'View' }]));
    window.sessionStorage.setItem('currentWorkspace', JSON.stringify({ id: 'ws-old' }));
  });

  afterEach(() => {
    Object.defineProperty(window, 'location', {
      configurable: true,
      writable: true,
      value: originalLocation,
    });
    if (originalSessionStorageDescriptor) {
      Object.defineProperty(window, 'sessionStorage', originalSessionStorageDescriptor);
    }
    vi.restoreAllMocks();
  });

  it('persists the new org, clears stale keys/workspace, and reloads on success', async () => {
    mockUpdateSelectedOrg.mockReturnValue({ unwrap: () => Promise.resolve({}) });

    render(<OrgMenu open={true} />);
    fireEvent.change(screen.getByTestId('org-select'), { target: { value: 'org-new' } });

    await waitFor(() => {
      expect(reloadMock).toHaveBeenCalledTimes(1);
    });
    expect(mockNotify).not.toHaveBeenCalled();
    expect(window.sessionStorage.getItem('currentOrg')).toBe(JSON.stringify(mockOrgs[1]));
    expect(window.sessionStorage.getItem('keys')).toBeNull();
    expect(window.sessionStorage.getItem('currentWorkspace')).toBeNull();
  });

  it('clears stale org state and still reloads when sessionStorage.setItem throws QuotaExceededError', async () => {
    mockUpdateSelectedOrg.mockReturnValue({ unwrap: () => Promise.resolve({}) });
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      const err = new Error('Quota exceeded');
      err.name = 'QuotaExceededError';
      throw err;
    });

    render(<OrgMenu open={true} />);
    fireEvent.change(screen.getByTestId('org-select'), { target: { value: 'org-new' } });

    await waitFor(() => {
      expect(reloadMock).toHaveBeenCalledTimes(1);
    });
    expect(mockNotify).not.toHaveBeenCalled();
    expect(window.sessionStorage.getItem('currentOrg')).toBeNull();
    expect(window.sessionStorage.getItem('keys')).toBeNull();
    expect(window.sessionStorage.getItem('currentWorkspace')).toBeNull();
  });

  it('clears currentOrg when removing stale keys fails so reload refetches keys from the server', async () => {
    mockUpdateSelectedOrg.mockReturnValue({ unwrap: () => Promise.resolve({}) });
    const originalRemoveItem = Storage.prototype.removeItem;
    vi.spyOn(Storage.prototype, 'removeItem').mockImplementation(function (
      this: Storage,
      key: string,
    ) {
      if (key === 'keys') {
        const err = new Error('Cannot remove keys');
        err.name = 'SecurityError';
        throw err;
      }
      return originalRemoveItem.call(this, key);
    });

    render(<OrgMenu open={true} />);
    fireEvent.change(screen.getByTestId('org-select'), { target: { value: 'org-new' } });

    await waitFor(() => {
      expect(reloadMock).toHaveBeenCalledTimes(1);
    });
    expect(mockNotify).not.toHaveBeenCalled();
    expect(window.sessionStorage.getItem('currentOrg')).toBeNull();
    expect(window.sessionStorage.getItem('currentWorkspace')).toBeNull();
  });

  it('does not report failure and still reloads when accessing window.sessionStorage throws SecurityError', async () => {
    mockUpdateSelectedOrg.mockReturnValue({ unwrap: () => Promise.resolve({}) });
    Object.defineProperty(window, 'sessionStorage', {
      configurable: true,
      get() {
        const err = new Error('Access denied');
        err.name = 'SecurityError';
        throw err;
      },
    });

    render(<OrgMenu open={true} />);
    fireEvent.change(screen.getByTestId('org-select'), { target: { value: 'org-new' } });

    await waitFor(() => {
      expect(reloadMock).toHaveBeenCalledTimes(1);
    });
    expect(mockNotify).not.toHaveBeenCalled();
    // On reload, _app.tsx reads through getSessionStorageItem so SecurityError falls back to server hydration.
    expect(getSessionStorageItem('currentOrg')).toBeNull();
    expect(getSessionStorageItem('keys')).toBeNull();
  });

  it('shows an error notification, skips reload, and preserves sessionStorage when updateSelectedOrg fails', async () => {
    mockUpdateSelectedOrg.mockReturnValue({
      unwrap: () => Promise.reject(new Error('network error')),
    });

    render(<OrgMenu open={true} />);
    fireEvent.change(screen.getByTestId('org-select'), { target: { value: 'org-new' } });

    await waitFor(() => {
      expect(mockNotify).toHaveBeenCalledWith({
        message: 'Failed to switch organization. Please try again.',
        event_type: EVENT_TYPES.ERROR,
      });
    });
    expect(reloadMock).not.toHaveBeenCalled();
    expect(window.sessionStorage.getItem('currentOrg')).toBe(JSON.stringify(mockOrgs[0]));
    expect(window.sessionStorage.getItem('keys')).toBe(
      JSON.stringify([{ id: 'old-key', function: 'View' }]),
    );
    expect(window.sessionStorage.getItem('currentWorkspace')).toBe(
      JSON.stringify({ id: 'ws-old' }),
    );
  });
});
