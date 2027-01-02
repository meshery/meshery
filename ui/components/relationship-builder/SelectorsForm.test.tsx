import React from 'react';
import Form from '@rjsf/core';
import validator from '@rjsf/validator-ajv8';
import { render, screen, fireEvent } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { RelationshipDefinitionV1Beta2OpenApiSchema } from '@meshery/schemas';

vi.mock('@sistent/sistent', () => ({
  Accordion: ({ children, expanded, onChange }: any) => (
    <div data-testid="accordion" data-expanded={String(!!expanded)}>
      <button data-testid="accordion-toggle" onClick={(e) => onChange?.(e, !expanded)}>
        toggle
      </button>
      {children}
    </div>
  ),
  AccordionDetails: ({ children }: any) => <div data-testid="accordion-details">{children}</div>,
  AccordionSummary: ({ children }: any) => <div data-testid="accordion-summary">{children}</div>,
  Box: ({ children }: any) => <div>{children}</div>,
  ExpandMoreIcon: () => <svg />,
  FormControl: ({ children }: any) => <div>{children}</div>,
  Grid2: ({ children }: any) => <div>{children}</div>,
  MenuItem: ({ children, value, disabled }: any) => (
    <option value={value} disabled={!!disabled}>
      {children}
    </option>
  ),
  ModalButtonPrimary: ({ children, onClick }: any) => (
    <button data-testid="primary-btn" onClick={onClick}>
      {children}
    </button>
  ),
  ModalButtonSecondary: ({ children, onClick, color }: any) => (
    <button data-testid={`secondary-btn-${color || 'default'}`} onClick={onClick}>
      {children}
    </button>
  ),
  Tab: ({ label }: any) => <span>{label}</span>,
  Tabs: ({ children, value, onChange }: any) => (
    <div data-testid="tabs" data-value={value}>
      <button onClick={(e) => onChange?.(e, 0)} data-testid="tab-0">
        allow
      </button>
      <button onClick={(e) => onChange?.(e, 1)} data-testid="tab-1">
        deny
      </button>
      {children}
    </div>
  ),
  TextField: ({ value, onChange, label, children, select }: any) => (
    <div>
      <label>{label}</label>
      {select ? (
        <select data-testid={`select-${label}`} value={value || ''} onChange={onChange}>
          {children}
        </select>
      ) : (
        <input data-testid={`input-${label}`} value={value || ''} onChange={onChange} />
      )}
    </div>
  ),
  Typography: ({ children }: any) => <span>{children}</span>,
}));

vi.mock('@/theme', () => ({}));
vi.mock('../ErrorHandling', () => ({ default: () => vi.fn() }));
vi.mock('../meshery-mesh-interface/PatternService/RJSF', () => ({
  default: ({ schema, data, onChange, idPrefix, experimental_defaultFormStateBehavior }) => (
    <Form
      idPrefix={idPrefix}
      schema={schema.rjsfSchema}
      validator={validator}
      formData={data}
      onChange={onChange}
      experimental_defaultFormStateBehavior={experimental_defaultFormStateBehavior}
    >
      <div />
    </Form>
  ),
}));

import ProductionSelectorsForm from './SelectorsForm';

const catalog = {
  models: {
    Kubernetes: [
      {
        name: 'kubernetes',
        id: '10000000-0000-4000-8000-000000000001',
        displayName: 'Kubernetes',
        version: '1.0.0',
        model: { version: 'v1.35.0' },
        registrant: { kind: 'github' },
      },
    ],
  },
  categories: [{ name: 'Kubernetes' }, { name: 'Networking' }],
  getModelFromCategory: vi.fn(),
};

function SelectorsForm({ selectorsSchema, formData: initial, onChange }) {
  const [formData, setFormData] = React.useState(initial);
  React.useEffect(() => setFormData(initial), [initial]);
  return (
    <ProductionSelectorsForm
      {...{ catalog, selectorsSchema, formData }}
      onChange={(edit) => {
        const next = edit(formData);
        setFormData(next);
        onChange(next);
      }}
    />
  );
}

