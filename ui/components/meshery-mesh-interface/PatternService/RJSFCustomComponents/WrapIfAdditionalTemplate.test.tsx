import React from 'react';
import { render, screen, fireEvent } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';

vi.mock('@rjsf/utils', () => ({
  ADDITIONAL_PROPERTY_FLAG: '__ADDITIONAL_PROPERTY__',
}));

vi.mock('@sistent/sistent', () => ({
  useTheme: () => ({ palette: { icon: { default: '#000000' } } }),
  DeleteIcon: ({ fill }: any) => <svg data-testid="delete-icon" fill={fill} />,
  FormControl: ({ children }: any) => <div data-testid="form-control">{children}</div>,
  Grid2: ({ children, container, sx, 'data-testid': testId }: any) => (
    <div
      data-testid={testId || (container ? 'grid-container' : 'grid-item')}
      data-width={sx?.width}
      data-min-width={sx?.minWidth !== undefined ? String(sx.minWidth) : undefined}
      data-flex={sx?.flex}
      data-flex-wrap={sx?.flexWrap}
    >
      {children}
    </div>
  ),
  IconButton: ({
    children,
    onClick,
    disabled,
    'aria-label': ariaLabel,
    'aria-expanded': ariaExpanded,
  }: any) => (
    <button
      aria-label={ariaLabel}
      aria-expanded={ariaExpanded}
      data-testid="delete-btn"
      onClick={onClick}
      disabled={!!disabled}
    >
      {children}
    </button>
  ),
  Input: ({ defaultValue, onChange, disabled, id, placeholder, onBlur }: any) => (
    <input
      data-testid="key-input"
      id={id}
      placeholder={placeholder}
      defaultValue={defaultValue}
      disabled={!!disabled}
      onChange={onChange}
      onBlur={onBlur}
    />
  ),
  InputLabel: ({ children, shrink }: any) => (
    <label data-shrink={shrink !== undefined ? String(shrink) : undefined}>{children}</label>
  ),
}));

vi.mock('../../../../css/icons.styles', () => ({ iconMedium: {} }));

import WrapIfAdditionalTemplate from './WrapIfAdditionalTemplate';

describe('WrapIfAdditionalTemplate', () => {
  it('returns children unchanged when the schema is not additional', () => {
    render(
      <WrapIfAdditionalTemplate
        children={<div data-testid="child">child</div>}
        classNames="classy"
        id="id1"
        label="key1"
        onRemoveProperty={vi.fn()}
        onKeyRenameBlur={vi.fn()}
        schema={{}}
      />,
    );
    expect(screen.getByTestId('child')).toBeInTheDocument();
    expect(screen.queryByTestId('key-input')).not.toBeInTheDocument();
  });

  it('renders a key editor and delete button when the schema has the additional flag', () => {
    const onRemoveProperty = vi.fn();
    render(
      <WrapIfAdditionalTemplate
        children={<div>child</div>}
        classNames="cls"
        id="id1"
        label="key1"
        onRemoveProperty={onRemoveProperty}
        onKeyRenameBlur={vi.fn()}
        schema={{ __ADDITIONAL_PROPERTY__: true }}
      />,
    );
    expect(screen.getByTestId('key-input')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Remove property' })).toBeInTheDocument();
    expect(screen.getByTestId('key-input')).toHaveAttribute('placeholder', 'key');
    expect(screen.getByText('Key')).toHaveAttribute('data-shrink', 'true');
    fireEvent.click(screen.getByTestId('delete-btn'));
    expect(onRemoveProperty).toHaveBeenCalledTimes(1);
  });

  it('paints the delete icon with the theme icon colour', () => {
    render(
      <WrapIfAdditionalTemplate
        children={<div>child</div>}
        classNames="cls"
        id="id1"
        label="key1"
        onRemoveProperty={vi.fn()}
        onKeyRenameBlur={vi.fn()}
        schema={{ __ADDITIONAL_PROPERTY__: true }}
      />,
    );
    expect(screen.getByTestId('delete-icon')).toHaveAttribute('fill', '#000000');
  });

  it('strips the default newKey placeholder', () => {
    render(
      <WrapIfAdditionalTemplate
        children={<div>child</div>}
        classNames="cls"
        id="id1"
        label="newKey-foo"
        onRemoveProperty={vi.fn()}
        onKeyRenameBlur={vi.fn()}
        schema={{ __ADDITIONAL_PROPERTY__: true }}
      />,
    );
    expect(screen.getByTestId('key-input')).toHaveValue('');
  });

  it('forwards key edits to onKeyRenameBlur', () => {
    const onKeyRenameBlur = vi.fn();
    render(
      <WrapIfAdditionalTemplate
        children={<div>child</div>}
        classNames="cls"
        id="id1"
        label="key1"
        onRemoveProperty={vi.fn()}
        onKeyRenameBlur={onKeyRenameBlur}
        schema={{ __ADDITIONAL_PROPERTY__: true }}
      />,
    );

    fireEvent.change(screen.getByTestId('key-input'), { target: { value: 'newKey' } });
    expect(onKeyRenameBlur).not.toHaveBeenCalled();
    fireEvent.blur(screen.getByTestId('key-input'));
    expect(onKeyRenameBlur.mock.calls[0][0].target.value).toBe('newKey');
  });

  it('disables the input and delete button when readonly is true', () => {
    render(
      <WrapIfAdditionalTemplate
        children={<div>child</div>}
        classNames="cls"
        id="id1"
        label="key1"
        readonly
        onRemoveProperty={vi.fn()}
        onKeyRenameBlur={vi.fn()}
        schema={{ __ADDITIONAL_PROPERTY__: true }}
      />,
    );
    expect(screen.getByTestId('key-input')).toBeDisabled();
    expect(screen.getByTestId('delete-btn')).toBeDisabled();
  });

  it('uses responsive wrapping full-width flex layout for key and value fields', () => {
    render(
      <WrapIfAdditionalTemplate
        children={<div data-testid="value-child">value</div>}
        classNames="cls"
        id="id1"
        label="key1"
        onRemoveProperty={vi.fn()}
        onKeyRenameBlur={vi.fn()}
        schema={{ __ADDITIONAL_PROPERTY__: true }}
      />,
    );
    const container = screen.getByTestId('grid-container');
    expect(container).toHaveAttribute('data-width', '100%');
    expect(container).toHaveAttribute('data-min-width', '0');
    expect(container).toHaveAttribute('data-flex-wrap', 'wrap');

    const keyField = screen.getByTestId('key-field');
    const valueField = screen.getByTestId('value-field');
    expect(keyField).toHaveAttribute('data-flex', '1 1 160px');
    expect(keyField).toHaveAttribute('data-min-width', '0');
    expect(valueField).toHaveAttribute('data-flex', '1 1 160px');
    expect(valueField).toHaveAttribute('data-min-width', '0');
  });
});
