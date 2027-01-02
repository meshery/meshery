import React from 'react';
import { render, screen, fireEvent } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';

vi.mock('@sistent/sistent', () => {
  const styled = (Component: any, options?: { shouldForwardProp?: (prop: string) => boolean }) => {
    return (styleFn: any) => {
      const styleResult =
        typeof styleFn === 'function'
          ? styleFn({ theme: { palette: { mode: 'light' } }, overrideFlag: false })
          : styleFn;
      const StyledComponent = ({ children, ...props }: any) => {
        const forwardedProps = options?.shouldForwardProp
          ? Object.fromEntries(
              Object.entries(props).filter(([key]) => options.shouldForwardProp!(key)),
            )
          : props;
        return (
          <Component
            {...forwardedProps}
            data-styled-width={styleResult?.width}
            data-styled-min-width={
              styleResult?.minWidth !== undefined ? String(styleResult.minWidth) : undefined
            }
            data-styled-flex={styleResult?.flex}
            data-styled-input-min-width={
              styleResult?.['& .MuiInputBase-input']?.minWidth !== undefined
                ? String(styleResult['& .MuiInputBase-input'].minWidth)
                : undefined
            }
            data-styled-input-width={styleResult?.['& .MuiInputBase-input']?.width}
          >
            {children}
          </Component>
        );
      };
      StyledComponent.displayName = 'StyledMock';
      return StyledComponent;
    };
  };

  return {
    IconButton: ({ children, ...props }: any) => <button {...props}>{children}</button>,
    InputAdornment: ({ children, position }: any) => (
      <div data-testid="input-adornment" data-position={position}>
        {children}
      </div>
    ),
    TextField: ({
      value,
      onChange,
      error,
      label,
      id,
      disabled,
      type,
      multiline,
      fullWidth,
      placeholder,
      slotProps,
      'data-styled-width': styledWidth,
      'data-styled-min-width': styledMinWidth,
      'data-styled-flex': styledFlex,
      'data-styled-input-min-width': styledInputMinWidth,
      'data-styled-input-width': styledInputWidth,
    }: any) => (
      <div
        data-testid="textfield-wrapper"
        data-full-width={String(!!fullWidth)}
        data-styled-width={styledWidth}
        data-styled-min-width={styledMinWidth}
        data-styled-flex={styledFlex}
        data-styled-input-min-width={styledInputMinWidth}
        data-styled-input-width={styledInputWidth}
        data-input-padding={slotProps?.input?.style?.padding}
        data-label-shrink={
          slotProps?.inputLabel?.shrink !== undefined
            ? String(slotProps.inputLabel.shrink)
            : undefined
        }
      >
        <input
          data-testid="textfield"
          data-error={String(!!error)}
          data-label={String(label)}
          data-multiline={String(!!multiline)}
          type={type === 'file' ? 'text' : type}
          id={id}
          placeholder={placeholder}
          value={value == null ? '' : value}
          disabled={!!disabled}
          onChange={(e) => onChange(e)}
        />
        {slotProps?.input?.endAdornment}
      </div>
    ),
    InputLabel: ({ children, htmlFor, required }: any) => (
      <label htmlFor={htmlFor} data-required={String(!!required)}>
        {children}
      </label>
    ),
    useTheme: () => ({
      palette: { error: { main: '#ff0000' }, mode: 'light' },
    }),
    styled,
  };
});

vi.mock('../../../../assets/icons/HelpOutlineIcon', () => ({
  default: () => <svg data-testid="help-icon" />,
}));

vi.mock('../../../../assets/icons/ErrorOutlineIcon', () => ({
  default: () => <svg data-testid="error-icon" />,
}));

vi.mock('../../../../css/icons.styles', () => ({
  iconSmall: {},
  iconMedium: {},
}));

vi.mock('../CustomTextTooltip', () => ({
  CustomTextTooltip: ({ children, title }: any) => (
    <div data-testid="tooltip" data-title={String(title)}>
      {children}
    </div>
  ),
}));

vi.mock('../helper', () => ({
  safeDisplayValue: (v: any) => (v == null ? '' : String(v)),
}));

import BaseInput from './CustomBaseInput';

