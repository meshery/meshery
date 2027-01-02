import React from 'react';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { Keys } from '@meshery/schemas/permissions';

/**
 * Meshery Cloud card on the Extensions page (meshery/meshery#24735).
 *
 * The card's Learn More button pointed at
 * https://meshery.io/extensions/layer5-cloud, which returns 404. These tests
 * pin the live destination and keep the dead one from coming back.
 */

const { useHasPermission, useGetUserPrefQuery, updateUserPref, notify, dispatch, mutationState } =
  vi.hoisted(() => ({
    useHasPermission: vi.fn(() => true),
    useGetUserPrefQuery: vi.fn(() => ({ data: undefined, isLoading: false })),
    updateUserPref: vi.fn(),
    notify: vi.fn(),
    dispatch: vi.fn(),
    mutationState: { isLoading: false },
  }));

vi.mock('next/head', () => ({
  default: ({ children }: { children: React.ReactNode }) => <>{children}</>,
}));

vi.mock('@sistent/sistent', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@sistent/sistent')>()),
  useHasPermission: (...args: unknown[]) => useHasPermission(...args),
}));

vi.mock('@/rtk-query/user', async () => {
  const { isPreferenceSavedLocallyError } = await import('@/rtk-query/preferenceSyncError');
  return {
    useGetUserPrefQuery: (...args: unknown[]) => useGetUserPrefQuery(...args),
    useUpdateUserPrefMutation: () => [updateUserPref, mutationState],
    isPreferenceSavedLocallyError,
  };
});

vi.mock('@/components/extensions', () => ({
  Adapters: () => <div data-testid="extensions-adapters" />,
  VisualDesignerExtension: () => <div data-testid="visual-designer-extension" />,
}));

vi.mock('@/components/general/error-404', () => ({
  default: ({ permissionKey }: { permissionKey?: { id: string } }) => (
    <div data-testid="default-error">{permissionKey?.id}</div>
  ),
}));

vi.mock('@/utils/hooks', () => ({
  useNotification: () => ({ notify }),
  usePageTitle: vi.fn(),
}));

vi.mock('react-redux', () => ({ useDispatch: () => dispatch }));

vi.mock('@/store/slices/mesheryUi', () => ({
  toggleCatalogContent: (payload: unknown) => ({ type: 'toggleCatalogContent', payload }),
}));

import { EVENT_TYPES } from '../../lib/event-types';
import Extensions, { WrappedCloudExtension } from '../../pages/extensions';

describe('Meshery Cloud extension card', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('opens the live providers docs page in a new tab from Learn More', () => {
    const open = vi.spyOn(window, 'open').mockImplementation(() => null);

    render(<WrappedCloudExtension />);

    expect(screen.getByTestId('meshery-cloud-heading')).toHaveTextContent('Meshery Cloud');
    fireEvent.click(screen.getByTestId('cloud-learn-more-btn'));

    expect(open).toHaveBeenCalledTimes(1);
    expect(open).toHaveBeenCalledWith(
      'https://docs.meshery.io/reference/extensibility/providers/',
      '_blank',
      'noopener,noreferrer',
    );
  });

  it('no longer links to the 404ing layer5-cloud page', () => {
    const open = vi.spyOn(window, 'open').mockImplementation(() => null);

    render(<WrappedCloudExtension />);
    fireEvent.click(screen.getByTestId('cloud-learn-more-btn'));

    expect(open.mock.calls[0][0]).not.toContain('layer5-cloud');
  });
});

describe('Extensions page access gate', () => {
  beforeEach(() => {
    useHasPermission.mockReset();
    useGetUserPrefQuery.mockClear();
  });

  it('renders DefaultError and skips user preferences query when View Extensions is denied', () => {
    useHasPermission.mockReturnValue(false);

    render(<Extensions />);

    expect(useHasPermission).toHaveBeenCalledWith(Keys.ExtensibilityViewExtensions);
    expect(useGetUserPrefQuery).toHaveBeenCalledWith(undefined, { skip: true });
    expect(screen.getByTestId('default-error')).toHaveTextContent(
      Keys.ExtensibilityViewExtensions.id,
    );
    expect(screen.queryByTestId('extensions-adapters')).not.toBeInTheDocument();
  });

  it('renders extensions grid when View Extensions is granted', () => {
    useHasPermission.mockReturnValue(true);

    render(<Extensions />);

    expect(useGetUserPrefQuery).toHaveBeenCalledWith(undefined, { skip: false });
    expect(screen.getByTestId('extensions-adapters')).toBeInTheDocument();
    expect(screen.queryByTestId('default-error')).not.toBeInTheDocument();
  });
});