describe('SelectorsForm', () => {
  const selectorsSchema = structuredClone(
    RelationshipDefinitionV1Beta2OpenApiSchema.components.schemas.RelationshipDefinition.properties
      .selectors,
  );

  it('renders the empty state message when no selectors exist', () => {
    render(<SelectorsForm selectorsSchema={selectorsSchema} formData={{}} onChange={vi.fn()} />);
    expect(screen.getAllByText(/No from selectors added yet/i).length).toBeGreaterThan(0);
  });

  it('adds a selector when the Add button is clicked', () => {
    const onChange = vi.fn();
    render(<SelectorsForm selectorsSchema={selectorsSchema} formData={{}} onChange={onChange} />);

    // The first "Add from" button is the from-direction add button
    const addButtons = screen.getAllByTestId('primary-btn');
    fireEvent.click(addButtons[0]);

    expect(onChange).toHaveBeenCalled();
    const lastCall = onChange.mock.calls.at(-1)![0];
    expect(lastCall.selectors[0].allow.from).toHaveLength(1);
  });

  it('switches to the Deny tab', () => {
    render(<SelectorsForm selectorsSchema={selectorsSchema} formData={{}} onChange={vi.fn()} />);

    fireEvent.click(screen.getByTestId('tab-1'));

    // We should now see "No from selectors added yet" under Deny tab
    expect(screen.getAllByText(/No from selectors added yet/i).length).toBeGreaterThan(0);
  });

  it('removes a selector when the Remove button is clicked', () => {
    const onChange = vi.fn();
    render(
      <SelectorsForm
        selectorsSchema={selectorsSchema}
        formData={{
          selectors: [
            {
              allow: {
                from: [{ kind: 'ClusterRole', model: { name: '', registrant: { kind: '' } } }],
                to: [],
              },
              deny: { from: [], to: [] },
            },
          ],
        }}
        onChange={onChange}
      />,
    );

    const removeButtons = screen.getAllByTestId('secondary-btn-error');
    fireEvent.click(removeButtons[0]);

    expect(onChange).toHaveBeenCalled();
    const lastCall = onChange.mock.calls.at(-1)![0];
    expect(lastCall.selectors[0].allow.from).toHaveLength(0);
  });

  it('updates a selector kind via TextField change', () => {
    const onChange = vi.fn();
    render(
      <SelectorsForm
        selectorsSchema={selectorsSchema}
        formData={{
          selectors: [
            {
              allow: {
                from: [{ kind: '', model: { name: '', registrant: { kind: '' } } }],
                to: [],
              },
              deny: { from: [], to: [] },
            },
          ],
        }}
        onChange={onChange}
      />,
    );

    const kindInputs = screen.getAllByTestId('input-Kind');
    fireEvent.change(kindInputs[0], { target: { value: 'Role' } });

    expect(onChange).toHaveBeenCalled();
    const lastCall = onChange.mock.calls.at(-1)![0];
    expect(lastCall.selectors[0].allow.from[0].kind).toBe('Role');
  });

  it('edits a late partial group and replaces a same-length row with its own match settings', () => {
    const onChange = vi.fn();
    const form = (formData) => <SelectorsForm {...{ selectorsSchema, formData, onChange }} />;
    const { rerender } = render(form({}));
    const group = (kind, ref) => ({ allow: { to: [{ kind, match: { refs: [[ref]] } }] } });
    rerender(form({ selectors: [group('Pod', 'labels')] }));
    fireEvent.change(screen.getByTestId('select-Model Category'), {
      target: { value: 'Networking' },
    });
    expect(screen.getByTestId('select-Model Category')).toHaveValue('Networking');

    rerender(form({ selectors: [group('Deployment', 'annotations')] }));
    expect(screen.getByTestId('select-Model Category')).toHaveValue('');
    fireEvent.change(screen.getByDisplayValue('annotations'), { target: { value: 'metadata' } });
    fireEvent.click(screen.getByRole('button', { name: 'Add from' }));
    fireEvent.click(screen.getByTestId('tab-1'));
    fireEvent.click(screen.getByRole('button', { name: 'Add to' }));
    expect(onChange.mock.lastCall[0].selectors).toEqual([
      {
        allow: {
          from: [{ kind: '' }],
          to: [{ kind: 'Deployment', match: { refs: [['metadata']] } }],
        },
        deny: { from: [], to: [{ kind: '' }] },
      },
    ]);
  });

  it('retains the surviving editor and clears its model when its category changes', () => {
    const onChange = vi.fn();
    const model = catalog.models.Kubernetes[0];
    const pod = { kind: 'Pod', model, match: { refs: [['labels']] } };
    render(
      <SelectorsForm
        selectorsSchema={selectorsSchema}
        formData={{
          selectors: [
            {
              allow: { from: [], to: [] },
              deny: { from: [], to: [{ kind: 'Service' }, pod] },
            },
          ],
        }}
        onChange={onChange}
      />,
    );
    fireEvent.click(screen.getByTestId('tab-1'));
    fireEvent.change(screen.getAllByTestId('select-Model Category')[0], {
      target: { value: 'Networking' },
    });
    fireEvent.click(screen.getAllByTestId('accordion-toggle')[2]);
    fireEvent.click(screen.getAllByTestId('secondary-btn-error')[0]);
    const reference = screen.getByDisplayValue('labels');
    expect(screen.getAllByTestId('accordion')[0]).toHaveAttribute('data-expanded', 'true');
    expect(screen.getByTestId('select-Model Category')).toHaveValue('Kubernetes');

    fireEvent.change(reference, { target: { value: 'metadata' } });
    fireEvent.click(screen.getByTestId('tab-0'));
    fireEvent.click(screen.getByTestId('tab-1'));
    expect(onChange.mock.lastCall[0].selectors[0].deny.to).toEqual([
      { kind: 'Pod', model, match: { refs: [['metadata']] } },
    ]);
    fireEvent.change(screen.getByTestId('select-Model Category'), {
      target: { value: 'Networking' },
    });
    expect(screen.getByTestId('select-Model Name')).toHaveValue('');
    expect(onChange.mock.lastCall[0].selectors[0].deny.to).toEqual([
      { kind: 'Pod', match: { refs: [['metadata']] } },
    ]);
  });
});