describe('CustomBaseInput', () => {
  it('renders the textfield with the supplied label and value', () => {
    render(
      <BaseInput
        id="input1"
        label="Name"
        value="alice"
        schema={{}}
        options={{}}
        onChange={vi.fn()}
      />,
    );
    const tf = screen.getByTestId('textfield');
    expect(tf).toHaveAttribute('data-label', 'Name');
    expect(tf).toHaveValue('alice');
  });

  it('emits empty string when the user clears the input', () => {
    const onChange = vi.fn();
    render(
      <BaseInput
        id="input1"
        label="Name"
        value="alice"
        schema={{}}
        options={{ emptyValue: '__EMPTY__' }}
        onChange={onChange}
      />,
    );
    const tf = screen.getByTestId('textfield');
    fireEvent.change(tf, { target: { value: '' } });
    expect(onChange).toHaveBeenCalledWith('__EMPTY__');
  });

  it('encodes values in URI when x-encode-in-uri is enabled', () => {
    const onChange = vi.fn();
    render(
      <BaseInput
        id="input1"
        label="Name"
        value=""
        schema={{ 'x-encode-in-uri': true }}
        options={{}}
        onChange={onChange}
      />,
    );
    const tf = screen.getByTestId('textfield');
    fireEvent.change(tf, { target: { value: 'foo bar' } });
    expect(onChange).toHaveBeenCalledWith(encodeURIComponent('foo bar'));
  });

  it('displays the decoded value when x-encode-in-uri is enabled', () => {
    render(
      <BaseInput
        id="input1"
        label="Info"
        value={encodeURIComponent('100% uptime')}
        schema={{ 'x-encode-in-uri': true }}
        options={{}}
        onChange={vi.fn()}
      />,
    );
    expect(screen.getByTestId('textfield')).toHaveValue('100% uptime');
  });

  it('displays a stored value that was never encoded instead of crashing', () => {
    // Catalog data written by another client may hold plain text with a `%`.
    render(
      <BaseInput
        id="input1"
        label="Info"
        value="100% uptime"
        schema={{ 'x-encode-in-uri': true }}
        options={{}}
        onChange={vi.fn()}
      />,
    );
    expect(screen.getByTestId('textfield')).toHaveValue('100% uptime');
  });

  it('shows error tooltip when rawErrors are present', () => {
    render(
      <BaseInput
        id="input1"
        label="Name"
        value="alice"
        rawErrors={['required']}
        schema={{}}
        options={{}}
        onChange={vi.fn()}
      />,
    );
    expect(screen.getByTestId('textfield')).toHaveAttribute('data-error', 'true');
    expect(screen.getByTestId('error-icon')).toBeInTheDocument();
  });

  it('hides the error icon and error state when hideError is true', () => {
    render(
      <BaseInput
        id="input1"
        label="Name"
        value="alice"
        rawErrors={['required']}
        hideError={true}
        schema={{}}
        options={{}}
        onChange={vi.fn()}
      />,
    );
    expect(screen.getByTestId('textfield')).toHaveAttribute('data-error', 'false');
    expect(screen.queryByTestId('error-icon')).not.toBeInTheDocument();
  });

  it('shows the error icon when hideError is false', () => {
    render(
      <BaseInput
        id="input1"
        label="Name"
        value="alice"
        rawErrors={['required']}
        hideError={false}
        schema={{}}
        options={{}}
        onChange={vi.fn()}
      />,
    );
    expect(screen.getByTestId('textfield')).toHaveAttribute('data-error', 'true');
    expect(screen.getByTestId('error-icon')).toBeInTheDocument();
  });

  it('passes through file input changes raw without re-encoding', () => {
    const onChange = vi.fn();
    render(
      <BaseInput
        id="input1"
        label="File"
        value="data"
        schema={{}}
        options={{ inputType: 'file' }}
        onChange={onChange}
      />,
    );
    const tf = screen.getByTestId('textfield');
    fireEvent.change(tf, { target: { value: 'whatever' } });
    expect(onChange).toHaveBeenCalled();
  });

  it('renders an InputLabel when x-rjsf-grid-area is set', () => {
    render(
      <BaseInput
        id="input1"
        label="Name"
        value="x"
        schema={{ 'x-rjsf-grid-area': 6 }}
        options={{}}
        onChange={vi.fn()}
      />,
    );
    const label = document.querySelector('label[for="input1"]');
    expect(label).not.toBeNull();
  });

  it('uses "Value" as the label when the field is an additional property', () => {
    render(
      <BaseInput
        id="input1"
        label="newKey"
        value="New Value"
        schema={{ __additional_property: true }}
        options={{}}
        onChange={vi.fn()}
      />,
    );
    const tf = screen.getByTestId('textfield');
    expect(tf).toHaveAttribute('data-label', 'Value');
    expect(tf).toHaveAttribute('placeholder', 'value');
    expect(screen.getByTestId('textfield-wrapper')).toHaveAttribute('data-label-shrink', 'true');
    // additional property "New Value" placeholder is replaced with empty string
    expect(tf).toHaveValue('');
  });

  it('prefers an explicit placeholder over the default "value" on additional properties', () => {
    render(
      <BaseInput
        id="input1"
        label="newKey"
        value=""
        placeholder="custom hint"
        schema={{ __additional_property: true }}
        options={{}}
        onChange={vi.fn()}
      />,
    );
    expect(screen.getByTestId('textfield')).toHaveAttribute('placeholder', 'custom hint');
  });

  it('disables the input when disabled or readonly', () => {
    render(
      <BaseInput
        id="input1"
        label="Name"
        value="x"
        disabled
        schema={{}}
        options={{}}
        onChange={vi.fn()}
      />,
    );
    expect(screen.getByTestId('textfield')).toBeDisabled();
  });

  it('expands text inputs to full width with minWidth: 0 so values are not truncated', () => {
    const { container } = render(
      <BaseInput
        id="service-name"
        label="name"
        value="my-kubernetes-service"
        schema={{}}
        options={{}}
        onChange={vi.fn()}
      />,
    );
    const outerWrapper = container.firstElementChild as HTMLElement;
    expect(outerWrapper.style.width).toBe('100%');
    expect(outerWrapper.style.minWidth).toBe('0px');

    const wrapper = screen.getByTestId('textfield-wrapper');
    expect(wrapper).toHaveAttribute('data-full-width', 'true');
    expect(wrapper).toHaveAttribute('data-styled-width', '100%');
    expect(wrapper).toHaveAttribute('data-styled-min-width', '0');
    expect(wrapper).toHaveAttribute('data-styled-flex', '1 1 auto');
    expect(wrapper).toHaveAttribute('data-styled-input-min-width', '0');
    expect(wrapper).toHaveAttribute('data-styled-input-width', '100%');
    expect(screen.getByTestId('textfield')).toHaveValue('my-kubernetes-service');
  });

  it('keeps wrapper full width when x-rjsf-grid-area is set', () => {
    const { container } = render(
      <BaseInput
        id="grid-input"
        label="Port"
        value="8080"
        schema={{ 'x-rjsf-grid-area': 6 }}
        options={{}}
        onChange={vi.fn()}
      />,
    );
    const outerWrapper = container.firstElementChild as HTMLElement;
    expect(outerWrapper.style.width).toBe('100%');
    expect(outerWrapper.style.minWidth).toBe('0px');
  });

  it('omits empty endAdornment when there are no errors or description', () => {
    render(
      <BaseInput
        id="plain-input"
        label="Namespace"
        value="default"
        schema={{}}
        options={{}}
        onChange={vi.fn()}
      />,
    );
    expect(screen.queryByTestId('input-adornment')).not.toBeInTheDocument();
    expect(screen.getByTestId('textfield-wrapper')).toHaveAttribute('data-input-padding', '0px');
  });

  it('places endAdornment at the end when description or errors are present', () => {
    render(
      <BaseInput
        id="described-input"
        label="Name"
        value="api-service"
        schema={{ description: 'Service name' }}
        rawErrors={['must be valid DNS label']}
        options={{}}
        onChange={vi.fn()}
      />,
    );
    const adornment = screen.getByTestId('input-adornment');
    expect(adornment).toHaveAttribute('data-position', 'end');
    expect(screen.getByTestId('help-icon')).toBeInTheDocument();
    expect(screen.getByTestId('error-icon')).toBeInTheDocument();
    expect(screen.getByTestId('textfield-wrapper')).toHaveAttribute(
      'data-input-padding',
      '0px 4px 0px 0px',
    );
  });

  it('does not render a stray "0" or external label when x-rjsf-grid-area is 0', () => {
    const { container } = render(
      <BaseInput
        id="grid-zero-input"
        label="GridZero"
        value="hello"
        schema={{ 'x-rjsf-grid-area': 0 }}
        options={{}}
        onChange={vi.fn()}
      />,
    );
    expect(container.textContent).not.toContain('0');
    expect(screen.getByTestId('textfield')).toHaveAttribute('data-label', 'GridZero');
  });
});
