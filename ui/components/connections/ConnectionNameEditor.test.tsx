import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

vi.mock('@sistent/sistent', async () => ({
  Box: ({ children, onClick, onMouseDown }: any) => (
    <div onClick={onClick} onMouseDown={onMouseDown}>
      {children}
    </div>
  ),
  CustomTooltip: ({ children }: any) => <span>{children}</span>,
  IconButton: (await import('react')).forwardRef(
    ({ children, onClick, disabled, 'aria-label': ariaLabel }: any, ref: any) => (
      <button ref={ref} type="button" aria-label={ariaLabel} disabled={disabled} onClick={onClick}>
        {children}
      </button>
    ),
  ),
  TextField: ({ helperText, slotProps, ...props }: any) => (
    <>
      <input
        autoFocus={props.autoFocus}
        aria-label={slotProps?.htmlInput?.['aria-label']}
        value={props.value}
        onChange={props.onChange}
        onFocus={props.onFocus}
        onKeyDown={props.onKeyDown}
        disabled={props.disabled}
      />
      {helperText && <span>{helperText}</span>}
    </>
  ),
  EditIcon: () => <svg />,
  CheckIcon: () => <svg />,
  CloseIcon: () => <svg />,
}));

import { ConnectionNameEditor } from './ConnectionNameEditor';

const renderEditor = ({ canRename = true, onRename = vi.fn().mockResolvedValue(true) } = {}) => {
  const onRowClick = vi.fn();
  render(
    <div onClick={onRowClick}>
      <ConnectionNameEditor
        connectionId="conn-1"
        name="kind-dev"
        canRename={canRename}
        onRename={onRename}
      >
        <span data-testid="connection-chip">kind-dev</span>
      </ConnectionNameEditor>
    </div>,
  );
  return { onRename, onRowClick };
};

const renameButton = () => screen.queryByRole('button', { name: 'Rename connection kind-dev' });
const field = () => screen.getByRole('textbox', { name: 'Connection name' }) as HTMLInputElement;
const type = (value: string) => {
  fireEvent.click(renameButton()!);
  fireEvent.change(field(), { target: { value } });
};

describe('ConnectionNameEditor', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it.each([true, false])(
    'shows the chip, and a rename button only when allowed (%s)',
    (allowed) => {
      renderEditor({ canRename: allowed });

      expect(screen.getByTestId('connection-chip')).toBeTruthy();
      expect(Boolean(renameButton())).toBe(allowed);
    },
  );

  it.each([
    ['Enter', () => fireEvent.keyDown(field(), { key: 'Enter' })],
    ['the check button', () => fireEvent.click(screen.getByRole('button', { name: 'Save name' }))],
  ])('saves the trimmed name with %s and shows the chip again', async (_, submit) => {
    const { onRename } = renderEditor();
    type('  staging cluster ');

    submit();

    await waitFor(() => expect(screen.getByTestId('connection-chip')).toBeTruthy());
    expect(onRename).toHaveBeenCalledWith('conn-1', 'staging cluster');
    expect(document.activeElement).toBe(renameButton());
  });

  it('cancels with Escape or the close button, refocuses the button, and starts from the stored name', () => {
    const { onRename } = renderEditor();
    type('something else');
    fireEvent.keyDown(field(), { key: 'Escape' });
    expect(screen.getByTestId('connection-chip')).toBeTruthy();
    expect(document.activeElement).toBe(renameButton());

    type('another name');
    fireEvent.click(screen.getByRole('button', { name: 'Cancel rename' }));
    expect(document.activeElement).toBe(renameButton());
    fireEvent.click(renameButton()!);
    expect(document.activeElement).toBe(field());
    expect(field().value).toBe('kind-dev');
    expect([field().selectionStart, field().selectionEnd]).toEqual([0, 'kind-dev'.length]);
    expect(onRename).not.toHaveBeenCalled();
  });

  it('blocks a blank name', () => {
    const { onRename } = renderEditor();
    type('   ');
    fireEvent.keyDown(field(), { key: 'Enter' });

    expect(screen.getByText('Name cannot be blank')).toBeTruthy();
    expect((screen.getByRole('button', { name: 'Save name' }) as HTMLButtonElement).disabled).toBe(
      true,
    );
    expect(onRename).not.toHaveBeenCalled();
  });

  it('closes without a request when the name did not change', () => {
    const { onRename } = renderEditor();
    type(' kind-dev ');
    fireEvent.keyDown(field(), { key: 'Enter' });

    expect(screen.getByTestId('connection-chip')).toBeTruthy();
    expect(onRename).not.toHaveBeenCalled();
  });

  it('leaves an Enter that ends an IME composition to the composition', () => {
    const { onRename } = renderEditor();
    type('staging');
    fireEvent.keyDown(field(), { key: 'Enter', isComposing: true });

    expect(field().value).toBe('staging');
    expect(onRename).not.toHaveBeenCalled();
  });

  it.each([
    ['resolves false', () => Promise.resolve(false)],
    ['rejects', () => Promise.reject(new Error('offline'))],
  ])('stays open with the typed name when the save %s', async (_, save) => {
    const onRename = vi.fn(save);
    renderEditor({ onRename });
    type('staging');
    fireEvent.keyDown(field(), { key: 'Enter' });

    await waitFor(() => expect(onRename).toHaveBeenCalled());
    await waitFor(() => expect(field().disabled).toBe(false));
    expect(field().value).toBe('staging');
    expect(screen.queryByTestId('connection-chip')).toBeNull();
  });

  it('keeps clicks inside the editor from reaching the table row', () => {
    const { onRowClick } = renderEditor();
    type('staging');
    fireEvent.click(field());

    expect(onRowClick).not.toHaveBeenCalled();
  });
});
