import React from 'react';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const getMeshModelComponent = vi.fn();
const notify = vi.fn();

vi.mock('../../../../api/meshmodel', () => ({
  getMeshModelComponent: (...args: unknown[]) => getMeshModelComponent(...args),
}));

vi.mock('../../../../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify }),
}));

// The RJSF form is out of scope here; these tests pin which schema is requested.
vi.mock('../../../meshery-mesh-interface/PatternServiceForm', () => ({
  default: ({ schemaSet }) => (
    <input
      aria-label="Setting"
      data-testid="pattern-service-form"
      placeholder={schemaSet.workload.title}
    />
  ),
}));

import { getProcessedComponentsData } from '../../../../utils/hooks/useMeshModelComponents';
import { describeApiVersions } from '../../../../utils/versionSort';
import ApiVersionInfo from './ApiVersionInfo';
import LazyComponentForm from './LazyComponentForm';

const istioModel = { name: 'istio-base', model: { version: 'v1.24.0' } };

function virtualService(overrides: Record<string, unknown> = {}) {
  return {
    displayName: 'Virtual Service',
    component: { kind: 'VirtualService', version: 'networking.istio.io/v1alpha3' },
    model: istioModel,
    ...overrides,
  };
}

async function expand() {
  await userEvent.click(screen.getByText(/Virtual Service/));
}

describe('LazyComponentForm', () => {
  beforeEach(() => {
    getMeshModelComponent.mockReset();
    notify.mockReset();
    getMeshModelComponent.mockResolvedValue({
      components: [{ component: { schema: { type: 'object', properties: {} } } }],
    });
  });

  it('requests the most recent apiVersion chosen for the kind', async () => {
    render(
      <LazyComponentForm component={virtualService({ apiVersion: 'networking.istio.io/v1' })} />,
    );

    await expand();

    await waitFor(() =>
      expect(getMeshModelComponent).toHaveBeenCalledWith(
        'istio-base',
        'VirtualService',
        'v1.24.0',
        'networking.istio.io/v1',
      ),
    );
    expect(await screen.findByTestId('pattern-service-form')).toBeTruthy();
    expect(notify).not.toHaveBeenCalled();
  });

  it("falls back to the definition's own apiVersion when none was chosen", async () => {
    render(<LazyComponentForm component={virtualService()} />);

    await expand();

    await waitFor(() =>
      expect(getMeshModelComponent).toHaveBeenCalledWith(
        'istio-base',
        'VirtualService',
        'v1.24.0',
        'networking.istio.io/v1alpha3',
      ),
    );
  });

  it('does not request a schema while disabled', async () => {
    render(<LazyComponentForm component={virtualService()} disabled />);

    await expand();

    expect(getMeshModelComponent).not.toHaveBeenCalled();
  });
});

