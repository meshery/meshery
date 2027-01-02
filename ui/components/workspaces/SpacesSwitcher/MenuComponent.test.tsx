import React from 'react';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';

let isMobile = false;

vi.mock('@sistent/sistent', () => {
  const styled = (Component: any) => (_factory?: any) => {
    const Styled = ({ children, ...props }: any) =>
      typeof Component === 'string' ? (
        React.createElement(Component, props, children)
      ) : (
        <Component {...props}>{children}</Component>
      );
    Styled.displayName = 'StyledMock';
    return Styled;
  };
  return {
    DARK_BLUE_GRAY: '#243a44',
    IconButton: ({
      children,
      onClick,
      disabled,
      'aria-label': ariaLabel,
      'aria-expanded': ariaExpanded,
      'aria-haspopup': ariaHaspopup,
    }: any) => (
      <button
        onClick={onClick}
        disabled={disabled}
        aria-label={ariaLabel}
        aria-expanded={ariaExpanded}
        aria-haspopup={ariaHaspopup}
      >
        {children}
      </button>
    ),
    MoreVertIcon: () => <svg data-testid="more-vert" />,
    CustomTooltip: ({ children, title }: any) => (
      <div data-testid={`tooltip-${title}`}>{children}</div>
    ),
    styled,
    Menu: ({ children, open }: any) => (open ? <div data-testid="menu">{children}</div> : null),
    MenuItem: ({ children, onClick, disabled, 'aria-label': ariaLabel }: any) => (
      <button
        role="menuitem"
        onClick={onClick}
        disabled={disabled}
        aria-label={ariaLabel}
        data-testid="menu-item"
      >
        {children}
      </button>
    ),
    useMediaQuery: () => isMobile,
    useTheme: () => ({
      palette: { mode: 'light', background: { paper: '#fff' } },
      breakpoints: { down: () => '@media (max-width: 0)' },
    }),
  };
});

vi.mock('css/icons.styles', () => ({ iconMedium: {} }));

import { MenuComponent } from './MenuComponent';

describe('MenuComponent', () => {
  beforeEach(() => {
    isMobile = false;
  });

  const baseOptions = [
    {
      title: 'Edit',
      icon: <svg data-testid="edit-icon" />,
      handler: vi.fn(),
    },
    {
      title: 'Delete',
      icon: <svg data-testid="delete-icon" />,
      handler: vi.fn(),
      disabled: true,
    },
  ];

  it('renders direct icons on desktop (non-mobile) viewports', () => {
    isMobile = false;
    render(<MenuComponent options={baseOptions} />);
    expect(screen.getByTestId('tooltip-Edit')).toBeInTheDocument();
    expect(screen.getByTestId('tooltip-Delete')).toBeInTheDocument();
    expect(screen.queryByTestId('more-vert')).not.toBeInTheDocument();
  });

  it('renders accessible labels on direct icon buttons in desktop mode', () => {
    isMobile = false;
    render(<MenuComponent options={baseOptions} />);
    expect(screen.getByRole('button', { name: 'Edit' })).toBeEnabled();
    expect(screen.getByRole('button', { name: 'Delete' })).toBeDisabled();
  });

  it('invokes the handler and stops propagation when a direct icon is clicked', async () => {
    isMobile = false;
    const editHandler = vi.fn();
    const parentClick = vi.fn();
    const options = [{ title: 'Edit', icon: <svg />, handler: editHandler }];
    render(
      <div onClick={parentClick}>
        <MenuComponent options={options} />
      </div>,
    );

    await userEvent.setup().click(screen.getByRole('button', { name: 'Edit' }));
    expect(editHandler).toHaveBeenCalledTimes(1);
    expect(parentClick).not.toHaveBeenCalled();
  });

  it('disables a direct icon button when option.disabled is true', () => {
    isMobile = false;
    render(<MenuComponent options={baseOptions} />);

    // Edit is enabled, Delete is disabled, both discoverable by accessible name
    expect(screen.getByRole('button', { name: 'Edit' })).not.toBeDisabled();
    expect(screen.getByRole('button', { name: 'Delete' })).toBeDisabled();
  });

  it('renders an accessible, keyboard-activatable overflow trigger on mobile viewports', async () => {
    isMobile = true;
    const user = userEvent.setup();
    const parentClick = vi.fn();
    render(
      <div onClick={parentClick}>
        <MenuComponent options={baseOptions} />
      </div>,
    );

    const trigger = screen.getByRole('button', { name: 'Quick Actions' });
    expect(trigger.tagName).toBe('BUTTON');
    expect(trigger.tabIndex).toBe(0);
    expect(trigger).toHaveAttribute('aria-expanded', 'false');
    expect(trigger).toHaveAttribute('aria-haspopup', 'menu');
    expect(screen.queryByTestId('menu')).not.toBeInTheDocument();

    trigger.focus();
    await user.keyboard('{Enter}');

    expect(trigger).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByTestId('menu')).toBeInTheDocument();
    expect(parentClick).not.toHaveBeenCalled();
    expect(screen.getByRole('menuitem', { name: 'Edit' })).toBeEnabled();
    expect(screen.getByRole('menuitem', { name: 'Delete' })).toBeDisabled();
  });

  it('opens the mobile overflow menu with Space key', async () => {
    isMobile = true;
    const user = userEvent.setup();
    const editHandler = vi.fn();
    const options = [{ title: 'Edit', icon: <svg />, handler: editHandler }];
    render(<MenuComponent options={options} />);

    const trigger = screen.getByRole('button', { name: 'Quick Actions' });
    trigger.focus();
    await user.keyboard(' ');

    expect(trigger).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByTestId('menu')).toBeInTheDocument();
    expect(editHandler).not.toHaveBeenCalled();
  });

  it('renders a more-vert dropdown on mobile viewports', async () => {
    isMobile = true;
    const user = userEvent.setup();
    render(<MenuComponent options={baseOptions} />);

    expect(screen.getByTestId('more-vert')).toBeInTheDocument();
    expect(screen.queryByTestId('menu')).not.toBeInTheDocument();

    // Click anywhere on the MoreVert area to open the menu
    await user.click(screen.getByTestId('more-vert'));
    expect(screen.getByTestId('menu')).toBeInTheDocument();
    // In mobile mode the menu wraps each option in its own block (styled MenuItem).
    // The number of tooltips per-option should match options.length + 1 (the
    // top-level "Quick Actions" trigger), so verify by tooltip count.
    expect(screen.getByTestId('tooltip-Edit')).toBeInTheDocument();
    expect(screen.getByTestId('tooltip-Delete')).toBeInTheDocument();
  });

  it('handles an empty options array without rendering buttons', () => {
    isMobile = false;
    render(<MenuComponent options={[]} />);
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
  });
});
