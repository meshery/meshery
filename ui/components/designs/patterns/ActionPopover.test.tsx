import React from 'react';
import { render, screen, fireEvent } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';

vi.mock('@sistent/sistent', async () => {
  const { default: Box } = await import('@mui/material/Box');
  const actual = await vi.importActual<typeof import('@sistent/sistent')>('@sistent/sistent');
  return {
    PermissionProvider: actual.PermissionProvider,
    SistentThemeProvider: actual.SistentThemeProvider,
    ClickAwayListener: ({ children, onClickAway }: any) => (
      <div>
        {children}
        <button type="button" data-testid="click-away" onClick={() => onClickAway?.({})}>
          away
        </button>
      </div>
    ),
    IconButton: ({ children, onClick, ...rest }: any) => (
      <button type="button" onClick={onClick} {...rest}>
        {children}
      </button>
    ),
    MenuItem: ({ children, onClick, disabled, sx, permissionKey }: any) =>
      permissionKey ? (
        <actual.MenuItem
          onClick={onClick}
          disabled={disabled}
          sx={sx}
          permissionKey={permissionKey}
        >
          {children}
        </actual.MenuItem>
      ) : (
        <li>
          <Box component="button" type="button" onClick={onClick} disabled={disabled} sx={sx}>
            {children}
          </Box>
        </li>
      ),
    MenuList: ({ children }: any) => <actual.MenuList>{children}</actual.MenuList>,
    MoreVertIcon: () => <svg data-testid="more-vert" />,
    Paper: ({ children, sx }: any) => (
      <Box data-testid="paper" sx={sx}>
        {children}
      </Box>
    ),
    Popper: ({ children, open }: any) => (open ? <div data-testid="popper">{children}</div> : null),
    Tooltip: ({ children }: any) => <>{children}</>,
  };
});

import ActionPopover from './ActionPopover';
import { PermissionProvider, SistentThemeProvider } from '@sistent/sistent';

describe('ActionPopover', () => {
  it('renders the trigger button by default and keeps the popper closed', () => {
    render(<ActionPopover actions={[]} />);
    expect(screen.getByRole('button', { name: 'Open actions menu' })).toBeInTheDocument();
    expect(screen.queryByTestId('popper')).not.toBeInTheDocument();
  });

  it('opens the popper on trigger click and renders the supplied actions', () => {
    const onClick = vi.fn();
    render(<ActionPopover actions={[{ label: 'Delete', icon: <svg />, onClick }]} />);

    fireEvent.click(screen.getByRole('button', { name: 'Open actions menu' }));
    expect(screen.getByTestId('popper')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Delete' })).toBeInTheDocument();
  });

  it('invokes the action callback and closes the popper after selection', () => {
    const onClick = vi.fn();
    render(<ActionPopover actions={[{ label: 'Edit', icon: <svg />, onClick }]} />);

    fireEvent.click(screen.getByRole('button', { name: 'Open actions menu' }));
    fireEvent.click(screen.getByRole('button', { name: 'Edit' }));

    expect(onClick).toHaveBeenCalledTimes(1);
    expect(screen.queryByTestId('popper')).not.toBeInTheDocument();
  });

  it('respects disabled actions', () => {
    const onClick = vi.fn();
    render(<ActionPopover actions={[{ label: 'Edit', icon: <svg />, onClick, disabled: true }]} />);

    fireEvent.click(screen.getByRole('button', { name: 'Open actions menu' }));
    const button = screen.getByRole('button', { name: 'Edit' });
    expect(button).toBeDisabled();
  });

  it('closes the popper on click-away', () => {
    render(<ActionPopover actions={[{ label: 'Edit', icon: <svg />, onClick: vi.fn() }]} />);
    fireEvent.click(screen.getByRole('button', { name: 'Open actions menu' }));
    expect(screen.getByTestId('popper')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('click-away'));
    expect(screen.queryByTestId('popper')).not.toBeInTheDocument();
  });

  it('reserves shield clearance on the rendered action popover', () => {
    render(<ActionPopover actions={[{ label: 'Deploy', icon: <svg />, onClick: vi.fn() }]} />);
    fireEvent.click(screen.getByRole('button', { name: 'Open actions menu' }));
    expect(screen.getByTestId('paper')).toHaveStyle({ minWidth: '160px' });
    expect(screen.getByRole('button', { name: 'Deploy' })).toHaveStyle({
      minWidth: '160px',
      paddingRight: '36px',
    });
  });
  it('reserves the label gutter beside the real shield for a denied popover action', () => {
    const permissionKey = { id: 'deploy', function: 'design' };
    const can = vi.fn(() => false);
    render(
      <SistentThemeProvider>
        <PermissionProvider userHasPermission={can}>
          <ActionPopover
            actions={[
              { label: 'Restricted Deploy', icon: <svg />, onClick: vi.fn(), permissionKey },
            ]}
          />
        </PermissionProvider>
      </SistentThemeProvider>,
    );
    fireEvent.click(screen.getByRole('button', { name: 'Open actions menu' }));
    const item = screen.getByRole('menuitem', { name: 'Restricted Deploy' });
    const shield = screen.getByTestId('SecurityIcon');
    expect(can).toHaveBeenCalledWith(permissionKey);
    expect(item).toHaveAttribute('aria-disabled', 'true');
    expect(item).toHaveStyle({ minWidth: '160px', paddingRight: '36px' });
    expect(shield.parentElement).toHaveStyle({ position: 'absolute', right: '8px' });
    expect(shield.parentElement?.parentElement).toContainElement(item);
    expect(shield.parentElement?.parentElement).toHaveStyle({ position: 'relative' });
  });
});
