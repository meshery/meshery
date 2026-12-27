import React from 'react';
import { render, screen, fireEvent } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';

vi.mock('@sistent/sistent', () => ({
  Box: ({ children }: any) => <div>{children}</div>,
  Grid2: ({ children }: any) => <div>{children}</div>,
  Paper: ({ children }: any) => <div>{children}</div>,
  Button: ({ children, onClick, disabled, className }: any) => (
    <button data-testid={className || 'button'} onClick={onClick} disabled={!!disabled}>
      {children}
    </button>
  ),
  IconButton: ({
    children,
    onClick,
    disabled,
    className,
    'aria-label': ariaLabel,
    'aria-expanded': ariaExpanded,
  }: any) => (
    <button
      aria-label={ariaLabel}
      aria-expanded={ariaExpanded}
      data-testid={className || 'icon-button'}
      onClick={onClick}
      disabled={!!disabled}
    >
      {children}
    </button>
  ),
  Typography: ({ children }: any) => <span>{children}</span>,
  useTheme: () => ({ palette: { mode: 'light', error: { main: '#f00' } } }),
}));

vi.mock('../../../../assets/icons/AddIcon', () => ({
  default: () => <svg data-testid="add-icon" />,
}));

vi.mock('./Accordion', () => ({
  default: ({ children, heading, childProps }: any) => (
    <div
      data-testid="accordion"
      data-heading={heading}
      data-has-remove={String(!!childProps?.hasRemove)}
    >
      {children}
    </div>
  ),
}));

vi.mock('../CustomTextTooltip', () => ({
  CustomTextTooltip: ({ children, title }: any) => (
    <div data-testid="tooltip" data-title={String(title)}>
      {children}
    </div>
  ),
}));

vi.mock('../../../../assets/icons/HelpOutlineIcon', () => ({
  default: () => <svg data-testid="help-icon" />,
}));

vi.mock('../../../../assets/icons/ErrorOutlineIcon', () => ({
  default: () => <svg data-testid="error-icon" />,
}));

vi.mock('../../../../css/icons.styles', () => ({ iconSmall: {} }));

vi.mock('pluralize', () => ({
  default: { singular: (s: string) => (s.endsWith('s') ? s.slice(0, -1) : s) },
}));

vi.mock('../helper', () => ({
  safeDisplayValue: (v: any) => (v == null ? '' : String(v)),
  safeStringTitle: (v: any) => (v == null ? '' : String(v)),
}));

import ArrayFieldTemplate from './ArrayFieldTemlate';

// A stand-in for the element RJSF builds per array item: a keyed element carrying the item's
// props and rendering its own content, exactly like `ArrayFieldItem` does.
// In RJSF v6 the element is an `ArrayFieldItem` element, whose props carry
// `handleRemoveItem(event, index)`, `canRemove` and the array's `uiOptions` —
// that is what the template builds the accordion's `hasRemove` /
// `onRemoveItem` from. `buttonsProps` is built inside `ArrayFieldItemInner`
// and is NOT on the element's props, so the stand-in does not carry it.
const ArrayItem = (props: any) => <div data-testid={props.itemKey}>{props.children}</div>;

const makeArrayItem = (key: string, index: number, canRemove?: boolean) => (
  <ArrayItem
    key={key}
    itemKey={key}
    index={index}
    disabled={false}
    readonly={false}
    canRemove={canRemove}
    handleRemoveItem={vi.fn()}
    uiOptions={{}}
  >
    <span>{`item ${key}`}</span>
  </ArrayItem>
);

