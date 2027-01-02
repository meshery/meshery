import React from 'react';
import { act, render, screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const dispatch = vi.fn();
const listeners = new Set<() => void>();
let mockUiState: {
  providerCapabilities: any;
  isDrawerCollapsed: boolean;
};

const setMockUiState = (next: typeof mockUiState) => {
  mockUiState = next;
  listeners.forEach((listener) => listener());
};

vi.mock('react-redux', async () => {
  const react = await import('react');
  return {
    useDispatch: () => dispatch,
    useSelector: (selector: any) => {
      const [, forceRender] = react.useReducer((x) => x + 1, 0);
      react.useEffect(() => {
        listeners.add(forceRender);
        return () => {
          listeners.delete(forceRender);
        };
      }, []);
      return selector({ ui: mockUiState });
    },
  };
});

vi.mock('../utils/ExtensionPointSchemaValidator', () => ({
  default: (type: string) => (input: any) => {
    if (!Array.isArray(input)) return [];
    if (type === 'navigator') {
      return input.map((item) => ({
        ...item,
        href: item.href?.uri ? `/extension${item.href.uri}` : item.href || '',
        children: [],
      }));
    }
    return input;
  },
}));

vi.mock('./shared/LoadingState/LoadingComponent', () => ({
  default: ({ message }: { message: string }) => <div data-testid="loading-screen">{message}</div>,
}));

vi.mock('@/store/slices/mesheryUi', () => ({
  toggleDrawer: (payload: { isDrawerCollapsed: boolean }) => ({
    type: 'core/toggleDrawer',
    payload,
  }),
}));

import ExtensionSandbox from './ExtensionSandbox';

const MockExtension = ({ url }: { url: string }) => (
  <div data-testid="mock-extension" data-url={url} />
);

describe('ExtensionSandbox', () => {
  beforeEach(() => {
    dispatch.mockClear();
    listeners.clear();
    mockUiState = {
      providerCapabilities: {
        extensions: {
          navigator: [{ href: { uri: '/meshmap' }, component: '/meshmap/index.js' }],
          userPrefs: [{ component: '/prefs/index.js' }],
        },
      },
      isDrawerCollapsed: false,
    };
    window.history.replaceState({}, '', '/extension/meshmap');
  });

  it('auto-collapses the drawer on initial mount for navigator extensions and preserves subsequent manual expansion', async () => {
    render(<ExtensionSandbox type="navigator" Extension={MockExtension} />);

    await waitFor(() =>
      expect(dispatch).toHaveBeenCalledWith({
        type: 'core/toggleDrawer',
        payload: { isDrawerCollapsed: true },
      }),
    );
    expect(dispatch).toHaveBeenCalledTimes(1);
    expect(screen.getByTestId('mock-extension')).toHaveAttribute(
      'data-url',
      '/api/provider/extension/meshmap/index.js',
    );

    // Simulate the store applying the collapse and then the user manually
    // expanding the drawer (isDrawerCollapsed: false -> true -> false).
    act(() => {
      setMockUiState({
        ...mockUiState,
        isDrawerCollapsed: true,
      });
    });
    act(() => {
      setMockUiState({
        ...mockUiState,
        isDrawerCollapsed: false,
      });
    });

    // First-commit-only guard must never re-collapse after manual expansion.
    expect(dispatch).toHaveBeenCalledTimes(1);
  });

  it('does not collapse on later renders when the drawer started collapsed on first commit', () => {
    mockUiState = {
      ...mockUiState,
      isDrawerCollapsed: true,
    };

    render(<ExtensionSandbox type="navigator" Extension={MockExtension} />);
    expect(dispatch).not.toHaveBeenCalled();

    // User expands the drawer after mount; first-commit-only ref must still prevent auto-collapse.
    act(() => {
      setMockUiState({
        ...mockUiState,
        isDrawerCollapsed: false,
      });
    });
    expect(dispatch).not.toHaveBeenCalled();
  });

  it('only evaluates initial drawer collapse on the first commit even if extension type changes later', () => {
    const { rerender } = render(<ExtensionSandbox type="userPrefs" Extension={MockExtension} />);
    expect(dispatch).not.toHaveBeenCalled();

    rerender(<ExtensionSandbox type="navigator" Extension={MockExtension} />);
    expect(dispatch).not.toHaveBeenCalled();
  });
});
