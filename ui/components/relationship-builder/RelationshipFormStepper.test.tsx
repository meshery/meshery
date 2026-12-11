import React from 'react';
import userEvent from '@testing-library/user-event';
import Ajv from 'ajv';
import addFormats from 'ajv-formats';
import { RelationshipDefinitionV1Beta2OpenApiSchema } from '@meshery/schemas';
import {
  act,
  render,
  renderHook,
  screen,
  fireEvent,
  waitFor,
  within,
} from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';

import { useMeshModelComponents } from '@/utils/hooks/useMeshModelComponents';
import { getModelFromCategoryApi } from '@/api/meshmodel';
const useStepperMock = vi.fn();
const downloadFileMock = vi.fn();

vi.mock('@/theme', () => ({
  GlobalStyles: () => null,
}));

vi.mock('@sistent/sistent', () => {
  return {
    Accordion: ({ children }) => <div>{children}</div>,
    AccordionSummary: ({ children }) => <div>{children}</div>,
    AccordionDetails: ({ children }) => <div>{children}</div>,
    Tabs: ({ children, onChange }) => (
      <div>
        {React.Children.map(children, (child, index) => (
          <button onClick={(event) => onChange(event, index)}>{child.props.label}</button>
        ))}
      </div>
    ),
    Tab: () => null,
    ExpandMoreIcon: () => null,
    ModalFooter: ({ children }: any) => <div data-testid="modal-footer">{children}</div>,
    ModalBody: ({ children }: any) => <div data-testid="modal-body">{children}</div>,
    ModalButtonPrimary: ({ children, onClick, disabled, ...props }: any) => (
      <button
        data-testid={props['data-testid'] || 'primary-btn'}
        onClick={onClick}
        disabled={!!disabled}
      >
        {children}
      </button>
    ),
    ModalButtonSecondary: ({ children, onClick, disabled }: any) => (
      <button data-testid="secondary-btn" onClick={onClick} disabled={!!disabled}>
        {children}
      </button>
    ),
    CustomizedStepper: ({ children }: any) => <div data-testid="stepper">{children}</div>,
    Box: ({ children }: any) => <div>{children}</div>,
    TextField: ({ value, onChange, label, children, select, id }: any) => (
      <div>
        <label htmlFor={id}>{label}</label>
        {select ? (
          <select
            aria-label={label}
            data-testid={`select-${id}`}
            value={value || ''}
            onChange={onChange}
          >
            {children}
          </select>
        ) : (
          <input
            aria-label={label}
            data-testid={`input-${id}`}
            id={id}
            value={value || ''}
            onChange={onChange}
          />
        )}
      </div>
    ),
    MenuItem: ({ children, value, disabled }: any) => (
      <option value={value} disabled={!!disabled}>
        {children}
      </option>
    ),
    FormControl: ({ children }: any) => <div>{children}</div>,
    Grid2: ({ children }: any) => <div>{children}</div>,
    Typography: ({ children }: any) => <span>{children}</span>,
    useStepper: (...args: any[]) => useStepperMock(...args),
    styled:
      () =>
      () =>
      ({ children }: any) => <div>{children}</div>,
    DescriptionIcon: () => null,
    CodeIcon: () => null,
  };
});

vi.mock('@/assets/icons', () => ({
  Link: () => null,
  FilterAlt: () => null,
  SaveAlt: () => null,
}));

vi.mock('@/utils/fileDownloader', () => ({
  downloadFileFromContent: (...args: any[]) => downloadFileMock(...args),
}));

vi.mock('../ErrorHandling', () => ({ default: () => vi.fn() }));

vi.mock('../meshery-mesh-interface/PatternService/RJSF', async () => {
  const { default: Form } = await import('@rjsf/core');
  const { default: validator } = await import('@rjsf/validator-ajv8');
  return {
    default: ({ schema, data, onChange, idPrefix, experimental_defaultFormStateBehavior }) => (
      <Form
        experimental_defaultFormStateBehavior={experimental_defaultFormStateBehavior}
        idPrefix={idPrefix}
        schema={schema.rjsfSchema}
        validator={validator}
        formData={data}
        onChange={onChange}
      >
        <div />
      </Form>
    ),
  };
});