describe('ArrayFieldTemplate', () => {
  const baseProps = {
    schema: { items: { type: 'string' } },
    uiSchema: {},
    fieldPathId: { $id: 'array1', path: ['array1'] },
    items: [makeArrayItem('a', 0), makeArrayItem('b', 1)],
    canAdd: true,
    onAddClick: vi.fn(),
    title: 'Items',
    rawErrors: [],
  };

  it('renders a normal array template with the title and item list', () => {
    render(<ArrayFieldTemplate {...(baseProps as any)} />);
    expect(screen.getByText('Items')).toBeInTheDocument();
    const accordions = screen.getAllByTestId('accordion');
    expect(accordions).toHaveLength(2);
  });

  it('renders the content of each item element', () => {
    render(<ArrayFieldTemplate {...(baseProps as any)} />);

    // Each entry of `items` is rendered as an element, so its own content shows up.
    expect(screen.getByText('item a')).toBeInTheDocument();
    expect(screen.getByText('item b')).toBeInTheDocument();
  });

  it('passes remove props to the accordion so its delete icon can show', () => {
    render(<ArrayFieldTemplate {...(baseProps as any)} />);
    // The mocked accordion exposes hasRemove from the childProps it receives;
    // the template derives it from the item's handleRemoveItem / canRemove /
    // uiOptions, the same inputs RJSF uses for buttonsProps.hasRemove.
    const accordions = screen.getAllByTestId('accordion');
    expect(accordions).toHaveLength(2);
    accordions.forEach((accordion) => {
      expect(accordion).toHaveAttribute('data-has-remove', 'true');
    });
  });

  it('hides the accordion delete icon for fixed tuple items that cannot be removed', () => {
    // RJSF's FixedArray sets canRemove false for tuple items (only
    // additional items can be removed), so hasRemove is false and the
    // accordion must not show a delete icon for them.
    render(
      <ArrayFieldTemplate
        {...(baseProps as any)}
        schema={{
          title: 'Items',
          type: 'array',
          items: [{ type: 'string' }, { type: 'string' }],
        }}
        items={[makeArrayItem('a', 0, false), makeArrayItem('b', 1, false)]}
      />,
    );
    const accordions = screen.getAllByTestId('accordion');
    expect(accordions).toHaveLength(2);
    accordions.forEach((accordion) => {
      expect(accordion).toHaveAttribute('data-has-remove', 'false');
    });
  });

  it('renders an Add icon button when canAdd is true', () => {
    render(<ArrayFieldTemplate {...(baseProps as any)} />);
    expect(screen.getByTestId('array-item-add')).toBeInTheDocument();
  });

  it('names the add button so assistive technology can announce it', () => {
    render(<ArrayFieldTemplate {...(baseProps as any)} />);
    expect(screen.getByRole('button', { name: 'Add Item' })).toBeInTheDocument();
  });

  it('invokes onAddClick when the add button is clicked', () => {
    const onAddClick = vi.fn();
    render(<ArrayFieldTemplate {...(baseProps as any)} onAddClick={onAddClick} />);
    fireEvent.click(screen.getByTestId('array-item-add'));
    expect(onAddClick).toHaveBeenCalled();
  });

  it('shows an error tooltip when rawErrors are present', () => {
    render(<ArrayFieldTemplate {...(baseProps as any)} rawErrors={['oops']} />);
    expect(screen.getByTestId('error-icon')).toBeInTheDocument();
  });

  it('shows an error tooltip in the fixed template when rawErrors are present', () => {
    // The fixed route renders its own title and fieldset, so it needs the
    // same rawErrors indicator as the normal route: a tuple can fail
    // minItems / uniqueItems validation, and no other template renders
    // the error at the array title.
    render(
      <ArrayFieldTemplate
        {...(baseProps as any)}
        schema={{
          title: 'Items',
          type: 'array',
          items: [{ type: 'string' }, { type: 'string' }],
        }}
        rawErrors={['oops']}
      />,
    );
    expect(screen.getByTestId('error-icon')).toBeInTheDocument();
  });

  it('renders a non-required tuple that is allowed to be empty', () => {
    // A tuple with no `required` and no minItems may legitimately hold
    // zero items; the fixed template must render the empty fieldset
    // without an error indicator and without crashing.
    const { container } = render(
      <ArrayFieldTemplate
        {...(baseProps as any)}
        schema={{
          title: 'Items',
          type: 'array',
          items: [{ type: 'string' }, { type: 'string' }],
        }}
        items={[]}
        rawErrors={[]}
      />,
    );
    expect(container.querySelector('fieldset')).toBeInTheDocument();
    expect(screen.queryByTestId('error-icon')).not.toBeInTheDocument();
    expect(screen.queryAllByTestId('accordion')).toHaveLength(0);
  });

  it('hides the error tooltip in the fixed template when hideError is true', () => {
    // ui:options.hideError must hide the indicator even though RJSF still
    // passes rawErrors to the template: the caller asked for no error to
    // be shown. RJSF's ArrayField does not forward hideError to the
    // template, so the template reads it from the effective UI options.
    render(
      <ArrayFieldTemplate
        {...(baseProps as any)}
        schema={{
          title: 'Items',
          type: 'array',
          items: [{ type: 'string' }, { type: 'string' }],
        }}
        uiSchema={{ 'ui:options': { hideError: true } }}
        rawErrors={['oops']}
      />,
    );
    expect(screen.queryByTestId('error-icon')).not.toBeInTheDocument();
  });

  it('hides the error tooltip in the normal template when hideError is true', () => {
    // The normal route's rawErrors block was unconditional too, so it gets
    // the same guard as the fixed route.
    render(
      <ArrayFieldTemplate
        {...(baseProps as any)}
        uiSchema={{ 'ui:options': { hideError: true } }}
        rawErrors={['oops']}
      />,
    );
    expect(screen.queryByTestId('error-icon')).not.toBeInTheDocument();
  });

  it('renders the fixed template variant for a tuple-items (fixed) array', () => {
    // RJSF routes a multi-select array to its own widget before the template
    // runs, so only a tuple `items` reaches the template as a fixed array.
    const { container } = render(
      <ArrayFieldTemplate
        {...(baseProps as any)}
        schema={{
          title: 'Items',
          type: 'array',
          description: 'pick some',
          items: [{ type: 'string' }, { type: 'string' }],
        }}
      />,
    );
    // The fixed variant inlines the description and wraps items in a fieldset;
    // the normal variant shows it behind a help tooltip instead.
    expect(container.querySelector('fieldset')).toBeInTheDocument();
    expect(container.querySelector('.field-description')).toHaveTextContent('pick some');
    expect(screen.queryByTestId('help-icon')).not.toBeInTheDocument();
  });

  it('renders the normal template variant for a single-item schema', () => {
    const { container } = render(
      <ArrayFieldTemplate
        {...(baseProps as any)}
        schema={{
          title: 'Items',
          type: 'array',
          description: 'pick some',
          items: { type: 'string' },
        }}
      />,
    );
    expect(screen.getByTestId('help-icon')).toBeInTheDocument();
    expect(container.querySelector('.field-description')).not.toBeInTheDocument();
    expect(container.querySelector('fieldset')).not.toBeInTheDocument();
  });

  it('shows the help tooltip when description is provided via uiSchema', () => {
    render(
      <ArrayFieldTemplate {...(baseProps as any)} uiSchema={{ 'ui:description': 'array desc' }} />,
    );
    expect(screen.getByTestId('help-icon')).toBeInTheDocument();
  });

  it('exposes accessible names for add, help, and error icon buttons', () => {
    const onAddClick = vi.fn();
    render(
      <ArrayFieldTemplate
        {...(baseProps as any)}
        onAddClick={onAddClick}
        uiSchema={{ 'ui:description': 'array desc' }}
        rawErrors={['oops']}
      />,
    );

    const addButton = screen.getByRole('button', { name: 'Add Item' });
    expect(addButton).toBeInTheDocument();
    fireEvent.click(addButton);
    expect(onAddClick).toHaveBeenCalledTimes(1);

    expect(screen.getByRole('button', { name: 'Help for Items' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Validation errors for Items' })).toBeInTheDocument();
  });

  it('exposes an accessible name for the error icon button in the fixed template', () => {
    render(
      <ArrayFieldTemplate
        {...(baseProps as any)}
        schema={{
          title: 'Items',
          type: 'array',
          items: [{ type: 'string' }, { type: 'string' }],
        }}
        rawErrors={['oops']}
      />,
    );

    expect(screen.getByRole('button', { name: 'Validation errors for Items' })).toBeInTheDocument();
  });

  it('uses fallback aria-labels when the array has no title', () => {
    render(
      <ArrayFieldTemplate
        {...(baseProps as any)}
        title=""
        uiSchema={{ 'ui:title': '', 'ui:description': 'array desc' }}
        rawErrors={['oops']}
      />,
    );

    expect(screen.getByRole('button', { name: 'Add item' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Help for field' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Validation errors for field' })).toBeInTheDocument();
  });

  it('respects an explicit empty ui:title override over props.title', () => {
    render(
      <ArrayFieldTemplate
        {...(baseProps as any)}
        title="Items"
        uiSchema={{ 'ui:title': '', 'ui:description': 'array desc' }}
        rawErrors={['oops']}
      />,
    );

    expect(screen.getByRole('button', { name: 'Add item' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Help for field' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Validation errors for field' })).toBeInTheDocument();
  });

  it('uses fallback aria-label for the fixed template error button when untitled', () => {
    render(
      <ArrayFieldTemplate
        {...(baseProps as any)}
        title={undefined}
        uiSchema={{}}
        schema={{
          type: 'array',
          items: [{ type: 'string' }, { type: 'string' }],
        }}
        rawErrors={['oops']}
      />,
    );

    expect(screen.getByRole('button', { name: 'Validation errors for field' })).toBeInTheDocument();
  });
});
