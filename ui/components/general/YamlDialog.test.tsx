import React from 'react';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';

vi.mock('@sistent/sistent', () => ({
  DeleteIcon: () => <svg data-testid="delete-icon" />,
  Dialog: ({
    children,
    open,
    fullScreen,
    fullWidth,
    onClose,
    'aria-labelledby': ariaLabelledby,
  }: any) =>
    open ? (
      <div
        data-testid="dialog"
        data-fullscreen={String(!!fullScreen)}
        data-fullwidth={String(!!fullWidth)}
        data-aria-labelledby={ariaLabelledby}
      >
        <button data-testid="dialog-close-trigger" onClick={onClose} />
        {children}
      </div>
    ) : null,
  DialogActions: ({ children }: any) => <div data-testid="dialog-actions">{children}</div>,
  DialogContent: ({ children }: any) => <div data-testid="dialog-content">{children}</div>,
  Divider: () => <hr data-testid="divider" />,
  FullScreenExitIcon: () => <svg data-testid="exit-fullscreen-icon" />,
  FullScreenIcon: () => <svg data-testid="enter-fullscreen-icon" />,
  IconButton: ({ children, onClick, 'aria-label': ariaLabel }: any) => (
    <button
      data-testid={ariaLabel ? `icon-${ariaLabel}` : 'icon-button'}
      aria-label={ariaLabel}
      onClick={onClick}
    >
      {children}
    </button>
  ),
  SaveIcon: () => <svg data-testid="save-icon" />,
  Tooltip: ({ children, title }: any) => (
    <div data-testid="tooltip" data-title={String(title)}>
      {children}
    </div>
  ),
}));

vi.mock('./CodeMirror', () => ({
  UnControlled: ({ value, onChange, options }: any) => (
    <textarea
      data-testid="codemirror"
      data-readonly={String(!!options?.readOnly)}
      value={value || ''}
      onChange={(e) => onChange?.(null, null, e.target.value)}
    />
  ),
}));

vi.mock('./YamlDialog.styles', () => ({
  YamlDialogTitleText: ({ children, variant }: any) => (
    <h6 data-testid="title-text" data-variant={variant}>
      {children}
    </h6>
  ),
  StyledDialog: ({ children, id }: any) => (
    <div data-testid="styled-dialog" id={id}>
      {children}
    </div>
  ),
}));

vi.mock('../designs/patterns/Cards.styles', () => ({
  StyledCodeMirrorWrapper: ({ children, fullScreen }: any) => (
    <div data-testid="codemirror-wrapper" data-fullscreen={String(!!fullScreen)}>
      {children}
    </div>
  ),
}));

import YAMLDialog from './YamlDialog';

