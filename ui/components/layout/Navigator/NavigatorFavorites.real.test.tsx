// Renders PinToggleButton and NavigatorFavorites with the real @sistent/sistent
// components (CustomTooltip, IconButton, PinIcon, OutlinedPinIcon, styled,
// ListItemButton, SistentThemeProvider) and real ../../general/style wrappers.
// The mocked unit suites stub Sistent and Emotion styles away, so this suite
// verifies actual Sistent integration, pin glyph rendering, tooltip wrapping,
// keyboard/navigation isolation and observable pin-state transitions.
import React, { useState } from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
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

const TestHoverIcon = (props: React.SVGProps<SVGSVGElement>) => (
  <svg data-testid="nav-item-hover-icon" viewBox="0 0 24 24" {...props}>
    <rect x="4" y="4" width="16" height="16" />
  </svg>
);

const dashboardItem: NavigatorItem = {
  id: 'DASHBOARD',
  title: 'Dashboard',
  href: '/',
  icon: <TestNavIcon />,
  hovericon: <TestHoverIcon />,
  show: true,
};

const catalogItem: NavigatorItem = {
  id: 'CATALOG',
  title: 'Catalog',
  href: '/configuration/catalog',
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
    const unpinnedIcon = unpinnedButton.querySelector('svg');
    expect(unpinnedIcon).toBeInTheDocument();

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
    const pinnedIcon = pinnedButton.querySelector('svg');
    expect(pinnedIcon).toBeInTheDocument();
    expect(pinnedIcon).not.toBe(unpinnedIcon);

    // Space unpins the item and swaps PinIcon -> OutlinedPinIcon.
    await user.keyboard('{ }');
    const resetButton = screen.getByRole('button', { name: 'Pin Dashboard to Favorites' });
    expect(resetButton).toHaveAttribute('aria-pressed', 'false');
    expect(resetButton.querySelector('svg')).toBeInTheDocument();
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
    expect(empty.querySelector('svg')).toBeInTheDocument();

    await user.hover(empty);
    expect(await screen.findByRole('tooltip')).toHaveTextContent('No pinned favorites');
  });

  it('unpins with real CustomTooltip/IconButton via keyboard without navigating', async () => {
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

    expect(adapterRow).toHaveAttribute('data-nav-row-wrapper');
    expect(unpinButton).toHaveAttribute('data-pin-toggle', 'true');
    expect(unpinButton).toHaveAttribute('aria-pressed', 'true');
    expect(unpinButton.querySelector('svg')).toBeInTheDocument();

    // Tabbing from the favorite link lands on the sibling unpin button; clicking/Enter/Space never triggers link navigation.
    const adapterLink = screen.getByTestId('favorite-SERVICE_MESH').closest('a')!;
    expect(adapterLink).toHaveAttribute('href', '/management/adapter');
    expect(adapterLink).toHaveAttribute('aria-label', 'Adapters');
    expect(adapterLink.contains(unpinButton)).toBe(false);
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

  it('gives collapsed favorites an accessible link name, single tooltip on focus/hover, and hover icon swap', async () => {
    const user = userEvent.setup();

    const StatefulCollapsedFavorites = () => {
      const [hoveredId, setHoveredId] = useState<string | null>(null);
      return (
        <NavigatorFavorites
          resolvedPinnedItems={[dashboardItem]}
          isDrawerCollapsed={true}
          hoveredId={hoveredId}
          setHoveredId={setHoveredId}
          currentPath="/other"
          onTogglePin={vi.fn()}
        />
      );
    };

    renderWithTheme(<StatefulCollapsedFavorites />);

    const link = screen.getByRole('link', { name: 'Dashboard' });
    expect(link).toHaveAttribute('aria-label', 'Dashboard');
    expect(screen.queryByTestId('unpin-button-DASHBOARD')).not.toBeInTheDocument();

    // Hover attaches a single tooltip to the focusable link and swaps to hovericon.
    await user.hover(link);
    await waitFor(() => expect(screen.getAllByRole('tooltip')).toHaveLength(1));
    expect(screen.getByRole('tooltip')).toHaveTextContent('Dashboard');
    expect(screen.getByTestId('nav-item-hover-icon')).toBeInTheDocument();

    // Leaving restores the default icon and closes the tooltip.
    await user.unhover(link);
    await waitFor(() => expect(screen.queryByRole('tooltip')).not.toBeInTheDocument());
    expect(screen.getByTestId('nav-item-icon')).toBeInTheDocument();

    // Keyboard focus lands directly on the collapsed link with its accessible name intact.
    // Note: jsdom does not implement `:focus-visible`, so MUI v9 Tooltip's focus-open
    // popup check (`element.matches(':focus-visible')`) requires a real browser.
    await user.tab();
    expect(link).toHaveFocus();
    expect(link).toHaveAccessibleName('Dashboard');
  });

  it('restores focus to next then previous unpin button, notifies on final removal, and never steals focus', async () => {
    const user = userEvent.setup();
    const onLastRemoved = vi.fn();

    const StatefulFavorites = () => {
      const [items, setItems] = useState([dashboardItem, catalogItem, adaptersItem]);
      return (
        <div>
          <button type="button">Outside control</button>
          <NavigatorFavorites
            resolvedPinnedItems={items}
            isDrawerCollapsed={false}
            hoveredId={null}
            setHoveredId={vi.fn()}
            currentPath="/"
            onTogglePin={(id) => setItems((prev) => prev.filter((item) => item.id !== id))}
            onRestoreFocusAfterLastRemoved={onLastRemoved}
          />
        </div>
      );
    };

    renderWithTheme(<StatefulFavorites />);

    // Removing the middle favorite restores focus to the next favorite's unpin button.
    const catalogUnpin = screen.getByTestId('unpin-button-CATALOG');
    catalogUnpin.focus();
    await user.keyboard('{Enter}');
    await waitFor(() => expect(screen.getByTestId('unpin-button-SERVICE_MESH')).toHaveFocus());

    // Removing the trailing favorite restores focus to the previous favorite's unpin button.
    await user.keyboard('{Enter}');
    await waitFor(() => expect(screen.getByTestId('unpin-button-DASHBOARD')).toHaveFocus());

    // Removing the final favorite while its row owns focus invokes the fallback callback.
    await user.keyboard('{Enter}');
    await waitFor(() => expect(onLastRemoved).toHaveBeenCalledWith('DASHBOARD'));

    // Removing a favorite while another control owns focus does not steal focus.
    const NonOwnerRemoval = () => {
      const [items, setItems] = useState([dashboardItem, catalogItem]);
      return (
        <div>
          <button type="button">Other control</button>
          <NavigatorFavorites
            resolvedPinnedItems={items}
            isDrawerCollapsed={false}
            hoveredId={null}
            setHoveredId={vi.fn()}
            currentPath="/"
            onTogglePin={(id) => setItems((prev) => prev.filter((item) => item.id !== id))}
            onRestoreFocusAfterLastRemoved={onLastRemoved}
          />
        </div>
      );
    };

    onLastRemoved.mockClear();
    renderWithTheme(<NonOwnerRemoval />);
    const otherButton = screen.getByRole('button', { name: 'Other control' });
    otherButton.focus();
    fireEvent.click(screen.getByTestId('unpin-button-DASHBOARD'));
    await waitFor(() => expect(screen.queryByTestId('favorite-DASHBOARD')).not.toBeInTheDocument());
    expect(otherButton).toHaveFocus();
    expect(onLastRemoved).not.toHaveBeenCalled();
  });
});
