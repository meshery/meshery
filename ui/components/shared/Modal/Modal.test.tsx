import React from 'react';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import Modal, { RJSFModalWrapper } from './Modal';

const notify = vi.fn();

vi.mock('@/utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify }),
}));

vi.mock('lib/event-types', () => ({
  EVENT_TYPES: { WARNING: 'warning' },
}));

vi.mock('@/assets/icons', () => ({
  ArrowDropDown: (props: any) => <svg data-testid="arrow-drop-down" {...props} />,
}));

vi.mock('../../meshery-mesh-interface/PatternService/RJSF_wrapper', () => ({
  default: ({ jsonSchema, formData, formRef, onChange }: any) => {
    if (formRef) {
      formRef.current = {
        state: { formData: { name: 'submission' } },
        validateForm: () => true,
      };
    }
    return (
      <div
        data-testid="rjsf-wrapper"
        data-schema={JSON.stringify(jsonSchema || {})}
        data-formdata={JSON.stringify(formData)}
      >
        <button onClick={() => onChange?.({ name: 'changed' })} aria-label="change-form">
          change
        </button>
      </div>
    );
  },
}));

vi.mock('../../meshery-mesh-interface/PatternService/helper', () => ({
  getSchema: (type: string) => (type === 'unsupported' ? undefined : { schemaType: type }),
  getUiSchema: (type: string) => ({ uiType: type }),
  getCredentialTypes: () => ['prometheus', 'grafana', 'kubernetes'],
}));

vi.mock('@sistent/sistent', () => ({
  IconButton: ({ children, onClick, ...props }: any) => (
    <button onClick={onClick} {...props}>
      {children}
    </button>
  ),
  Menu: ({ children, open, onClose }: any) =>
    open ? (
      <div data-testid="menu">
        <button onClick={onClose} aria-label="menu-close">
          close menu
        </button>
        {children}
      </div>
    ) : null,
  MenuItem: ({ children, onClick, selected }: any) => (
    <li data-testid="menu-item" data-selected={String(selected)} onClick={onClick}>
      {children}
    </li>
  ),
  Tooltip: ({ children, title }: any) => (
    <span data-testid="tooltip" data-title={String(title)}>
      {children}
    </span>
  ),
  Typography: ({ children, variant, component: Component = 'p' }: any) => (
    <Component data-variant={variant}>{children}</Component>
  ),
  CircularProgress: () => <div data-testid="circular-progress" />,
  ModalBody: ({ children }: any) => <div data-testid="modal-body">{children}</div>,
  ModalFooter: ({ children, helpText, hasHelpText }: any) => (
    <div data-testid="modal-footer" data-help={helpText} data-has-help={String(hasHelpText)}>
      {children}
    </div>
  ),
  PrimaryActionButtons: ({
    primaryText,
    secondaryText,
    primaryButtonProps,
    secondaryButtonProps,
  }: any) => (
    <div data-testid="primary-action-buttons">
      <button
        data-testid="primary-button"
        onClick={primaryButtonProps.onClick}
        disabled={primaryButtonProps.disabled}
      >
        {primaryText}
      </button>
      <button data-testid="secondary-button" onClick={secondaryButtonProps.onClick}>
        {secondaryText}
      </button>
    </div>
  ),
  Modal: ({ children, open, closeModal, title }: any) =>
    open ? (
      <div data-testid="sistent-modal" data-title={title}>
        <button onClick={closeModal} aria-label="modal-close">
          close
        </button>
        {children}
      </div>
    ) : null,
  useTheme: () => ({ palette: { text: { primary: '#000' } } }),
}));

