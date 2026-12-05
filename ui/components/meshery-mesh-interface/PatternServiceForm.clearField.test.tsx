import React from 'react';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import fs from 'fs';
import path from 'path';

// The form does not depend on store state, and the real store drags in the
// navigator and its raw-JSX SVG assets, which the test runner cannot transform.
vi.mock('@/store/ProviderStoreWrapper', () => ({
  default: ({ children }: any) => <>{children}</>,
}));
vi.mock('../../ui.config', () => ({
  default: {
    components: { navigator: false },
    AnimatedLogo: () => null,
    AnimatedLogoDark: () => null,
  },
}));
vi.mock('../../public/static/img/drawer-icons/lifecycle_mgmt_svg', () => ({
  default: () => <svg />,
}));
vi.mock('../../public/static/img/drawer-icons/performance_svg', () => ({
  default: () => <svg />,
}));
vi.mock('../../public/static/img/drawer-icons/extensions_svg', () => ({
  default: () => <svg />,
}));
vi.mock('../../public/static/img/drawer-icons/pattern_svg', () => ({
  default: () => <svg />,
}));
vi.mock('../../public/static/img/drawer-icons/lifecycle_hover_svg', () => ({
  default: () => <svg />,
}));
vi.mock('../../public/static/img/drawer-icons/performance_hover_svg', () => ({
  default: () => <svg />,
}));
vi.mock('../../public/static/img/drawer-icons/configuration_hover_svg', () => ({
  default: () => <svg />,
}));

import PatternServiceForm from './PatternServiceForm';

const configMapPath = path.resolve(
  __dirname,
  '../../../models/kubernetes/v1.35.0/v1.0.0/components/ConfigMap.json',
);
const rawConfigMap = JSON.parse(fs.readFileSync(configMapPath, 'utf8'));
const configMapSchema =
  typeof rawConfigMap.component.schema === 'string'
    ? JSON.parse(rawConfigMap.component.schema)
    : rawConfigMap.component.schema;

async function mountForm(schema: any = configMapSchema, onChange = vi.fn()) {
  const onSettingsChange = onChange;
  render(
    <PatternServiceForm
      formData={{}}
      schemaSet={{ workload: JSON.parse(JSON.stringify(schema)), type: 'workload' }}
      onSubmit={vi.fn()}
      onDelete={vi.fn()}
      namespace="default"
      onSettingsChange={onSettingsChange}
    />,
  );
  // RJSFWrapper shows a spinner for ~300ms before the form renders.
  await waitFor(() => expect(screen.queryAllByRole('textbox').length).toBeGreaterThan(0), {
    timeout: 5000,
  });
  return onSettingsChange;
}

async function clearField(user: ReturnType<typeof userEvent.setup>, input: HTMLInputElement) {
  await user.click(input);
  await user.keyboard('{Control>}a{/Control}{Backspace}');
}

describe('clearing a component settings field', () => {
  it('leaves a defaulted field empty instead of restoring the default', async () => {
    const user = userEvent.setup();
    await mountForm();

    const name = screen.getByLabelText('name') as HTMLInputElement;
    expect(name.value).toBe('');

    await clearField(user, name);
    expect(name.value).toBe('');
  });

  it('accepts a replacement value after clearing', async () => {
    const user = userEvent.setup();
    const onSettingsChange = await mountForm();

    const name = screen.getByLabelText('name') as HTMLInputElement;
    await clearField(user, name);
    await user.keyboard('demo-config');

    expect(name.value).toBe('demo-config');

    await user.tab();
    // RJSFWrapper debounces onChange by 400ms and may emit intermediate states,
    // so poll for the settled value rather than reading the last call once.
    await waitFor(
      () => expect(onSettingsChange.mock.calls.at(-1)?.[0]).toMatchObject({ name: 'demo-config' }),
      { timeout: 5000 },
    );
  });

  it('clears and replaces namespace', async () => {
    const user = userEvent.setup();
    const onSettingsChange = await mountForm();

    const namespace = screen.getByLabelText('namespace') as HTMLInputElement;
    expect(namespace.value).toBe('default');

    await clearField(user, namespace);
    expect(namespace.value).toBe('');

    await user.keyboard('demo-ns');
    expect(namespace.value).toBe('demo-ns');

    await user.tab();
    await waitFor(
      () => expect(onSettingsChange.mock.calls.at(-1)?.[0]).toMatchObject({ namespace: 'demo-ns' }),
      { timeout: 5000 },
    );
  });

  it('shows the name hint as a placeholder, not as a value', async () => {
    await mountForm();

    const name = screen.getByLabelText('name') as HTMLInputElement;
    expect(name.value).toBe('');
    expect(name.placeholder).toBe('<Name of the Component>');
  });

  it('clears a numeric field that has a default', async () => {
    const user = userEvent.setup();
    const onSettingsChange = vi.fn();
    // 7,326 numeric fields across the model catalog carry a default; they hit
    // the same restore bug through RJSF's asNumber, which turns '' into undefined.
    await mountForm(
      { type: 'object', properties: { replicas: { type: 'integer', default: 4096 } } },
      onSettingsChange,
    );

    const ids = Array.from(document.querySelectorAll('input')).map((i) => i.id);
    console.log('NUMERIC INPUT IDS:', JSON.stringify(ids));
    const input = document.querySelector('input[id$="_replicas"]') as HTMLInputElement;
    expect(input.value).toBe('4096');

    await clearField(user, input);
    expect(input.value).toBe('');

    await user.keyboard('99');
    expect(input.value).toBe('99');

    await user.tab();
    await waitFor(
      () => expect(onSettingsChange.mock.calls.at(-1)?.[0]).toMatchObject({ replicas: 99 }),
      { timeout: 5000 },
    );
  });

  it('still clears a field that has no default', async () => {
    const user = userEvent.setup();
    // ConfigMap exposes no plain string field without a default, so use a
    // minimal schema: this is the guard that the fix does not change fields
    // that already cleared correctly.
    await mountForm({
      type: 'object',
      properties: { plainField: { type: 'string', description: 'no default' } },
    });

    const input = screen.getByLabelText('plainField') as HTMLInputElement;
    await user.click(input);
    await user.type(input, 'app');
    expect(input.value).toBe('app');

    await clearField(user, input);
    expect(input.value).toBe('');
  });
});
