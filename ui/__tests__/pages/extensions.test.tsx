import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';

/**
 * Meshery Cloud card on the Extensions page (meshery/meshery#24735).
 *
 * The card's Learn More button pointed at
 * https://meshery.io/extensions/layer5-cloud, which returns 404. These tests
 * pin the live destination and keep the dead one from coming back.
 */

vi.mock('@/rtk-query/user', () => ({
  useGetUserPrefQuery: () => ({ data: undefined, isLoading: false }),
  useUpdateUserPrefMutation: () => [vi.fn()],
}));

vi.mock('@/components/extensions', () => ({
  Adapters: () => null,
  VisualDesignerExtension: () => null,
  ResponsiveImage: () => null,
}));

vi.mock('@/components/general/error-404', () => ({ default: () => null }));

vi.mock('@/utils/hooks', () => ({
  useNotification: () => ({ notify: vi.fn() }),
  usePageTitle: vi.fn(),
}));

vi.mock('react-redux', () => ({ useDispatch: () => vi.fn() }));

vi.mock('@/store/slices/mesheryUi', () => ({ toggleCatalogContent: vi.fn() }));

import { WrappedCloudExtension } from '../../pages/extensions';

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