describe('YamlDialog', () => {
  const baseProps = {
    fullScreen: false,
    name: 'my-pattern.yaml',
    toggleFullScreen: vi.fn(),
    config_file: 'kind: Deployment\n',
    setYaml: vi.fn(),
    deleteHandler: vi.fn(),
    updateHandler: vi.fn(),
    type: 'pattern',
  };

  it('renders the dialog with the provided name and accessible pattern title ID', () => {
    render(<YAMLDialog {...baseProps} />);
    expect(screen.getByTestId('dialog')).toBeInTheDocument();
    expect(screen.getByTestId('dialog')).toHaveAttribute(
      'data-aria-labelledby',
      'pattern-dialog-title',
    );
    expect(screen.getByTestId('styled-dialog')).toHaveAttribute('id', 'pattern-dialog-title');
    expect(screen.getByTestId('title-text')).toHaveTextContent('my-pattern.yaml');
  });

  it('renders filter title ID and aria-labelledby when type is filter', () => {
    render(<YAMLDialog {...baseProps} type="filter" name="my-filter.wasm" />);
    expect(screen.getByTestId('dialog')).toHaveAttribute(
      'data-aria-labelledby',
      'filter-dialog-title',
    );
    expect(screen.getByTestId('styled-dialog')).toHaveAttribute('id', 'filter-dialog-title');
    expect(screen.getByTestId('title-text')).toHaveTextContent('my-filter.wasm');
  });

  it('renders the enter-fullscreen icon and Enter Fullscreen tooltip/aria-label when not fullscreen', () => {
    render(<YAMLDialog {...baseProps} fullScreen={false} />);
    expect(screen.getByTestId('enter-fullscreen-icon')).toBeInTheDocument();
    expect(screen.queryByTestId('exit-fullscreen-icon')).not.toBeInTheDocument();

    const fsButton = screen.getByTestId('icon-Enter Fullscreen');
    expect(fsButton).toHaveAttribute('aria-label', 'Enter Fullscreen');

    const tooltip = fsButton.closest('[data-testid="tooltip"]');
    expect(tooltip).toHaveAttribute('data-title', 'Enter Fullscreen');
  });

  it('renders the exit-fullscreen icon and Exit Fullscreen tooltip/aria-label when fullscreen is true', () => {
    render(<YAMLDialog {...baseProps} fullScreen={true} />);
    expect(screen.getByTestId('exit-fullscreen-icon')).toBeInTheDocument();
    expect(screen.queryByTestId('enter-fullscreen-icon')).not.toBeInTheDocument();
    expect(screen.getByTestId('dialog')).toHaveAttribute('data-fullscreen', 'true');

    const fsButton = screen.getByTestId('icon-Exit Fullscreen');
    expect(fsButton).toHaveAttribute('aria-label', 'Exit Fullscreen');

    const tooltip = fsButton.closest('[data-testid="tooltip"]');
    expect(tooltip).toHaveAttribute('data-title', 'Exit Fullscreen');
  });

  it('invokes toggleFullScreen when the fullscreen button is clicked', async () => {
    const toggleFullScreen = vi.fn();
    const user = userEvent.setup();
    render(<YAMLDialog {...baseProps} toggleFullScreen={toggleFullScreen} />);

    const button = screen.getByTestId('icon-Enter Fullscreen');
    await user.click(button);
    expect(toggleFullScreen).toHaveBeenCalledTimes(1);
  });

  it('renders dynamic Design save / delete actions and tooltips when type is pattern', async () => {
    const updateHandler = vi.fn();
    const deleteHandler = vi.fn();
    const user = userEvent.setup();

    render(
      <YAMLDialog
        {...baseProps}
        type="pattern"
        isReadOnly={false}
        updateHandler={updateHandler}
        deleteHandler={deleteHandler}
      />,
    );

    const updateBtn = screen.getByTestId('icon-Update Design');
    const deleteBtn = screen.getByTestId('icon-Delete Design');

    expect(updateBtn.closest('[data-testid="tooltip"]')).toHaveAttribute(
      'data-title',
      'Update Design',
    );
    expect(deleteBtn.closest('[data-testid="tooltip"]')).toHaveAttribute(
      'data-title',
      'Delete Design',
    );

    await user.click(updateBtn);
    await user.click(deleteBtn);

    expect(updateHandler).toHaveBeenCalledTimes(1);
    expect(deleteHandler).toHaveBeenCalledTimes(1);
  });

  it('renders dynamic Filter save / delete actions and tooltips when type is filter', async () => {
    const updateHandler = vi.fn();
    const deleteHandler = vi.fn();
    const user = userEvent.setup();

    render(
      <YAMLDialog
        {...baseProps}
        type="filter"
        isReadOnly={false}
        updateHandler={updateHandler}
        deleteHandler={deleteHandler}
      />,
    );

    const updateBtn = screen.getByTestId('icon-Update Filter');
    const deleteBtn = screen.getByTestId('icon-Delete Filter');

    expect(updateBtn.closest('[data-testid="tooltip"]')).toHaveAttribute(
      'data-title',
      'Update Filter',
    );
    expect(deleteBtn.closest('[data-testid="tooltip"]')).toHaveAttribute(
      'data-title',
      'Delete Filter',
    );

    await user.click(updateBtn);
    await user.click(deleteBtn);

    expect(updateHandler).toHaveBeenCalledTimes(1);
    expect(deleteHandler).toHaveBeenCalledTimes(1);
  });

  it('triggers onClose when dialog dismissal is requested', async () => {
    const onClose = vi.fn();
    const user = userEvent.setup();

    render(<YAMLDialog {...baseProps} onClose={onClose} />);
    await user.click(screen.getByTestId('dialog-close-trigger'));

    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('falls back to toggleFullScreen for dialog dismissal when onClose is omitted and fullScreen is true', async () => {
    const toggleFullScreen = vi.fn();
    const user = userEvent.setup();

    render(<YAMLDialog {...baseProps} fullScreen={true} toggleFullScreen={toggleFullScreen} />);
    await user.click(screen.getByTestId('dialog-close-trigger'));

    expect(toggleFullScreen).toHaveBeenCalledTimes(1);
  });

  it('does not toggle into fullscreen on dismissal when onClose is omitted and fullScreen is false', async () => {
    const toggleFullScreen = vi.fn();
    const user = userEvent.setup();

    render(<YAMLDialog {...baseProps} fullScreen={false} toggleFullScreen={toggleFullScreen} />);
    await user.click(screen.getByTestId('dialog-close-trigger'));

    expect(toggleFullScreen).not.toHaveBeenCalled();
  });

  it('omits action buttons when isReadOnly is true', () => {
    render(<YAMLDialog {...baseProps} isReadOnly={true} />);

    expect(screen.queryByTestId('icon-Update Design')).not.toBeInTheDocument();
    expect(screen.queryByTestId('icon-Delete Design')).not.toBeInTheDocument();
    expect(screen.queryByTestId('dialog-actions')).not.toBeInTheDocument();
    expect(screen.getByTestId('codemirror')).toHaveAttribute('data-readonly', 'true');
  });

  it('forwards CodeMirror changes through setYaml', async () => {
    const setYaml = vi.fn();
    const user = userEvent.setup();
    render(<YAMLDialog {...baseProps} setYaml={setYaml} config_file="" />);

    const editor = screen.getByTestId('codemirror');
    await user.type(editor, 'a');
    expect(setYaml).toHaveBeenLastCalledWith('a');
  });
});
