import React from 'react';
import { existsSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';

/**
 * Icon fallback for installable extension cards (meshery/meshery#24735).
 *
 * The fallback used to be /static/img/extensions/default-extension.svg, an
 * asset that never existed, so a card without an icon rendered a broken image.
 * A custom icon that failed to load had no fallback at all.
 */

vi.mock('@/rtk-query/user', () => ({
  useGetProviderCapabilitiesQuery: () => ({ data: undefined }),
  useGetSystemVersionQuery: () => ({ data: undefined }),
  useInstallProviderExtensionMutation: () => [vi.fn(), { isLoading: false }],
  useRemoveProviderExtensionMutation: () => [vi.fn(), { isLoading: false }],
}));

vi.mock('@/utils/hooks', () => ({ useNotification: () => ({ notify: vi.fn() }) }));

// A remote provider renders the Open button instead of the permission-gated
// Install button, which keeps this suite independent of CASL wiring.
vi.mock('@/utils/provider', () => ({ isLocalProvider: () => false }));

import { InstallableExtension } from './installableExtensions';
import { DEFAULT_EXTENSION_ICON } from './ResponsiveImage';

const renderIcon = (extension: React.ComponentProps<typeof InstallableExtension>['extension']) => {
  render(<InstallableExtension extension={extension} />);
  return screen.getByTestId('installable-extension-icon') as HTMLImageElement;
};

describe('InstallableExtension icon', () => {
  it('points the default icon at an asset that exists', () => {
    // Resolve from this file, not the working directory: ui/components/extensions -> ui/public.
    // Not `new URL('...', import.meta.url)`: Vite rewrites that form into an asset import, so
    // under Vitest it yields an inline data: URL instead of a file path.
    const testDir = dirname(fileURLToPath(import.meta.url));
    expect(existsSync(resolve(testDir, '../../public', `.${DEFAULT_EXTENSION_ICON}`))).toBe(true);
  });

  it('renders the extension icon when one is provided', () => {
    const icon = renderIcon({ title: 'Custom', icon: '/static/img/custom.svg' });
    expect(icon.getAttribute('src')).toBe('/static/img/custom.svg');
    expect(icon).toHaveAttribute('alt', 'Custom icon');
  });

  it('falls back to metadata.icon when the top-level icon is absent', () => {
    const icon = renderIcon({ title: 'Meta', metadata: { icon: '/static/img/meta.svg' } });
    expect(icon.getAttribute('src')).toBe('/static/img/meta.svg');
  });

  it('renders the default icon when the extension provides none', () => {
    const icon = renderIcon({ title: 'No Icon' });
    expect(icon.getAttribute('src')).toBe(DEFAULT_EXTENSION_ICON);
    expect(icon).toHaveAttribute('alt', 'No Icon icon');
  });

  it('switches to the default icon when the custom icon fails to load', () => {
    const icon = renderIcon({ title: 'Broken', icon: '/static/img/missing.svg' });
    fireEvent.error(icon);
    expect(icon.getAttribute('src')).toBe(DEFAULT_EXTENSION_ICON);
  });

  it('stops changing src when the default icon itself fails, so onError cannot loop', () => {
    const icon = renderIcon({ title: 'Broken', icon: '/static/img/missing.svg' });
    const observer = new MutationObserver(() => {});
    observer.observe(icon, { attributeFilter: ['src'] });

    fireEvent.error(icon);
    expect(observer.takeRecords()).toHaveLength(1);

    fireEvent.error(icon);
    fireEvent.error(icon);
    expect(observer.takeRecords()).toHaveLength(0);
    expect(icon.getAttribute('src')).toBe(DEFAULT_EXTENSION_ICON);
    observer.disconnect();
  });

  it('gives a new icon source a fresh attempt after an earlier one failed', () => {
    const { rerender } = render(
      <InstallableExtension extension={{ title: 'Swap', icon: '/static/img/first.svg' }} />,
    );
    const icon = screen.getByTestId('installable-extension-icon');

    fireEvent.error(icon);
    expect(icon.getAttribute('src')).toBe(DEFAULT_EXTENSION_ICON);

    rerender(
      <InstallableExtension extension={{ title: 'Swap', icon: '/static/img/second.svg' }} />,
    );
    expect(icon.getAttribute('src')).toBe('/static/img/second.svg');

    fireEvent.error(icon);
    expect(icon.getAttribute('src')).toBe(DEFAULT_EXTENSION_ICON);
  });

  it('keeps the rest of the card rendering', () => {
    renderIcon({ title: 'Card', description: 'Does things', metadata: { link: true } });
    expect(screen.getByTestId('installable-extension-title')).toHaveTextContent('Card');
    expect(screen.getByText('Does things')).toBeInTheDocument();
    expect(screen.getByTestId('open-extension-btn')).toBeInTheDocument();
  });
});