describe('API version disclosure', () => {
  const versions = ['apps/v2beta2', 'apps/v2beta10', 'apps/v1', 'apps/v2alpha1', 'apps/v1'];
  const props = { selected: 'apps/v1', versions, wildcard: false };

  it('keeps the accordion, form and loaded schema intact during keyboard interaction', async () => {
    const user = userEvent.setup();
    const change = vi.fn();
    getMeshModelComponent
      .mockReset()
      .mockResolvedValue({ components: [{ component: { schema: {} } }] });
    render(
      <LazyComponentForm
        component={virtualService({ apiVersion: props.selected })}
        versions={versions}
        onSettingsChange={change}
      />,
    );
    await expand();
    const input = await screen.findByRole('textbox');
    await user.type(input, 'keep');
    expect(screen.getByText('API Version: apps/v1')).toBeVisible();
    const button = screen.getByRole('button', { name: 'Why this version?' });
    expect(button).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByRole('list')).toBeNull();
    button.focus();
    await user.keyboard('{Enter}');
    expect(button).toHaveFocus();
    expect(button).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByRole('list').parentElement?.id).toBe(button.getAttribute('aria-controls'));
    expect(screen.getAllByRole('listitem').map((item) => item.textContent)).toEqual([
      'apps/v1 — Selected · Stable',
      'apps/v2beta10 — Beta',
      'apps/v2beta2 — Beta',
      'apps/v2alpha1 — Alpha',
    ]);
    expect(screen.getByText(/prefers stable/)).toBeVisible();
    await user.keyboard(' ');
    expect(button).toHaveAttribute('aria-expanded', 'false');
    await user.click(button);
    expect(input).toHaveValue('keep');
    expect(input).toBeVisible();
    expect(change).not.toHaveBeenCalled();
    expect(getMeshModelComponent).toHaveBeenCalledWith(
      'istio-base',
      'VirtualService',
      'v1.24.0',
      props.selected,
    );
    await expand();
    await expand();
    expect(screen.getByRole('button', { name: 'Why this version?' })).toHaveAttribute(
      'aria-expanded',
      'false',
    );
    expect(getMeshModelComponent).toHaveBeenCalledTimes(1);
  });

  it('keeps simultaneous disclosures independent and reflects changed model data', async () => {
    const { rerender } = render(
      <>
        <ApiVersionInfo {...props} selected="apps/v2beta2" wildcard />
        <ApiVersionInfo {...props} />
      </>,
    );
    const buttons = screen.getAllByRole('button');
    const first = buttons[0];
    const second = buttons[1];
    if (!first || !second) throw new Error('Expected both controls');
    expect(first.getAttribute('aria-controls')).not.toBe(second.getAttribute('aria-controls'));
    await userEvent.click(first);
    expect(screen.getByText(/first definition/)).toBeVisible();
    expect(second).toHaveAttribute('aria-expanded', 'false');
    const selected = 'flowcontrol.apiserver.k8s.io/v1beta3';
    rerender(<ApiVersionInfo selected={selected} versions={[selected]} wildcard={false} />);
    expect(screen.getByText('API Version: ' + selected + ' · Beta')).toBeVisible();
    expect(screen.queryByRole('button')).toBeNull();
    expect(screen.queryByText(/apps/)).toBeNull();
  });

  it('labels the effective version when no scoped alternatives are available', async () => {
    render(<ApiVersionInfo selected="apps/v2beta2" versions={[]} wildcard />);
    expect(screen.getByText('API Version: apps/v2beta2 · Beta')).toBeVisible();
    await userEvent.click(screen.getByRole('button', { name: 'Why this version?' }));
    expect(screen.getByText(/registry data/)).toBeVisible();
    expect(screen.queryByRole('list')).toBeNull();
  });

  it.each([undefined, null, '', '  '])('omits missing selection %s', (selected) => {
    const { container } = render(<ApiVersionInfo {...props} selected={selected} />);
    expect(container).toBeEmptyDOMElement();
  });
});

it('keeps the disclosure open across unchanged renders and resets it for another model', async () => {
  const versions = ['v1', 'v2'];
  const form = (name: string, registrantId = 'a', apiVersion = 'v2') => (
    <LazyComponentForm
      component={virtualService({ apiVersion, model: { ...istioModel, name, registrantId } })}
      versions={versions}
    />
  );
  getMeshModelComponent.mockReset().mockImplementation(async (name, _kind, _version, api) => ({
    components: [{ component: { schema: { title: name + '/' + api } } }],
  }));
  const { rerender } = render(form('first'));
  await expand();
  const input = await screen.findByPlaceholderText('first/v2');
  await userEvent.type(input, 'keep');
  const button = () => screen.getByRole('button', { name: 'Why this version?' });
  await userEvent.click(button());
  rerender(form('first'));
  expect(button()).toHaveAttribute('aria-expanded', 'true');
  expect(screen.getByRole('textbox')).toHaveValue('keep');
  expect(getMeshModelComponent).toHaveBeenCalledTimes(1);
  rerender(form('first', 'b'));
  expect(screen.queryByRole('textbox')).toBeNull();
  await expand();
  expect(await screen.findByPlaceholderText('first/v2')).toHaveValue('');
  expect(button()).toHaveAttribute('aria-expanded', 'false');
  await userEvent.click(button());
  rerender(form('second', 'b', 'v1'));
  expect(screen.queryByRole('textbox')).toBeNull();
  await expand();
  expect(await screen.findByPlaceholderText('second/v1')).toBeVisible();
  expect(screen.getByText('API Version: v1')).toBeVisible();
  expect(button()).toHaveAttribute('aria-expanded', 'false');
  expect(getMeshModelComponent).toHaveBeenCalledTimes(3);
});

