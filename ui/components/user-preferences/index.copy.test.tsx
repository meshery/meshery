import React from 'react';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { SistentThemeProvider } from '@sistent/sistent';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const { notify, CAPABILITIES, USER_PREF, STATE } = vi.hoisted(() => ({
  notify: vi.fn(),
  CAPABILITIES: {
    isSuccess: true,
    data: {
      providerType: 'remote',
      packageVersion: 'v1.0.0',
      packageUrl: 'https://example.com/package',
      providerName: 'Test',
      providerDescription: ['Test provider'],
      providerUrl: 'https://example.com',
    },
  },
  USER_PREF: { data: undefined, isSuccess: false, isError: false },
  STATE: { ui: { providerCapabilities: { extensions: { userPrefs: [{}] } } } },
}));

vi.mock('@sistent/sistent', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@sistent/sistent')>()),
  useHasPermission: () => true,
}));
vi.mock('react-redux', () => ({
  useDispatch: () => vi.fn(),
  useSelector: (selector: any) => selector(STATE),
}));
vi.mock('@/store/slices/mesheryUi', () => ({
  toggleCatalogContent: vi.fn(),
  updateProgress: vi.fn(),
}));
vi.mock('@/rtk-query/user', () => ({
  useGetProviderCapabilitiesQuery: () => CAPABILITIES,
  useGetUserPrefQuery: () => USER_PREF,
  useUpdateUserPrefMutation: () => [vi.fn(), {}],
  useUpdateUserPrefWithContextMutation: () => [vi.fn()],
  isPreferenceSavedLocallyError: () => false,
}));
vi.mock('../../utils/hooks/useNotification', () => ({ useNotification: () => ({ notify }) }));
vi.mock('../../utils/ExtensionPointSchemaValidator', () => ({
  default: () => (userPrefs: any) => userPrefs ?? null,
}));
vi.mock('@/theme/hooks', () => ({ ThemeTogglerCore: () => null }));
vi.mock('../ExtensionSandbox', () => ({ default: () => null }));
vi.mock('../general/RemoteComponent', () => ({ default: () => null }));
vi.mock('../general/error-404/index', () => ({ default: () => null }));
vi.mock('../settings/MesherySettingsPerformanceComponent', () => ({ default: () => null }));

import UserPreference from './index';

// Browsers only expose navigator.clipboard over HTTPS or on localhost.
describe('provider copy buttons without navigator.clipboard', () => {
  const originalClipboard = Object.getOwnPropertyDescriptor(window.navigator, 'clipboard');
  const originalExecCommand = Object.getOwnPropertyDescriptor(document, 'execCommand');
  let copiedText: string | undefined;

  const stubBrowserCopy = (succeeds: boolean) =>
    Object.defineProperty(document, 'execCommand', {
      configurable: true,
      value: vi.fn(() => {
        const textarea = document.querySelector('textarea');
        // Browsers focus the selected textarea, which blurs the copy button; jsdom does not.
        textarea?.focus();
        copiedText = textarea?.value;
        return succeeds;
      }),
    });

  const restore = (target: object, key: string, original?: PropertyDescriptor) => {
    if (original) Object.defineProperty(target, key, original);
    else Reflect.deleteProperty(target, key);
  };

  beforeEach(() => {
    copiedText = undefined;
    notify.mockReset();
    Object.defineProperty(window.navigator, 'clipboard', { configurable: true, value: undefined });
  });

  afterEach(() => {
    restore(window.navigator, 'clipboard', originalClipboard);
    restore(document, 'execCommand', originalExecCommand);
  });

  const copyProviderUrl = () => {
    render(
      <SistentThemeProvider initialMode="light">
        <UserPreference />
      </SistentThemeProvider>,
    );
    fireEvent.click(screen.getByText('Remote Provider'));
    const button = screen.getByRole('button', { name: 'Copy ProviderUrl' });
    fireEvent.mouseOver(button);
    act(() => button.focus());
    fireEvent.click(button);
  };

  it('copies the value and marks the button as copied', async () => {
    stubBrowserCopy(true);
    copyProviderUrl();

    expect(await screen.findByRole('button', { name: 'Copied ProviderUrl' })).toBeInTheDocument();
    expect(await screen.findByText('Copied!')).toBeVisible();
    expect(copiedText).toBe('https://example.com');
    expect(notify).not.toHaveBeenCalled();
  });

  it('reports an error when the browser refuses the copy', async () => {
    stubBrowserCopy(false);
    copyProviderUrl();

    await waitFor(() =>
      expect(notify).toHaveBeenCalledWith({
        message: 'Failed to copy ProviderUrl',
        event_type: expect.objectContaining({ type: 'error' }),
      }),
    );
    expect(screen.getByRole('button', { name: 'Copy ProviderUrl' })).toBeInTheDocument();
  });
});
