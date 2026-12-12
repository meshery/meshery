import React from 'react';
import { render, screen, fireEvent } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';

vi.mock('@sistent/sistent', async () => {
  const { default: Box } = await import('@mui/material/Box');
  const actual = await vi.importActual<typeof import('@sistent/sistent')>('@sistent/sistent');
  return {
    PermissionProvider: actual.PermissionProvider,
    SistentThemeProvider: actual.SistentThemeProvider,
    ArrowDropDownIcon: () => <svg data-testid="dropdown-icon" />,
    Button: ({ children, onClick, permissionKey, permissionAction, ...rest }: any) => (
      <button
        type="button"
        onClick={onClick}
        data-permission-key={
          typeof permissionKey === 'object' ? JSON.stringify(permissionKey) : permissionKey
        }
        data-permission-action={permissionAction}
        {...rest}
      >
        {children}
      </button>
    ),
    ButtonGroup: ({ children, ...rest }: any) => <div {...rest}>{children}</div>,
    ClickAwayListener: ({ children, onClickAway }: any) => (
      <div>
        {children}
        <button
          data-testid="click-away"
          type="button"
          onClick={() => onClickAway?.({ target: null })}
        >
          away
        </button>
      </div>
    ),
    MenuItem: ({ children, onClick, disabled, sx, permissionKey, ...rest }: any) =>
      permissionKey ? (
        <actual.MenuItem
          onClick={onClick}
          disabled={disabled}
          sx={sx}
          permissionKey={permissionKey}
          {...rest}
        >
          {children}
        </actual.MenuItem>
      ) : (
        <li>
          <Box
            component="button"
            type="button"
            onClick={onClick}
            disabled={disabled}
            sx={sx}
            {...rest}
          >
            {children}
          </Box>
        </li>
      ),
    MenuList: ({ children }: any) => <actual.MenuList>{children}</actual.MenuList>,
    Paper: ({ children, sx }: any) => (
      <Box data-testid="paper" sx={sx}>
        {children}
      </Box>
    ),
    Popper: ({ children, open }: any) => (open ? <div data-testid="popper">{children}</div> : null),
  };
});

import ActionButton from './ActionButton';
import { PermissionProvider, SistentThemeProvider } from '@sistent/sistent';

describe('ActionButton', () => {
  it('renders the default Action button', () => {
    render(<ActionButton defaultActionClick={vi.fn()} options={[]} />);
    expect(screen.getByRole('button', { name: 'Action' })).toBeInTheDocument();
  });

  it('invokes the default click handler', () => {
    const handler = vi.fn();
    render(<ActionButton defaultActionClick={handler} options={[]} />);
    fireEvent.click(screen.getByRole('button', { name: 'Action' }));
    expect(handler).toHaveBeenCalled();
  });

  it('toggles the dropdown popper open and lists supplied options', () => {
    const onClick = vi.fn();
    render(
      <ActionButton
        defaultActionClick={vi.fn()}
        options={[{ label: 'Validate', icon: <svg />, onClick }]}
      />,
    );

    fireEvent.click(screen.getByTestId('action-btn-toggle'));
    expect(screen.getByTestId('popper')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Validate' })).toBeInTheDocument();
  });

  it('invokes the chosen option and closes the popper', () => {
    const onClick = vi.fn();
    render(
      <ActionButton
        defaultActionClick={vi.fn()}
        options={[{ label: 'Deploy', icon: <svg />, onClick }]}
      />,
    );

    fireEvent.click(screen.getByTestId('action-btn-toggle'));
    fireEvent.click(screen.getByRole('button', { name: 'Deploy' }));

    expect(onClick).toHaveBeenCalled();
    expect(screen.queryByTestId('popper')).not.toBeInTheDocument();
  });

  it('respects disabled options', () => {
    render(
      <ActionButton
        defaultActionClick={vi.fn()}
        options={[{ label: 'Disabled', icon: <svg />, onClick: vi.fn(), disabled: true }]}
      />,
    );

    fireEvent.click(screen.getByTestId('action-btn-toggle'));
    expect(screen.getByRole('button', { name: 'Disabled' })).toBeDisabled();
  });

  it('forwards permissionKey and permissionAction to the primary Action button', () => {
    const keyObj = { id: 'test_key', function: 'read' };
    render(
      <ActionButton
        defaultActionClick={vi.fn()}
        options={[]}
        permissionKey={keyObj}
        permissionAction="hide"
      />,
    );

    const mainBtn = screen.getByRole('button', { name: 'Action' });
    expect(mainBtn).toHaveAttribute('data-permission-key', JSON.stringify(keyObj));
    expect(mainBtn).toHaveAttribute('data-permission-action', 'hide');
  });

  it('forwards data-testid to the button group and uses option data-testid when provided', () => {
    render(
      <ActionButton
        data-testid="pattern-btn-action-dropdown"
        defaultActionClick={vi.fn()}
        options={[
          {
            label: 'Delete',
            icon: <svg />,
            onClick: vi.fn(),
            'data-testid': 'pattern-btn-action-delete',
          },
          { label: 'Edit', icon: <svg />, onClick: vi.fn() },
        ]}
      />,
    );

    expect(screen.getByTestId('pattern-btn-action-dropdown')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('action-btn-toggle'));
    expect(screen.getByTestId('pattern-btn-action-delete')).toBeInTheDocument();
    expect(screen.getByTestId('action-btn-option-Edit')).toBeInTheDocument();
  });

  // The approved menu-clearance contract reserves 36px beside each label and a 160px surface.
  it('reserves shield clearance on the rendered split-button menu', () => {
    render(
      <ActionButton
        defaultActionClick={vi.fn()}
        options={[{ label: 'Deploy', icon: <svg />, onClick: vi.fn() }]}
      />,
    );
    fireEvent.click(screen.getByTestId('action-btn-toggle'));
    expect(screen.getByTestId('paper')).toHaveStyle({ minWidth: '160px' });
    expect(screen.getByRole('button', { name: 'Deploy' })).toHaveStyle({
      minWidth: '160px',
      paddingRight: '36px',
    });
  });
  it('reserves the label gutter beside the real shield for a denied split-button action', () => {
    const permissionKey = { id: 'deploy', function: 'design' };
    const can = vi.fn(() => false);
    render(
      <SistentThemeProvider>
        <PermissionProvider userHasPermission={can}>
          <ActionButton
            defaultActionClick={vi.fn()}
            options={[
              { label: 'Restricted Deploy', icon: <svg />, onClick: vi.fn(), permissionKey },
            ]}
          />
        </PermissionProvider>
      </SistentThemeProvider>,
    );
    fireEvent.click(screen.getByTestId('action-btn-toggle'));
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
