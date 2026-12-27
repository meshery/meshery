import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { Keys } from '@meshery/schemas/permissions';

/**
 * Meshery Cloud card on the Extensions page (meshery/meshery#24735).
 *
 * The card's Learn More button pointed at
 * https://meshery.io/extensions/layer5-cloud, which returns 404. These tests
 * pin the live destination and keep the dead one from coming back.
 */

const { useHasPermission, useGetUserPrefQuery } = vi.hoisted(() => ({
  useHasPermission: vi.fn(() => true),
  useGetUserPrefQuery: vi.fn(() => ({ data: undefined, isLoading: false })),
}));

vi.mock('next/head', () => ({
  default: ({ children }: { children: React.ReactNode }) => <>{children}</>,
}));

vi.mock('@sistent/sistent', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@sistent/sistent')>()),
  useHasPermission: (...args: unknown[]) => useHasPermission(...args),
}));

vi.mock('@/rtk-query/user', () => ({
  useGetUserPrefQuery: (...args: unknown[]) => useGetUserPrefQuery(...args),
  useUpdateUserPrefMutation: () => [vi.fn()],
}));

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
  useNotification: () => ({ notify: vi.fn() }),
  usePageTitle: vi.fn(),
}));

vi.mock('react-redux', () => ({ useDispatch: () => vi.fn() }));

vi.mock('@/store/slices/mesheryUi', () => ({ toggleCatalogContent: vi.fn() }));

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