describe('Catalog Content toggle on the Extensions page', () => {
  const toggleAction = (catalogVisibility: boolean) => ({
    type: 'toggleCatalogContent',
    payload: { catalogVisibility },
  });
  const catalogSwitch = () => screen.getByRole('switch');

  beforeEach(() => {
    useHasPermission.mockReset();
    useHasPermission.mockReturnValue(true);
    updateUserPref.mockReset();
    notify.mockClear();
    dispatch.mockClear();
    mutationState.isLoading = false;
    useGetUserPrefQuery.mockReturnValue({
      data: { usersExtensionPreferences: { catalogContent: true } },
      isLoading: false,
    });
  });

  it('rolls the switch and the shared visibility back when the save fails', async () => {
    const error = new Error('save failed');
    updateUserPref.mockReturnValue({ unwrap: () => Promise.reject(error) });
    const consoleError = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const consoleLog = vi.spyOn(console, 'log').mockImplementation(() => undefined);

    render(<Extensions />);
    expect(catalogSwitch()).toBeChecked();

    fireEvent.click(catalogSwitch());

    await waitFor(() => expect(notify).toHaveBeenCalled());
    expect(consoleError).toHaveBeenCalledWith(error);
    expect(consoleLog).not.toHaveBeenCalled();
    expect(catalogSwitch()).toBeChecked();
    expect(dispatch).toHaveBeenNthCalledWith(1, toggleAction(false));
    expect(dispatch).toHaveBeenLastCalledWith(toggleAction(true));
    expect(notify).toHaveBeenCalledWith(expect.objectContaining({ event_type: EVENT_TYPES.ERROR }));
  });

  it('keeps the new value and warns when the preference was only saved locally', async () => {
    updateUserPref.mockReturnValue({
      unwrap: () =>
        Promise.reject({
          status: 503,
          data: {
            longDescription: [
              'preference saved locally but remote synchronization was not queued: queue full',
            ],
          },
        }),
    });

    render(<Extensions />);
    fireEvent.click(catalogSwitch());

    await waitFor(() => expect(notify).toHaveBeenCalled());
    expect(catalogSwitch()).not.toBeChecked();
    expect(dispatch).toHaveBeenCalledTimes(1);
    expect(dispatch).toHaveBeenCalledWith(toggleAction(false));
    expect(notify).toHaveBeenCalledWith(
      expect.objectContaining({ event_type: EVENT_TYPES.WARNING }),
    );
  });

  it('keeps the new value and reports success when the save works', async () => {
    updateUserPref.mockReturnValue({ unwrap: () => Promise.resolve({}) });

    render(<Extensions />);
    fireEvent.click(catalogSwitch());

    await waitFor(() => expect(notify).toHaveBeenCalled());
    expect(catalogSwitch()).not.toBeChecked();
    expect(dispatch).toHaveBeenCalledTimes(1);
    expect(notify).toHaveBeenCalledWith(
      expect.objectContaining({ event_type: EVENT_TYPES.SUCCESS }),
    );
  });

  it('restores the last saved value when a later save fails before the query refetches', async () => {
    updateUserPref
      .mockReturnValueOnce({ unwrap: () => Promise.resolve({}) })
      .mockReturnValueOnce({ unwrap: () => Promise.reject(new Error('save failed')) });
    vi.spyOn(console, 'error').mockImplementation(() => undefined);

    render(<Extensions />);
    fireEvent.click(catalogSwitch());
    await waitFor(() => expect(notify).toHaveBeenCalledTimes(1));
    expect(catalogSwitch()).not.toBeChecked();

    fireEvent.click(catalogSwitch());
    await waitFor(() => expect(notify).toHaveBeenCalledTimes(2));

    expect(catalogSwitch()).not.toBeChecked();
    expect(dispatch).toHaveBeenLastCalledWith(toggleAction(false));
  });

  it('ignores a toggle while a save is still pending', async () => {
    mutationState.isLoading = true;

    render(<Extensions />);
    expect(catalogSwitch()).toBeDisabled();
    await act(async () => {
      fireEvent.click(catalogSwitch());
    });

    expect(updateUserPref).not.toHaveBeenCalled();
    expect(dispatch).not.toHaveBeenCalled();
  });

  it('keeps the switch disabled and ignores toggles until the saved preference has loaded', async () => {
    useGetUserPrefQuery.mockReturnValue({ data: undefined, isLoading: true, isFetching: true });

    const { rerender } = render(<Extensions />);
    expect(catalogSwitch()).toBeDisabled();
    await act(async () => {
      fireEvent.click(catalogSwitch());
    });
    expect(updateUserPref).not.toHaveBeenCalled();
    expect(dispatch).not.toHaveBeenCalled();

    useGetUserPrefQuery.mockReturnValue({
      data: { usersExtensionPreferences: { catalogContent: false } },
      isLoading: false,
      isFetching: false,
    });
    rerender(<Extensions />);
    expect(catalogSwitch()).toBeEnabled();
    expect(catalogSwitch()).not.toBeChecked();
  });
});