describe('Modal (RJSF version)', () => {
  beforeEach(() => {
    notify.mockReset();
  });

  it('renders a modal with title and schema when open', () => {
    render(
      <Modal
        open={true}
        title="My Modal"
        schema={{ type: 'object' }}
        handleClose={vi.fn()}
        handleSubmit={vi.fn()}
      />,
    );

    expect(screen.getByTestId('sistent-modal')).toHaveAttribute('data-title', 'My Modal');
    expect(screen.getByTestId('rjsf-wrapper')).toBeInTheDocument();
  });

  it('shows the loading spinner before schema is provided', () => {
    render(
      <Modal
        open={true}
        title="Loading Modal"
        schema={null}
        handleClose={vi.fn()}
        handleSubmit={vi.fn()}
      />,
    );

    expect(screen.getByTestId('circular-progress')).toBeInTheDocument();
    expect(screen.queryByTestId('rjsf-wrapper')).not.toBeInTheDocument();
  });

  it('warns when the title contains forbidden words', () => {
    render(
      <Modal
        open={true}
        title="Untitled Design"
        schema={{ type: 'object' }}
        handleClose={vi.fn()}
        handleSubmit={vi.fn()}
      />,
    );

    expect(notify).toHaveBeenCalledWith({
      event_type: 'warning',
      message: 'Design name should not contain Untitled Design, Untitled, LFX',
    });
  });

  it('disables the primary submit button when forbidden title is set', () => {
    render(
      <Modal
        open={true}
        title="lfx pattern"
        schema={{ type: 'object' }}
        handleClose={vi.fn()}
        handleSubmit={vi.fn()}
      />,
    );

    expect(screen.getByTestId('primary-button')).toBeDisabled();
  });

  it('submits and closes when primary button is clicked', async () => {
    const user = userEvent.setup();
    const handleSubmit = vi.fn();
    const handleClose = vi.fn();

    render(
      <Modal
        open={true}
        title="Normal Title"
        schema={{ type: 'object' }}
        handleClose={handleClose}
        handleSubmit={handleSubmit}
      />,
    );

    await user.click(screen.getByTestId('primary-button'));

    expect(handleClose).toHaveBeenCalled();
    expect(handleSubmit).toHaveBeenCalledWith({ name: 'submission' });
  });

  it('renders the schema dropdown when schemas are provided in schema_array and handles selection', async () => {
    const user = userEvent.setup();
    const schemaChangeHandler = vi.fn();

    render(
      <Modal
        open={true}
        title="Schemed"
        schema={{ type: 'object' }}
        schema_array={['prometheus', 'grafana', 'kubernetes']}
        type="prometheus"
        schemaChangeHandler={schemaChangeHandler}
        handleClose={vi.fn()}
        handleSubmit={vi.fn()}
      />,
    );

    const schemaButton = screen.getByRole('button', { name: 'Change schema version' });
    expect(schemaButton).toBeInTheDocument();

    await user.click(schemaButton);
    expect(screen.getByTestId('menu')).toBeInTheDocument();

    const menuItems = screen.getAllByTestId('menu-item');
    expect(menuItems).toHaveLength(3);
    expect(menuItems[0]).toHaveAttribute('data-selected', 'true');

    await user.click(menuItems[1]);
    expect(schemaChangeHandler).toHaveBeenCalledWith('grafana');
  });

  it('does not render the schema dropdown when schema_array is empty', () => {
    render(
      <Modal
        open={true}
        title="Schemed"
        schema={{ type: 'object' }}
        schema_array={[]}
        type="vN"
        schemaChangeHandler={vi.fn()}
        handleClose={vi.fn()}
        handleSubmit={vi.fn()}
      />,
    );

    expect(screen.queryByRole('button', { name: 'Change schema version' })).not.toBeInTheDocument();
  });

  it('does not render the schema dropdown when schema_array is undefined', () => {
    render(
      <Modal
        open={true}
        title="Schemed"
        schema={{ type: 'object' }}
        handleClose={vi.fn()}
        handleSubmit={vi.fn()}
      />,
    );

    expect(screen.queryByRole('button', { name: 'Change schema version' })).not.toBeInTheDocument();
  });

  it('uses custom submitBtnText if provided', () => {
    render(
      <Modal
        open={true}
        title="Normal"
        schema={{ type: 'object' }}
        handleClose={vi.fn()}
        handleSubmit={vi.fn()}
        submitBtnText="Send"
      />,
    );

    expect(screen.getByTestId('primary-button')).toHaveTextContent('Send');
  });

  it('falls back to Submit text', () => {
    render(
      <Modal
        open={true}
        title="Normal"
        schema={{ type: 'object' }}
        handleClose={vi.fn()}
        handleSubmit={vi.fn()}
      />,
    );

    expect(screen.getByTestId('primary-button')).toHaveTextContent('Submit');
  });

  it('renders help text in the footer', () => {
    render(
      <Modal
        open={true}
        title="HelpfulModal"
        schema={{ type: 'object' }}
        handleClose={vi.fn()}
        handleSubmit={vi.fn()}
        helpText="Need help?"
      />,
    );

    expect(screen.getByTestId('modal-footer')).toHaveAttribute('data-help', 'Need help?');
    expect(screen.getByTestId('modal-footer')).toHaveAttribute('data-has-help', 'true');
  });

  it('disables submit while schema is pending and toggles with schema resolution and reopen', async () => {
    const user = userEvent.setup();
    const handleSubmit = vi.fn();
    const handleClose = vi.fn();

    const { rerender } = render(
      <Modal
        open={true}
        title="Help & Support"
        type="helpAndSupport"
        schema={null}
        handleClose={handleClose}
        handleSubmit={handleSubmit}
      />,
    );

    const primaryBtn = screen.getByTestId('primary-button');
    expect(primaryBtn).toBeDisabled();
    await user.click(primaryBtn);
    expect(handleSubmit).not.toHaveBeenCalled();
    expect(handleClose).not.toHaveBeenCalled();

    rerender(
      <Modal
        open={true}
        title="Help & Support"
        type="helpAndSupport"
        schema={{ type: 'object' }}
        handleClose={handleClose}
        handleSubmit={handleSubmit}
      />,
    );

    expect(screen.getByTestId('primary-button')).not.toBeDisabled();

    // Clearing schema before reopening must reset loadingSchema and disable submit again.
    rerender(
      <Modal
        open={false}
        title="Help & Support"
        type="helpAndSupport"
        schema={null}
        handleClose={handleClose}
        handleSubmit={handleSubmit}
      />,
    );
    rerender(
      <Modal
        open={true}
        title="Help & Support"
        type="helpAndSupport"
        schema={null}
        handleClose={handleClose}
        handleSubmit={handleSubmit}
      />,
    );

    expect(screen.getByTestId('circular-progress')).toBeInTheDocument();
    expect(screen.getByTestId('primary-button')).toBeDisabled();
  });

  it('supports consumer-controlled submitDisabled without altering default enabled behavior', async () => {
    const user = userEvent.setup();
    const handleSubmit = vi.fn();
    const handleClose = vi.fn();

    const { rerender } = render(
      <Modal
        open={true}
        title="Help & Support"
        schema={{ type: 'object' }}
        submitDisabled={true}
        handleClose={handleClose}
        handleSubmit={handleSubmit}
      />,
    );

    expect(screen.getByTestId('primary-button')).toBeDisabled();
    await user.click(screen.getByTestId('primary-button'));
    expect(handleSubmit).not.toHaveBeenCalled();

    rerender(
      <Modal
        open={true}
        title="Help & Support"
        schema={{ type: 'object' }}
        submitDisabled={false}
        handleClose={handleClose}
        handleSubmit={handleSubmit}
      />,
    );

    expect(screen.getByTestId('primary-button')).not.toBeDisabled();

    // Title-derived canNotSubmit still disables even when submitDisabled is false.
    rerender(
      <Modal
        open={true}
        title="Untitled Design"
        schema={{ type: 'object' }}
        submitDisabled={false}
        handleClose={handleClose}
        handleSubmit={handleSubmit}
      />,
    );

    expect(screen.getByTestId('primary-button')).toBeDisabled();
  });

  it('resolves type-only schemas when schema is omitted and keeps explicit schema={null} pending', () => {
    const { rerender } = render(
      <Modal
        open={true}
        title="Credentials"
        type="prometheus"
        handleClose={vi.fn()}
        handleSubmit={vi.fn()}
      />,
    );

    expect(screen.getByTestId('rjsf-wrapper')).toBeInTheDocument();
    expect(screen.getByTestId('primary-button')).not.toBeDisabled();

    rerender(
      <Modal
        open={true}
        title="Credentials"
        type="prometheus"
        schema={null}
        handleClose={vi.fn()}
        handleSubmit={vi.fn()}
      />,
    );

    expect(screen.getByTestId('circular-progress')).toBeInTheDocument();
    expect(screen.getByTestId('primary-button')).toBeDisabled();
  });

  it('renders graceful fallback message and disables submit when type has no schema', () => {
    render(
      <Modal
        open={true}
        title="Credentials"
        type="unsupported"
        handleClose={vi.fn()}
        handleSubmit={vi.fn()}
      />,
    );

    expect(screen.getByText('No form is available for this credential type.')).toBeInTheDocument();
    expect(screen.getByTestId('primary-button')).toBeDisabled();
    expect(screen.queryByTestId('circular-progress')).not.toBeInTheDocument();
  });

  it('defers closing when closeOnSubmit is false so async submit errors can keep the modal open', async () => {
    const user = userEvent.setup();
    const handleSubmit = vi.fn();
    const handleClose = vi.fn();

    render(
      <Modal
        open={true}
        title="Credentials"
        schema={{ type: 'object' }}
        handleClose={handleClose}
        handleSubmit={handleSubmit}
        closeOnSubmit={false}
      />,
    );

    await user.click(screen.getByTestId('primary-button'));

    expect(handleSubmit).toHaveBeenCalledWith({ name: 'submission' });
    expect(handleClose).not.toHaveBeenCalled();
  });
});