it('keeps a selection from another registrant out of the local version list', async () => {
  const entry = (registrantId: string, version: string) => ({
    component: { kind: 'Deployment', version },
    model: { name: 'kubernetes', registrantId, model: { version: '1' } },
  });
  const groups = getProcessedComponentsData([entry('a', 'apps/v1'), entry('b', 'apps/v2')]);
  const group = groups.find((item) => item.version === '1');
  const definition = group.components.find((item) => item.model.registrantId === 'a');
  const selected = definition.apiVersion || definition.component.version;
  const versions = group.versionsFor(definition);
  const details = describeApiVersions(selected, versions, false);
  expect(selected).toBe('apps/v2');
  expect(versions).toEqual(['apps/v1']);
  render(<ApiVersionInfo selected={selected} versions={versions} wildcard={false} />);
  expect(screen.getByText('API Version: apps/v2 · Stable')).toBeVisible();
  await userEvent.click(screen.getByRole('button', { name: 'Why this version?' }));
  expect
    .soft(screen.getAllByRole('listitem').map((item) => item.textContent))
    .toEqual(['apps/v1 — Stable']);
  expect.soft(details.options.map((option) => option.version)).toEqual(versions);
  expect(details.reason).toMatch(/registry data/);
  expect(screen.getByText(details.reason)).toBeVisible();
});

describe('LazyComponentForm schema fetch error notifications', () => {
  beforeEach(() => {
    getMeshModelComponent.mockReset();
    notify.mockReset();
  });

  it('surfaces a string rejection instead of "error getting schema: undefined"', async () => {
    getMeshModelComponent.mockRejectedValue('Server Error');

    render(<LazyComponentForm component={virtualService()} />);
    await expand();

    await waitFor(() =>
      expect(notify).toHaveBeenCalledWith({
        message: 'error getting schema: Server Error',
        event_type: expect.objectContaining({ type: 'error' }),
      }),
    );
  });

  it.each([
    [
      'MeshKit error',
      {
        error: 'could not get meshmodel entities',
        code: 'meshery-server-1106',
        severity: 'ALERT',
        probableCause: ['The registry datastore could not be read'],
        suggestedRemediation: ['Check that the Meshery datastore is reachable and not locked'],
        longDescription: ['database is locked'],
      },
      'error getting schema: **could not get meshmodel entities**\n\n*Try:*\n- Check that the Meshery datastore is reachable and not locked\n\n`meshery-server-1106`',
    ],
    [
      'error without MeshKit metadata',
      { error: 'database is locked' },
      'error getting schema: database is locked',
    ],
  ])('decodes the serialized server body of a %s', async (_label, body, message) => {
    getMeshModelComponent.mockRejectedValue(`${JSON.stringify(body)}\n`);

    render(<LazyComponentForm component={virtualService()} />);
    await expand();

    await waitFor(() =>
      expect(notify).toHaveBeenCalledWith({
        message,
        event_type: expect.objectContaining({ type: 'error' }),
      }),
    );
  });

  it('surfaces a plain API error object reason without [object Object] details', async () => {
    getMeshModelComponent.mockRejectedValue({
      status: 500,
      data: { message: 'database unavailable' },
    });

    render(<LazyComponentForm component={virtualService()} />);
    await expand();

    await waitFor(() =>
      expect(notify).toHaveBeenCalledWith({
        message: 'error getting schema: database unavailable',
        event_type: expect.objectContaining({ type: 'error' }),
      }),
    );
  });

  it('surfaces a standard Error message', async () => {
    getMeshModelComponent.mockResolvedValue({ components: [] });

    render(<LazyComponentForm component={virtualService()} />);
    await expand();

    await waitFor(() =>
      expect(notify).toHaveBeenCalledWith({
        message: 'error getting schema: found null in component definition',
        event_type: expect.objectContaining({ type: 'error' }),
      }),
    );
  });

  it.each([
    ['null', null],
    ['undefined', undefined],
    ['empty object', {}],
    ['exact context match', 'error getting schema'],
  ])('falls back safely without duplicate prefix for %s', async (_label, rejected) => {
    getMeshModelComponent.mockRejectedValue(rejected);

    render(<LazyComponentForm component={virtualService()} />);
    await expand();

    await waitFor(() =>
      expect(notify).toHaveBeenCalledWith({
        message: 'error getting schema',
        event_type: expect.objectContaining({ type: 'error' }),
      }),
    );
  });

  it('preserves MeshKit error markdown with context', async () => {
    getMeshModelComponent.mockRejectedValue({
      status: 500,
      meshkit: {
        message: 'Unable to fetch schema',
        code: 'meshery-server-1002',
        suggestedRemediation: ['Retry the request'],
      },
    });

    render(<LazyComponentForm component={virtualService()} />);
    await expand();

    await waitFor(() =>
      expect(notify).toHaveBeenCalledWith({
        message:
          'error getting schema: **Unable to fetch schema**\n\n*Try:*\n- Retry the request\n\n`meshery-server-1002`',
        event_type: expect.objectContaining({ type: 'error' }),
      }),
    );
  });
});
