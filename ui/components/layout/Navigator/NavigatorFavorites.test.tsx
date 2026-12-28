import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import NavigatorFavorites, { type NavigatorItem } from './NavigatorFavorites';
import PinToggleButton from './PinToggleButton';

vi.mock('next/link', () => ({
  default: ({ href, children, onClick, ...props }: any) => (
    <a href={href} onClick={onClick} {...props}>
      {children}
    </a>
  ),
}));

vi.mock('@sistent/sistent', () => ({
  styled: (Base: any) => () => Base,
  CustomTooltip: ({ children }: any) => <>{children}</>,
  IconButton: React.forwardRef<HTMLButtonElement, any>(
    ({ children, pinned: _pinned, ...props }, ref) => (
      <button ref={ref} type="button" {...props}>
        {children}
      </button>
    ),
  ),
  PinIcon: (props: any) => <svg data-testid="pin-icon" {...props} />,
  OutlinedPinIcon: (props: any) => <svg data-testid="outlined-pin-icon" {...props} />,
  ListItemIcon: ({ children }: any) => <div>{children}</div>,
  Zoom: ({ children }: any) => <>{children}</>,
  useTheme: () => ({
    palette: {
      icon: { brand: '#00b39f' },
      background: { constant: { white: '#fff' } },
      common: { white: '#fff' },
    },
  }),
}));

vi.mock('../../general/style', () => ({
  MainListIcon: ({ children }: any) => <span>{children}</span>,
  NavigatorLink: ({ children, ...props }: any) => <div {...props}>{children}</div>,
  SecondaryDivider: () => <hr data-testid="secondary-divider" />,
  SideBarListItem: ({
    children,
    component: Component,
    href,
    permissionKey,
    permissionAction,
    isActive,
    ...props
  }: any) => {
    const wrapper = (
      <div
        data-permission-key={permissionKey}
        data-permission-action={permissionAction}
        data-active={String(Boolean(isActive))}
        {...props}
      >
        {children}
      </div>
    );
    return Component ? <Component href={href}>{wrapper}</Component> : wrapper;
  },
  SideBarText: ({ children }: any) => <span>{children}</span>,
}));

const MockIcon = (props: any) => <svg {...props} />;

const sampleItems: NavigatorItem[] = [
  {
    id: 'CATALOG',
    title: 'Catalog',
    href: '/configuration/catalog',
    icon: <MockIcon data-testid="catalog-icon" />,
    show: true,
    permissionKey: 'VIEW_CATALOG',
  },
  {
    id: 'DASHBOARD',
    title: 'Dashboard',
    href: '/',
    icon: <MockIcon data-testid="dash-icon" />,
    hovericon: <MockIcon data-testid="dash-hover-icon" />,
    show: true,
  },
];

