import React from 'react';
import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';

vi.mock('@/rtk-query/design', () => ({
  useUpdatePatternFileMutation: () => [vi.fn()],
  useDeletePatternFileMutation: () => [vi.fn()],
  useLazyGetDesignQuery: () => [vi.fn()],
}));
vi.mock('../../../../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify: vi.fn() }),
}));
vi.mock('../../../../api/meshmodel', () => ({
  getMeshModelComponent: () =>
    Promise.resolve({
      components: [{ component: { schema: { type: 'object', properties: {} } } }],
    }),
}));
// utils pulls in the app shell and its raw-JSX SVG assets, which the test runner
// cannot transform. The settings form itself is real.
vi.mock('../../../../utils/utils', () => ({ scrollToTop: vi.fn() }));
vi.mock('../../../../utils/multi-ctx', () => ({ ctxUrl: (url: string) => url }));
vi.mock('../../../meshery-mesh-interface/PatternService', () => ({
  default: ({ formData, onChange }: any) => (
    <input
      aria-label="Name"
      defaultValue={formData.name}
      onChange={(event) => onChange({ name: event.target.value })}
    />
  ),
}));

import useDesignLifecycle from './hooks/useDesignLifecycle';
import LazyComponentForm from './LazyComponentForm';

const definition = (kind: string) => ({
  id: kind,
  displayName: kind,
  component: { kind, version: 'v1' },
  model: { name: 'kubernetes', model: { version: 'v1.30.0' } },
});
const definitions = [definition('Namespace'), definition('Service')];

function Configurator() {
  const { designJson, onSettingsChange, onDelete } = useDesignLifecycle();
  return (
    <>
      {definitions.map((component) => (
        <section key={component.id} aria-label={component.id}>
          <LazyComponentForm
            component={component}
            onSettingsChange={onSettingsChange}
            onDelete={onDelete}
          />
        </section>
      ))}
      <output>{designJson.components.map((c: any) => c.displayName).join(',')}</output>
    </>
  );
}

const form = (kind: string) => within(screen.getByRole('region', { name: kind }));

async function add(kind: string, name: string) {
  await userEvent.click(form(kind).getByText(kind));
  await userEvent.type(await form(kind).findByLabelText('Name'), name);
}

const deleteComponent = (kind: string) =>
  userEvent.click(form(kind).getByRole('button', { name: 'Delete component' }));

describe('LazyComponentForm delete', () => {
  it('removes its own component when another form was opened after it', async () => {
    render(<Configurator />);
    await add('Namespace', 'first');
    await add('Service', 'second');
    expect(screen.getByRole('status')).toHaveTextContent('first,second');

    await deleteComponent('Namespace');

    expect(screen.getByRole('status').textContent).toBe('second');
  });

  it('closes the form, and opening it again starts a new component', async () => {
    render(<Configurator />);
    await add('Namespace', 'first');

    await deleteComponent('Namespace');
    await waitFor(() => expect(form('Namespace').queryByLabelText('Name')).toBeNull());
    expect(screen.getByRole('status').textContent).toBe('');

    await add('Namespace', 'again');
    expect(screen.getByRole('status').textContent).toBe('again');
  });
});
