// Renders PinToggleButton and NavigatorFavorites with the real @sistent/sistent
// components (CustomTooltip, IconButton, PinIcon, OutlinedPinIcon, styled,
// ListItemButton, SistentThemeProvider) and real ../../general/style wrappers.
// The mocked unit suites stub Sistent and Emotion styles away, so this suite
// verifies actual Sistent integration, pin glyph rendering, tooltip wrapping,
// direct-child DOM structure, and keyboard/navigation isolation.
import React, { useState } from 'react';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { SistentThemeProvider } from '@sistent/sistent';
import { describe, expect, it, vi } from 'vitest';
import NavigatorFavorites, { type NavigatorItem } from './NavigatorFavorites';
import PinToggleButton from './PinToggleButton';

const linkClickSpy = vi.fn();

vi.mock('next/link', () => ({
  default: React.forwardRef<HTMLAnchorElement, any>(
    ({ href, children, onClick, ...props }, ref) => (
      <a
        ref={ref}
        href={href}
        onClick={(e) => {
          e.preventDefault();
          linkClickSpy(href);
          onClick?.(e);
        }}
        {...props}
      >
        {children}
      </a>
    ),
  ),
}));

const TestNavIcon = (props: React.SVGProps<SVGSVGElement>) => (
  <svg data-testid="nav-item-icon" viewBox="0 0 24 24" {...props}>
    <circle cx="12" cy="12" r="8" />
  </svg>
);

const dashboardItem: NavigatorItem = {
  id: 'DASHBOARD',
  title: 'Dashboard',
  href: '/',
  icon: <TestNavIcon />,
  show: true,
};

const adaptersItem: NavigatorItem = {
  id: 'SERVICE_MESH',
  title: 'Adapters',
  href: '/management/adapter',
  icon: <TestNavIcon />,
  show: true,
};

// Canonical path prefixes from @sistent/sistent v0.25.2 PinIcon / OutlinedPinIcon.
const FILLED_PIN_PATH_PREFIX = 'M16 9V4h1';
const OUTLINED_PIN_PATH_PREFIX = 'M14 4v5c0 1.12';

const renderWithTheme = (ui: React.ReactElement) =>
  render(<SistentThemeProvider initialMode="dark">{ui}</SistentThemeProvider>);

