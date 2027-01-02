import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const codeMirrorMounts = vi.fn();

vi.mock('@sistent/sistent', () => {
  const styled = (_tag: any) => () => {
    const Styled = ({ children, fullScreen: _fullScreen, ...rest }: any) => (
      <div {...rest}>{children}</div>
    );
    Styled.displayName = 'StyledMock';
    return Styled;
  };
  return {
    styled,
    CustomTooltip: ({ children, title }: any) => (
      <div data-testid={`tooltip-${title}`}>{children}</div>
    ),
    Dialog: ({ children, open, onClose }: any) =>
      open ? (
        <div data-testid="dialog">
          <button type="button" onClick={onClose} aria-label="dialog-close">
            close
          </button>
          {children}
        </div>
      ) : null,
    DialogActions: ({ children }: any) => <div>{children}</div>,
    DialogContent: ({ children }: any) => <div>{children}</div>,
    Divider: () => <hr />,
    IconButton: ({ children, onClick, disabled, 'aria-label': ariaLabel }: any) => (
      <button type="button" onClick={onClick} disabled={disabled} aria-label={ariaLabel}>
        {children}
      </button>
    ),
    FullScreenIcon: () => <svg data-testid="fullscreen-icon" />,
    FullScreenExitIcon: () => <svg data-testid="fullscreen-exit-icon" />,
  };
});

vi.mock('@/assets/icons', () => ({
  Close: () => <svg data-testid="close-icon" />,
  Delete: () => <svg data-testid="delete-icon" />,
  Save: () => <svg data-testid="save-icon" />,
}));

vi.mock('../../general/CodeMirror', () => ({
  UnControlled: ({ value, onChange }: any) => {
    React.useEffect(() => {
      codeMirrorMounts();
    }, []);
    return (
      <textarea
        data-testid="codemirror"
        value={value || ''}
        onChange={(e) => onChange?.('editor', { data: 1 }, e.target.value)}
      />
    );
  },
}));

vi.mock('../../../utils/Enum', () => ({
  FILE_OPS: { UPDATE: 'UPDATE', DELETE: 'DELETE' },
}));

vi.mock('@/utils/can', () => ({
  default: () => true,
}));

vi.mock('./MesheryPatterns.styled', () => ({
  YamlDialogTitle: ({ children, ...rest }: any) => <div {...rest}>{children}</div>,
  YamlDialogTitleText: ({ children }: any) => <span>{children}</span>,
}));

import YAMLEditor from './YAMLEditor';

describe('YAMLEditor', () => {
  beforeEach(() => {
    codeMirrorMounts.mockReset();
  });

  const pattern = {
    id: 'p1',
    name: 'pattern-1',
    patternFile: 'foo: bar',
    catalogData: { tag: 'demo' },
  };

  it('renders the pattern name in the dialog title', () => {
    render(<YAMLEditor pattern={pattern} onClose={vi.fn()} onSubmit={vi.fn()} />);
    expect(screen.getByText('pattern-1')).toBeInTheDocument();
    expect(screen.getByTestId('dialog')).toBeInTheDocument();
  });

  it('invokes onSubmit with UPDATE payload when the save button is clicked', () => {
    const onSubmit = vi.fn();
    render(<YAMLEditor pattern={pattern} onClose={vi.fn()} onSubmit={onSubmit} />);

    fireEvent.click(screen.getByRole('button', { name: 'Update' }));
    expect(onSubmit).toHaveBeenCalledWith({
      data: 'foo: bar',
      id: 'p1',
      name: 'pattern-1',
      type: 'UPDATE',
      catalogData: { tag: 'demo' },
    });
  });

  it('invokes onSubmit with DELETE payload when the delete button is clicked', () => {
    const onSubmit = vi.fn();
    render(<YAMLEditor pattern={pattern} onClose={vi.fn()} onSubmit={onSubmit} />);

    fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
    expect(onSubmit).toHaveBeenCalledWith({
      data: 'foo: bar',
      id: 'p1',
      name: 'pattern-1',
      type: 'DELETE',
      catalogData: { tag: 'demo' },
    });
  });

  it('saves twice in a row while it stays open', async () => {
    const user = userEvent.setup();
    const onSubmit = vi.fn().mockResolvedValue({ updatedAt: 't2' });
    render(
      <YAMLEditor
        pattern={{ ...pattern, updatedAt: 't1' }}
        onClose={vi.fn()}
        onSubmit={onSubmit}
      />,
    );

    await user.click(screen.getByRole('button', { name: 'Update' }));
    await user.click(screen.getByRole('button', { name: 'Update' }));

    expect(onSubmit.mock.calls.map(([payload]) => payload.expectedUpdatedAt)).toEqual(['t1', 't2']);
  });

  it('hides Save and Delete buttons in read-only mode', () => {
    render(<YAMLEditor pattern={pattern} onClose={vi.fn()} onSubmit={vi.fn()} isReadOnly />);
    expect(screen.queryByRole('button', { name: 'Update' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Delete' })).not.toBeInTheDocument();
  });

  it('exposes keyboard-accessible IconButton controls for fullscreen and exit', async () => {
    const user = userEvent.setup();
    const onClose = vi.fn();
    render(<YAMLEditor pattern={pattern} onClose={onClose} onSubmit={vi.fn()} />);

    const enterBtn = screen.getByRole('button', { name: 'Enter Fullscreen' });
    await user.click(enterBtn);
    expect(screen.getByRole('button', { name: 'Exit Fullscreen' })).toBeInTheDocument();

    const exitBtn = screen.getByRole('button', { name: 'Exit' });
    await user.click(exitBtn);
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('preserves multi-character edits and keeps CodeMirror mounted across typing and fullscreen toggles', async () => {
    const user = userEvent.setup();
    const onSubmit = vi.fn();
    render(<YAMLEditor pattern={pattern} onClose={vi.fn()} onSubmit={onSubmit} />);

    const editor = screen.getByTestId('codemirror') as HTMLTextAreaElement;
    await user.type(editor, '\nbaz: qux');

    expect(editor).toHaveValue('foo: bar\nbaz: qux');
    expect(codeMirrorMounts).toHaveBeenCalledTimes(1);

    await user.click(screen.getByRole('button', { name: 'Enter Fullscreen' }));
    expect(screen.getByTestId('codemirror')).toHaveValue('foo: bar\nbaz: qux');
    expect(codeMirrorMounts).toHaveBeenCalledTimes(1);

    await user.click(screen.getByRole('button', { name: 'Update' }));
    expect(onSubmit).toHaveBeenCalledWith(
      expect.objectContaining({ data: 'foo: bar\nbaz: qux', type: 'UPDATE' }),
    );
  });

  it('syncs editor YAML when the pattern prop changes', () => {
    const { rerender } = render(
      <YAMLEditor pattern={pattern} onClose={vi.fn()} onSubmit={vi.fn()} />,
    );
    expect(screen.getByTestId('codemirror')).toHaveValue('foo: bar');

    rerender(
      <YAMLEditor
        pattern={{ ...pattern, id: 'p2', patternFile: 'updated: true' }}
        onClose={vi.fn()}
        onSubmit={vi.fn()}
      />,
    );
    expect(screen.getByTestId('codemirror')).toHaveValue('updated: true');
  });
});
