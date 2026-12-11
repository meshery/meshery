import React from 'react';
import Ajv from 'ajv';
import addFormats from 'ajv-formats';
import { RelationshipDefinitionV1Beta2OpenApiSchema } from '@meshery/schemas';
import { render, screen, fireEvent } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';

const useMeshModelComponentsMock = vi.fn();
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
    Tabs: ({ children }) => <div>{children}</div>,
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

vi.mock('../meshery-mesh-interface/PatternService/RJSF_wrapper', () => ({
  default: function Form({ className, formData, onChange }) {
    const initial = React.useRef(() => onChange(formData));
    return className === 'relationship-form-wrapper' ? (
      <button
        onClick={() =>
          onChange({
            ...formData,
            id: '10000000-0000-4000-8000-000000000003',
            schemaVersion: 'relationships.meshery.io/v1beta2',
            version: '1.0.0',
            kind: 'edge',
            type: 'non-binding',
            subType: 'network',
          })
        }
      >
        Enter relationship properties
      </button>
    ) : (
      <button onClick={initial.current}>Deliver initial match settings</button>
    );
  },
}));

vi.mock('@/utils/hooks/useMeshModelComponents', () => ({
  useMeshModelComponents: () => useMeshModelComponentsMock(),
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
    useMeshModelComponentsMock.mockReturnValue({
      models: {
        Kubernetes: [
          { name: 'pod', displayName: 'Pod', id: '1', model: { version: 'v1' }, version: '1.0.0' },
        ],
      },
      meshmodelComponents: {},
      getModelFromCategory: vi.fn(),
      getComponentsFromModel: vi.fn(),
      categories: [{ name: 'Kubernetes' }],
    });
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

  it('downloads the preview as a schema-valid relationship using the selected registry records', () => {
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
    useMeshModelComponentsMock.mockReturnValue({
      models: { Kubernetes: [first, second] },
      categories: [{ name: 'Kubernetes' }],
      getModelFromCategory: vi.fn(),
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
    change(screen.getByTestId('select-category-selector'), 'Kubernetes');
    change(screen.getByTestId('select-model-selector'), second.id);
    click('Next');
    click('Enter relationship properties');
    click('Next');
    for (const [index, endpoint] of [
      { direction: 'from', kind: 'Service', model: first },
      { direction: 'to', kind: 'Pod', model: second },
    ].entries()) {
      click('Add ' + endpoint.direction);
      change(screen.getAllByLabelText('Kind')[index], endpoint.kind);
      change(screen.getAllByLabelText('Model Category')[index], 'Kubernetes');
      change(screen.getAllByLabelText('Model Name')[index], endpoint.model.id);
    }
    // RJSF can deliver its initial value after the user selects both endpoints.
    for (const button of screen.getAllByRole('button', {
      name: 'Deliver initial match settings',
    })) {
      fireEvent.click(button);
    }
    click('Next');
    click('Back');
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
    const doc = JSON.parse(preview!);
    const validate = addFormats(new Ajv({ strict: false, allErrors: true })).compile(
      RelationshipDefinitionV1Beta2OpenApiSchema.components.schemas.RelationshipDefinition,
    );
    expect(validate(doc), JSON.stringify(validate.errors)).toBe(true);
    expect(doc.model).toEqual(second);
    expect(doc.selectors[0].allow).toEqual({
      from: [{ kind: 'Service', model: first }],
      to: [{ kind: 'Pod', model: second }],
    });
  });
});