describe('NavigatorFavorites & PinToggleButton (real Sistent)', () => {
  it('renders real OutlinedPinIcon when unpinned, swaps to real PinIcon when pinned, and preserves tooltip + aria semantics', async () => {
    const user = userEvent.setup();

    const StatefulPin = () => {
      const [pinned, setPinned] = useState(false);
      return (
        <div>
          <a href="#before">Before</a>
          <PinToggleButton
            id="DASHBOARD"
            title="Dashboard"
            pinned={pinned}
            onToggle={() => setPinned((prev) => !prev)}
          />
        </div>
      );
    };

    renderWithTheme(<StatefulPin />);

    const unpinnedButton = screen.getByRole('button', { name: 'Pin Dashboard to Favorites' });
    expect(unpinnedButton).toHaveAttribute('aria-pressed', 'false');
    expect(unpinnedButton.querySelector('path')?.getAttribute('d')).toContain(
      OUTLINED_PIN_PATH_PREFIX,
    );

    // Tab from the preceding focusable element moves directly onto the unpinned button.
    const beforeLink = screen.getByRole('link', { name: 'Before' });
    beforeLink.focus();
    await user.tab();
    expect(unpinnedButton).toHaveFocus();

    // Real Sistent CustomTooltip displays the label without overriding the button name.
    await user.hover(unpinnedButton);
    expect(await screen.findByRole('tooltip')).toHaveTextContent('Pin Dashboard to Favorites');
    expect(screen.getByRole('button', { name: 'Pin Dashboard to Favorites' })).toBeInTheDocument();

    // Enter pins the item and swaps OutlinedPinIcon -> PinIcon.
    await user.keyboard('{Enter}');
    const pinnedButton = screen.getByRole('button', { name: 'Unpin Dashboard from Favorites' });
    expect(pinnedButton).toHaveAttribute('aria-pressed', 'true');
    expect(pinnedButton.querySelector('path')?.getAttribute('d')).toContain(FILLED_PIN_PATH_PREFIX);

    // Space unpins the item and swaps PinIcon -> OutlinedPinIcon.
    await user.keyboard('{ }');
    const resetButton = screen.getByRole('button', { name: 'Pin Dashboard to Favorites' });
    expect(resetButton).toHaveAttribute('aria-pressed', 'false');
    expect(resetButton.querySelector('path')?.getAttribute('d')).toContain(
      OUTLINED_PIN_PATH_PREFIX,
    );
  });

  it('prevents navigation on click, Enter, and Space when nested inside a link', async () => {
    const user = userEvent.setup();
    const onToggle = vi.fn();
    const onLinkClick = vi.fn();

    renderWithTheme(
      <a
        href="#adapter"
        onClick={(e) => {
          e.preventDefault();
          onLinkClick();
        }}
      >
        <PinToggleButton id="SERVICE_MESH" title="Adapters" pinned={false} onToggle={onToggle} />
      </a>,
    );

    const button = screen.getByRole('button', { name: 'Pin Adapters to Favorites' });
    await user.click(button);
    button.focus();
    await user.keyboard('{Enter}');
    await user.keyboard('{ }');

    expect(onToggle).toHaveBeenCalledTimes(3);
    expect(onToggle).toHaveBeenCalledWith('SERVICE_MESH');
    expect(onLinkClick).not.toHaveBeenCalled();
  });

  it('renders real OutlinedPinIcon in collapsed empty state with tooltip', async () => {
    const user = userEvent.setup();

    renderWithTheme(
      <NavigatorFavorites
        resolvedPinnedItems={[]}
        isDrawerCollapsed={true}
        hoveredId={null}
        setHoveredId={vi.fn()}
        currentPath="/"
        onTogglePin={vi.fn()}
      />,
    );

    const empty = screen.getByTestId('favorites-empty-state-collapsed');
    expect(empty.querySelector('path')?.getAttribute('d')).toContain(OUTLINED_PIN_PATH_PREFIX);

    await user.hover(empty);
    expect(await screen.findByRole('tooltip')).toHaveTextContent('No pinned favorites');
  });

  it('keeps real CustomTooltip/IconButton as a direct child of NavRowWrapper and unpins via keyboard without navigating', async () => {
    linkClickSpy.mockClear();
    const user = userEvent.setup();
    const onTogglePin = vi.fn();

    renderWithTheme(
      <NavigatorFavorites
        resolvedPinnedItems={[dashboardItem, adaptersItem]}
        isDrawerCollapsed={false}
        hoveredId={null}
        setHoveredId={vi.fn()}
        currentPath="/"
        onTogglePin={onTogglePin}
      />,
    );

    const adapterRow = screen.getByTestId('favorites-row-SERVICE_MESH');
    const unpinButton = screen.getByTestId('unpin-button-SERVICE_MESH');

    // Direct-child invariant required by '&:hover > [data-pin-toggle]' selector.
    expect(adapterRow).toHaveAttribute('data-nav-row-wrapper');
    expect(unpinButton).toHaveAttribute('data-pin-toggle', 'true');
    expect(unpinButton.parentElement).toBe(adapterRow);
    expect(unpinButton.querySelector('path')?.getAttribute('d')).toContain(FILLED_PIN_PATH_PREFIX);

    // Tabbing from the favorite link lands on the sibling unpin button; clicking/Enter/Space never triggers link navigation.
    const adapterLink = screen.getByTestId('favorite-SERVICE_MESH').closest('a')!;
    expect(adapterLink).toHaveAttribute('href', '/management/adapter');
    adapterLink.focus();
    await user.tab();
    await waitFor(() => expect(unpinButton).toHaveFocus());

    await user.keyboard('{Enter}');
    await user.keyboard('{ }');
    await user.click(unpinButton);

    expect(onTogglePin).toHaveBeenCalledTimes(3);
    expect(onTogglePin).toHaveBeenNthCalledWith(1, 'SERVICE_MESH');
    expect(linkClickSpy).not.toHaveBeenCalled();
  });
});