describe('NavigatorFavorites & PinToggleButton', () => {
  it('renders expanded and collapsed empty states based on isDrawerCollapsed', () => {
    const { rerender } = render(
      <NavigatorFavorites
        resolvedPinnedItems={[]}
        isDrawerCollapsed={false}
        hoveredId={null}
        setHoveredId={vi.fn()}
        currentPath="/"
        onTogglePin={vi.fn()}
      />,
    );

    expect(screen.getByTestId('favorites-section')).toBeInTheDocument();
    expect(screen.getByTestId('favorites-header')).toHaveTextContent('Favorites');
    expect(screen.getByTestId('favorites-empty-state')).toHaveTextContent('No pinned favorites');

    rerender(
      <NavigatorFavorites
        resolvedPinnedItems={[]}
        isDrawerCollapsed={true}
        hoveredId={null}
        setHoveredId={vi.fn()}
        currentPath="/"
        onTogglePin={vi.fn()}
      />,
    );

    expect(screen.queryByTestId('favorites-header')).not.toBeInTheDocument();
    expect(screen.getByTestId('favorites-empty-state-collapsed')).toBeInTheDocument();
    expect(
      screen
        .getByTestId('favorites-empty-state-collapsed')
        .querySelector('[data-testid="outlined-pin-icon"]'),
    ).toBeInTheDocument();
  });

  it('renders pinned items in order with distinct row IDs, active/permission metadata, and unpin triggers', () => {
    const onTogglePin = vi.fn();
    render(
      <NavigatorFavorites
        resolvedPinnedItems={sampleItems}
        isDrawerCollapsed={false}
        hoveredId={null}
        setHoveredId={vi.fn()}
        currentPath="/"
        onTogglePin={onTogglePin}
      />,
    );

    const rows = screen.getAllByTestId(/^favorites-row-/);
    expect(rows.map((r) => r.getAttribute('data-testid'))).toEqual([
      'favorites-row-CATALOG',
      'favorites-row-DASHBOARD',
    ]);
    expect(screen.getByTestId('favorite-CATALOG').closest('a')).toHaveAttribute(
      'href',
      '/configuration/catalog',
    );
    expect(screen.getByTestId('favorite-CATALOG').closest('[data-permission-key]')).toHaveAttribute(
      'data-permission-key',
      'VIEW_CATALOG',
    );
    expect(
      screen.getByTestId('favorite-CATALOG').closest('[data-permission-action]'),
    ).toHaveAttribute('data-permission-action', 'showShield');
    expect(screen.getByTestId('dash-icon')).toHaveAttribute('fill', '#00b39f');
    expect(screen.getByTestId('catalog-icon')).toHaveAttribute('fill', '#fff');

    const unpinCatalog = screen.getByTestId('unpin-button-CATALOG');
    expect(unpinCatalog).toHaveAttribute('aria-pressed', 'true');
    expect(unpinCatalog).toHaveAttribute('aria-label', 'Unpin Catalog from Favorites');
    fireEvent.click(unpinCatalog);
    expect(onTogglePin).toHaveBeenCalledWith('CATALOG');
  });

  it('hides unpin controls and updates hoveredId hover icons when collapsed', () => {
    const setHoveredId = vi.fn();
    const { rerender } = render(
      <NavigatorFavorites
        resolvedPinnedItems={[sampleItems[1]]}
        isDrawerCollapsed={true}
        hoveredId={null}
        setHoveredId={setHoveredId}
        currentPath="/other"
        onTogglePin={vi.fn()}
      />,
    );

    expect(screen.queryByTestId('unpin-button-DASHBOARD')).not.toBeInTheDocument();
    const listItem = screen.getByTestId('favorite-DASHBOARD').closest('[data-active]')!;
    fireEvent.mouseOver(listItem);
    expect(setHoveredId).toHaveBeenCalledWith('fav-DASHBOARD');
    fireEvent.mouseLeave(listItem);
    expect(setHoveredId).toHaveBeenCalledWith(null);

    rerender(
      <NavigatorFavorites
        resolvedPinnedItems={[sampleItems[1]]}
        isDrawerCollapsed={true}
        hoveredId="fav-DASHBOARD"
        setHoveredId={setHoveredId}
        currentPath="/other"
        onTogglePin={vi.fn()}
      />,
    );
    expect(screen.getByTestId('dash-hover-icon')).toBeInTheDocument();
  });

  it('exposes accessible PinToggleButton state and toggles on click, Enter, and Space without link propagation', async () => {
    const user = userEvent.setup();
    const onToggle = vi.fn();
    const onParentClick = vi.fn();

    render(
      <a href="#parent" onClick={onParentClick}>
        <PinToggleButton id="DASHBOARD" title="Dashboard" pinned={false} onToggle={onToggle} />
      </a>,
    );

    const button = screen.getByRole('button', { name: 'Pin Dashboard to Favorites' });
    expect(button).toHaveAttribute('aria-pressed', 'false');
    expect(button).toHaveAttribute('data-pin-toggle', 'true');
    expect(button.querySelector('[data-testid="outlined-pin-icon"]')).toBeInTheDocument();

    await user.click(button);
    await user.tab();
    button.focus();
    await user.keyboard('{Enter}');
    await user.keyboard('{ }');

    expect(onToggle).toHaveBeenCalledTimes(3);
    expect(onToggle).toHaveBeenCalledWith('DASHBOARD');
    expect(onParentClick).not.toHaveBeenCalled();
  });
});