describe('RJSFModalWrapper', () => {
  beforeEach(() => {
    notify.mockReset();
  });

  it('renders the wrapper with the RJSF form when schema is provided', () => {
    render(
      <RJSFModalWrapper
        title="Wrapper"
        schema={{ type: 'object' }}
        handleClose={vi.fn()}
        handleSubmit={vi.fn()}
      />,
    );

    expect(screen.getByTestId('rjsf-wrapper')).toBeInTheDocument();
  });

  it('shows a loader before schema is provided', () => {
    render(
      <RJSFModalWrapper
        title="Wrapper"
        schema={null}
        handleClose={vi.fn()}
        handleSubmit={vi.fn()}
      />,
    );

    expect(screen.getByTestId('circular-progress')).toBeInTheDocument();
  });

  it('submits and calls handleNext when both are provided', async () => {
    const user = userEvent.setup();
    const handleSubmit = vi.fn();
    const handleNext = vi.fn();

    render(
      <RJSFModalWrapper
        title="Wrapper"
        schema={{ type: 'object' }}
        handleClose={vi.fn()}
        handleSubmit={handleSubmit}
        handleNext={handleNext}
      />,
    );

    await user.click(screen.getByTestId('primary-button'));

    expect(handleSubmit).toHaveBeenCalledWith({ name: 'submission' });
    expect(handleNext).toHaveBeenCalled();
  });

  it('warns when the title contains forbidden words', () => {
    render(
      <RJSFModalWrapper
        title="My Untitled Design"
        schema={{ type: 'object' }}
        handleClose={vi.fn()}
        handleSubmit={vi.fn()}
      />,
    );

    expect(notify).toHaveBeenCalled();
  });

  it('closes when secondary button is clicked', async () => {
    const user = userEvent.setup();
    const handleClose = vi.fn();

    render(
      <RJSFModalWrapper
        title="Wrapper"
        schema={{ type: 'object' }}
        handleClose={handleClose}
        handleSubmit={vi.fn()}
      />,
    );

    await user.click(screen.getByTestId('secondary-button'));
    expect(handleClose).toHaveBeenCalled();
  });

  it('uses custom submitBtnText', () => {
    render(
      <RJSFModalWrapper
        title="Wrapper"
        schema={{ type: 'object' }}
        handleClose={vi.fn()}
        handleSubmit={vi.fn()}
        submitBtnText="Save Now"
      />,
    );

    expect(screen.getByTestId('primary-button')).toHaveTextContent('Save Now');
  });

  it('disables the submit button when isSubmitting is true', () => {
    render(
      <RJSFModalWrapper
        title="Wrapper"
        schema={{ type: 'object' }}
        handleClose={vi.fn()}
        handleSubmit={vi.fn()}
        isSubmitting={true}
      />,
    );

    expect(screen.getByTestId('primary-button')).toBeDisabled();
  });

  it('keeps the submit button enabled when isSubmitting is false', () => {
    render(
      <RJSFModalWrapper
        title="Wrapper"
        schema={{ type: 'object' }}
        handleClose={vi.fn()}
        handleSubmit={vi.fn()}
        isSubmitting={false}
      />,
    );

    expect(screen.getByTestId('primary-button')).not.toBeDisabled();
  });

  it('disables submit while schema is pending or submitDisabled is true', async () => {
    const user = userEvent.setup();
    const handleSubmit = vi.fn();

    const { rerender } = render(
      <RJSFModalWrapper
        title="Wrapper"
        schema={null}
        handleClose={vi.fn()}
        handleSubmit={handleSubmit}
      />,
    );

    expect(screen.getByTestId('circular-progress')).toBeInTheDocument();
    expect(screen.getByTestId('primary-button')).toBeDisabled();
    await user.click(screen.getByTestId('primary-button'));
    expect(handleSubmit).not.toHaveBeenCalled();

    rerender(
      <RJSFModalWrapper
        title="Wrapper"
        schema={{ type: 'object' }}
        submitDisabled={true}
        handleClose={vi.fn()}
        handleSubmit={handleSubmit}
      />,
    );

    expect(screen.getByTestId('rjsf-wrapper')).toBeInTheDocument();
    expect(screen.getByTestId('primary-button')).toBeDisabled();

    rerender(
      <RJSFModalWrapper
        title="Wrapper"
        schema={{ type: 'object' }}
        submitDisabled={false}
        handleClose={vi.fn()}
        handleSubmit={handleSubmit}
      />,
    );

    expect(screen.getByTestId('primary-button')).not.toBeDisabled();

    rerender(
      <RJSFModalWrapper
        title="Wrapper"
        schema={null}
        submitDisabled={false}
        handleClose={vi.fn()}
        handleSubmit={handleSubmit}
      />,
    );

    expect(screen.getByTestId('primary-button')).toBeDisabled();
  });

  it('closes the SchemaVersion menu when onClose fires', async () => {
    const user = userEvent.setup();
    render(
      <Modal
        open={true}
        title="Schemed"
        schema={{ type: 'object' }}
        schema_array={['prometheus', 'grafana']}
        type="prometheus"
        schemaChangeHandler={vi.fn()}
        handleClose={vi.fn()}
        handleSubmit={vi.fn()}
      />,
    );

    await user.click(screen.getByLabelText('Change schema version'));
    expect(screen.getByTestId('menu')).toBeInTheDocument();

    await user.click(screen.getByLabelText('menu-close'));
    expect(screen.queryByTestId('menu')).not.toBeInTheDocument();
  });

  it('warns and disables submit in Modal when title contains "Untitled" without "design"', () => {
    render(
      <Modal
        open={true}
        title="Untitled"
        schema={{ type: 'object' }}
        handleClose={vi.fn()}
        handleSubmit={vi.fn()}
      />,
    );

    expect(notify).toHaveBeenCalledWith({
      event_type: 'warning',
      message: 'Design name should not contain Untitled Design, Untitled, LFX',
    });
    expect(screen.getByTestId('primary-button')).toBeDisabled();
  });

  it('warns and disables submit in RJSFModalWrapper when title contains "Untitled"', () => {
    render(
      <RJSFModalWrapper
        title="My Untitled App"
        schema={{ type: 'object' }}
        handleClose={vi.fn()}
        handleSubmit={vi.fn()}
      />,
    );

    expect(notify).toHaveBeenCalledWith({
      event_type: 'warning',
      message: 'Design name should not contain Untitled Design, Untitled, LFX',
    });
    expect(screen.getByTestId('primary-button')).toBeDisabled();
  });

  it('passes plain object formStateRef.current instead of RefObject when initialData is nullish', () => {
    render(
      <Modal
        open={true}
        title="Normal Title"
        schema={{ type: 'object' }}
        initialData={null as any}
        handleClose={vi.fn()}
        handleSubmit={vi.fn()}
      />,
    );

    expect(screen.getByTestId('rjsf-wrapper')).toHaveAttribute('data-formdata', '{}');
  });
});