vi.mock('@/api/meshmodel', () => ({
  fetchCategories: async () => ({ categories: [{ name: 'Kubernetes' }] }),
  getModelFromCategoryApi: vi.fn(),
}));

import RelationshipFormStepper from './RelationshipFormStepper';

const makeStepperMock = (overrides: any = {}) => {
  const defaultMock = {
    activeStep: 0,
    activeStepComponent: <div data-testid="active-step" />,
    handleNext: vi.fn(),
    goBack: vi.fn(),
    canGoBack: false,
    steps: [
      { helpText: 'help 1' },
      { helpText: 'help 2' },
      { helpText: 'help 3' },
      { helpText: 'help 4' },
    ],
  };
  return { ...defaultMock, ...overrides };
};

describe('RelationshipFormStepper', () => {
  beforeEach(() => {
    downloadFileMock.mockReset();
  });

  it('renders the active step content and a Next button', () => {
    useStepperMock.mockReturnValue(makeStepperMock());
    render(<RelationshipFormStepper handleClose={vi.fn()} />);

    expect(screen.getByTestId('active-step')).toBeInTheDocument();
    expect(screen.getByTestId('RelationshipStepper-Button-Next')).toBeInTheDocument();
    expect(screen.getByTestId('secondary-btn')).toBeInTheDocument();
  });

  it('disables Next on the first step when name/category/model are not set', () => {
    useStepperMock.mockReturnValue(makeStepperMock());
    render(<RelationshipFormStepper handleClose={vi.fn()} />);

    expect(screen.getByTestId('RelationshipStepper-Button-Next')).toBeDisabled();
  });

  it('enables Next on the relationship properties step', () => {
    useStepperMock.mockReturnValue(makeStepperMock({ activeStep: 1 }));
    render(<RelationshipFormStepper handleClose={vi.fn()} />);

    expect(screen.getByTestId('RelationshipStepper-Button-Next')).not.toBeDisabled();
  });

  it('shows Finish on the last step and invokes handleClose', () => {
    const handleClose = vi.fn();
    const stepper = makeStepperMock({ activeStep: 3 });
    useStepperMock.mockReturnValue(stepper);

    render(<RelationshipFormStepper handleClose={handleClose} />);

    const finish = screen.getByTestId('RelationshipStepper-Button-Finish');
    fireEvent.click(finish);
    expect(handleClose).toHaveBeenCalled();
  });

  it('invokes handleNext when Next is clicked on a valid step', () => {
    const stepper = makeStepperMock({ activeStep: 1 });
    useStepperMock.mockReturnValue(stepper);

    render(<RelationshipFormStepper handleClose={vi.fn()} />);

    fireEvent.click(screen.getByTestId('RelationshipStepper-Button-Next'));
    expect(stepper.handleNext).toHaveBeenCalled();
  });

  it('invokes goBack when Back is clicked and canGoBack is true', () => {
    const stepper = makeStepperMock({ canGoBack: true });
    useStepperMock.mockReturnValue(stepper);

    render(<RelationshipFormStepper handleClose={vi.fn()} />);

    fireEvent.click(screen.getByTestId('secondary-btn'));
    expect(stepper.goBack).toHaveBeenCalled();
  });

  const first = {
    id: '10000000-0000-4000-8000-000000000001',
    name: 'kubernetes',
    displayName: 'Kubernetes',
    version: '1.0.0',
    model: { version: 'v1.34.0' },
    registrant: { kind: 'github' },
  };
  const second = {
    ...first,
    id: '10000000-0000-4000-8000-000000000002',
    version: '1.1.0',
    model: { version: 'v1.35.0' },
  };

  it('keeps the combined version list for default catalog consumers', async () => {
    vi.mocked(getModelFromCategoryApi).mockResolvedValue({ models: [first, second] });
    const { result } = renderHook(() => useMeshModelComponents());
    await act(() => result.current.getModelFromCategory('Kubernetes'));
    await waitFor(() => expect(result.current.models.Kubernetes).toHaveLength(1));
    expect(result.current.models.Kubernetes[0].version).toEqual(['All Versions', '1.1.0', '1.0.0']);
  });

  it('blocks invalid references and downloads the corrected Service-to-Pod preview', async () => {
    const validate = addFormats(new Ajv({ strict: false, allErrors: true })).compile(
      structuredClone(
        RelationshipDefinitionV1Beta2OpenApiSchema.components.schemas.RelationshipDefinition,
      ),
    );
    const duplicate = { ...second, id: '10000000-0000-4000-8000-000000000004' };
    const invalid = {
      ...first,
      id: '10000000-0000-4000-8000-000000000005',
      displayName: 'PGO (CrunchyData)',
    };
    vi.mocked(getModelFromCategoryApi).mockResolvedValue({
      models: [first, second, duplicate, invalid],
    });
    useStepperMock.mockImplementation(({ steps }) => {
      const [index, setIndex] = React.useState(0);
      return {
        steps,
        activeStep: index,
        activeStepComponent: steps[index].component,
        handleNext: () => setIndex(index + 1),
        goBack: () => setIndex(index - 1),
        canGoBack: index > 0,
      };
    });
    render(<RelationshipFormStepper handleClose={vi.fn()} />);
    const click = (name: string) =>
      fireEvent.click(screen.getByRole('button', { name, exact: true }));
    const change = (input: HTMLElement, value: string) =>
      fireEvent.change(input, { target: { value } });
    change(screen.getByTestId('input-relationship-name'), 'service-to-pod');
    await screen.findByRole('option', { name: 'Kubernetes' });
    change(screen.getByTestId('select-category-selector'), 'Kubernetes');
    const options = within(screen.getByTestId('select-model-selector'));
    await options.findByRole('option', { name: new RegExp(second.id) });
    expect(options.getByRole('option', { name: new RegExp(duplicate.id) })).toHaveValue(
      duplicate.id,
    );
    change(screen.getByTestId('select-model-selector'), second.id);
    click('Next');
    expect(screen.getByText(new RegExp(second.id))).toBeInTheDocument();
    expect(document.getElementById('root_model')).toBeNull();
    expect(document.getElementById('root_model_id')).toBeNull();
    expect(screen.queryByRole('textbox', { name: /schemaVersion/i })).toBeNull();
    const kindField = document.getElementById('root_kind')!;
    const edgeOption = within(kindField).getByRole('option', { name: 'edge' }) as HTMLOptionElement;
    change(kindField, edgeOption.value);
    for (const [field, value] of Object.entries({
      id: '10000000-0000-4000-8000-000000000003',
      version: '2.3.4',
      type: 'non-binding',
      subType: 'network',
      metadata_styles_primaryColor: '#00B39F',
      metadata_styles_svgColor: '<svg/>',
      metadata_styles_svgWhite: '<svg/>',
      metadata_styles_opacity: '2',
      metadata_styles_lineOpacity: '2',
      metadata_styles_zIndex: '100000',
    })) {
      change(document.getElementById('root_' + field)!, value);
    }
    click('Next');
    click('Next');
    const diagnostics = within(screen.getByRole('alert')).getAllByRole('listitem');
    expect(diagnostics).toHaveLength(2);
    expect(diagnostics.map((item) => item.textContent)).toEqual(
      expect.arrayContaining([
        expect.stringMatching(/metadata\.styles\.opacity/),
        expect.stringMatching(/metadata\.styles\.lineOpacity/),
      ]),
    );
    expect(screen.queryByRole('button', { name: 'Download JSON' })).toBeNull();
    click('Back');
    change(document.getElementById('root_metadata_styles_opacity')!, '1');
    change(document.getElementById('root_metadata_styles_lineOpacity')!, '1');
    click('Next');
    expect(screen.queryByRole('alert')).toBeNull();
    for (const [index, endpoint] of [
      { direction: 'from', kind: 'Service', model: first },
      { direction: 'to', kind: 'Pod', model: second },
    ].entries()) {
      click('Add ' + endpoint.direction);
      change(screen.getAllByLabelText('Kind')[index], endpoint.kind);
      change(screen.getAllByLabelText('Model Category')[index], 'Kubernetes');
      change(screen.getAllByLabelText('Model Name')[index], endpoint.model.id);
    }
    change(screen.getAllByLabelText('Model Name')[1], invalid.id);
    click('Next');
    expect(screen.getByRole('alert')).toHaveTextContent(/selectors.0.allow.to.0.model.displayName/);
    expect(screen.queryByText('Download JSON')).toBeNull();
    change(screen.getAllByLabelText('Model Name')[1], second.id);
    expect(screen.queryByRole('alert')).toBeNull();
    const user = userEvent.setup();
    const [serviceForm, podForm] = document.querySelectorAll('form');
    const serviceId = '10000000-0000-4000-8000-000000000006';
    const podId = '10000000-0000-4000-8000-000000000007';
    await user.click(within(serviceForm).getByText('id', { selector: 'label' }));
    await user.paste(serviceId);
    await user.click(within(podForm).getByText('id', { selector: 'label' }));
    await user.paste(podId);
    const serviceRefs = within(serviceForm).getByRole('group', { name: 'refs', exact: true });
    fireEvent.click(within(serviceRefs).getByRole('button', { name: 'Add', exact: true }));
    const path = within(serviceRefs).getByRole('group');
    fireEvent.click(within(path).getByRole('button', { name: 'Add', exact: true }));
    change(within(path).getByRole('textbox'), 'metadata');
    click('Deny');
    click('Allow');
    expect(screen.getByDisplayValue('metadata')).toBeInTheDocument();
    click('Add from');
    click('Next');
    expect(screen.getByRole('alert')).toHaveTextContent(/allow from.*2.*kind/i);
    click('Add to');
    click('Deny');
    click('Add from');
    click('Add to');
    change(screen.getAllByLabelText('Kind')[1], '   ');
    click('Next');
    const rowErrors = within(screen.getByRole('alert')).getAllByRole('listitem');
    expect(rowErrors.map((item) => item.textContent)).toEqual(
      expect.arrayContaining([
        expect.stringMatching(/allow from.*2.*kind/i),
        expect.stringMatching(/allow to.*2.*kind/i),
        expect.stringMatching(/deny from.*1.*kind/i),
        expect.stringMatching(/deny to.*1.*kind/i),
      ]),
    );
    expect(screen.queryByRole('button', { name: 'Download JSON' })).toBeNull();
    expect(screen.getAllByLabelText('Kind')[1]).toHaveValue('   ');
    change(screen.getAllByLabelText('Kind')[1], '*');
    const removeNewRow = (number: number) => {
      const [label] = screen.getAllByText(`Selector ${number}: New Selector`);
      fireEvent.click(within(label.parentElement!).getByRole('button', { name: 'Remove' }));
    };
    removeNewRow(1);
    click('Allow');
    removeNewRow(2);
    removeNewRow(2);
    click('Next');
    expect(screen.getByRole('button', { name: 'Download JSON' })).toBeInTheDocument();
    click('Back');
    click('Back');
    expect(document.getElementById('root_subType')).toHaveValue('network');
    click('Next');
    expect(
      screen.getAllByLabelText('Model Name').map((el) => (el as HTMLSelectElement).value),
    ).toEqual([first.id, second.id]);
    click('Next');
    const preview = document.querySelector('pre')!.textContent;
    click('Download JSON');
    expect(downloadFileMock).toHaveBeenCalledWith(
      preview,
      'service-to-pod.json',
      'application/json',
    );
    const doc = JSON.parse(downloadFileMock.mock.calls[0][0]);
    expect(validate(doc), JSON.stringify(validate.errors)).toBe(true);
    expect(doc.schemaVersion).toBe('relationships.meshery.io/v1beta2');
    expect(doc.version).toBe('2.3.4');
    expect(doc.subType).toBe('network');
    expect(doc.metadata.styles).toMatchObject({ opacity: 1, zIndex: 100000 });
    expect(doc.model).toEqual(second);
    expect(doc.selectors).toHaveLength(1);
    expect(doc.selectors[0].deny).toEqual({ from: [], to: [{ kind: '*' }] });
    expect(doc.selectors[0].allow).toEqual({
      from: [{ id: serviceId, kind: 'Service', model: first, match: { refs: [['metadata']] } }],
      to: [{ id: podId, kind: 'Pod', model: second }],
    });
  });
});
