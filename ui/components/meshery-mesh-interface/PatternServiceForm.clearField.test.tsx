import React from 'react';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import fs from 'fs';
import path from 'path';
import { fileURLToPath } from 'node:url';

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

// The seeded model catalog carries one directory per Kubernetes release, and the
// newest one moves whenever the models are re-seeded. Resolve the fixture at run
// time instead of pinning a version, so a version bump cannot fail this test for
// a reason unrelated to field clearing.
function compareVersions(a: string, b: string): number {
  // Drop any prerelease suffix first: `Number('0-alpha')` is NaN, which would
  // make the comparison below unstable if a prerelease were ever the only match.
  const parse = (version: string) =>
    version
      .replace(/^v/, '')
      .split('-')[0]
      .split('.')
      .map((part) => Number(part) || 0);
  const left = parse(a);
  const right = parse(b);
  for (let i = 0; i < Math.max(left.length, right.length); i++) {
    const diff = (left[i] ?? 0) - (right[i] ?? 0);
    if (diff !== 0) return diff;
  }
  return 0;
}

function resolveConfigMapPath(): string {
  const modelsDir = path.resolve(
    path.dirname(fileURLToPath(import.meta.url)),
    '../../../models/kubernetes',
  );
  const expected = 'models/kubernetes/<version>/v1.0.0/components/ConfigMap.json';

  const versions = fs
    .readdirSync(modelsDir, { withFileTypes: true })
    .filter((entry) => entry.isDirectory())
    .map((entry) => entry.name)
    .filter((version) =>
      fs.existsSync(path.join(modelsDir, version, 'v1.0.0', 'components', 'ConfigMap.json')),
    );

  if (versions.length === 0) {
    throw new Error(`No Kubernetes model fixture found under ${modelsDir}. Expected ${expected}.`);
  }

  // Prefer a stable release over an alpha/beta/rc one, then take the highest
  // version, so the fixture stays deterministic across re-seeds.
  const stable = versions.filter((version) => !version.includes('-'));
  const candidates = stable.length > 0 ? stable : versions;
  const newest = candidates.sort(compareVersions)[candidates.length - 1];

  return path.join(modelsDir, newest, 'v1.0.0', 'components', 'ConfigMap.json');
}

const configMapPath = resolveConfigMapPath();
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
    const onSettingsChange = await mountForm();

    const namespace = screen.getByLabelText('namespace') as HTMLInputElement;
    expect(namespace.value).toBe('default');

    await clearField(user, namespace);
    expect(namespace.value).toBe('');

    await user.tab();
    // The cleared value must reach the emitted settings, not just the input:
    // without ui:emptyValue RJSF unsets the key and re-applies the schema
    // default, so the design would still carry `namespace: default`.
    await waitFor(
      () => expect(onSettingsChange.mock.calls.at(-1)?.[0]).toMatchObject({ namespace: '' }),
      { timeout: 5000 },
    );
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

  it('accepts a replacement value after clearing a defaulted numeric field', async () => {
    const user = userEvent.setup();
    const onSettingsChange = vi.fn();
    await mountForm(
      { type: 'object', properties: { replicas: { type: 'integer', default: 4096 } } },
      onSettingsChange,
    );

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

  it('clears a numeric field and leaves it empty', async () => {
    const user = userEvent.setup();
    const onSettingsChange = vi.fn();
    await mountForm(
      { type: 'object', properties: { replicas: { type: 'integer', default: 4096 } } },
      onSettingsChange,
    );

    const input = document.querySelector('input[id$="_replicas"]') as HTMLInputElement;
    expect(input.value).toBe('4096');

    await clearField(user, input);
    expect(input.value).toBe('');

    await user.tab();

    // The cleared value must survive into the emitted settings, not just the
    // input. RJSF's stock NumberField maps '' to undefined through `asNumber`,
    // which unsets the key so `getDefaultFormState` re-seeds it from `default` —
    // the field looks empty while the design still carries 4096. CustomNumberField
    // keeps '' in form state so the cleared value is what gets saved.
    //
    // Poll for the settled payload rather than for any call: RJSFWrapper debounces
    // onChange and may emit intermediate states, so waiting on call count alone
    // could read a value that has not settled yet.
    await waitFor(
      () => expect(onSettingsChange.mock.calls.at(-1)?.[0]).toMatchObject({ replicas: '' }),
      { timeout: 5000 },
    );
  });

  it('leaves a cleared string array item empty instead of null', async () => {
    const user = userEvent.setup();
    const onSettingsChange = vi.fn();
    await mountForm(
      {
        type: 'object',
        properties: {
          // Mirrors `capsule` / `CapsuleConfiguration` `spec.userGroups`.
          userGroups: {
            type: 'array',
            items: { type: 'string' },
            default: ['capsule.clastix.io'],
          },
        },
      },
      onSettingsChange,
    );

    const input = document.querySelector('input[id$="_userGroups_0"]') as HTMLInputElement;
    expect(input.value).toBe('capsule.clastix.io');

    await clearField(user, input);
    expect(input.value).toBe('');

    await user.tab();
    // Clearing emits undefined for the item, which ArrayField keeps as an empty
    // slot, and the design then serialises it as `null` — not a valid `string`
    // item. ui:emptyValue on the items uiSchema makes it settle on ''.
    //
    // Keep the poll shorter than the test timeout so a regression reports the
    // emitted payload (`userGroups: [null]`) instead of a generic timeout.
    await waitFor(
      () => {
        const settings = onSettingsChange.mock.calls.at(-1)?.[0];
        expect(settings).toMatchObject({ userGroups: [''] });
      },
      { timeout: 3000 },
    );
  });

  it('leaves a const string array item alone so it never becomes an invalid empty string', async () => {
    const user = userEvent.setup();
    const onSettingsChange = vi.fn();
    await mountForm(
      {
        type: 'object',
        properties: {
          userGroups: {
            type: 'array',
            items: { type: 'string', const: 'capsule.clastix.io' },
            default: ['capsule.clastix.io'],
          },
        },
      },
      onSettingsChange,
    );

    const input = document.querySelector('input[id$="_userGroups_0"]') as HTMLInputElement;
    expect(input.value).toBe('capsule.clastix.io');

    await clearField(user, input);
    expect(input.value).toBe('');

    await user.tab();
    // ui:emptyValue must not be applied to a const item: '' does not satisfy
    // the const, so the cleared slot keeps its empty sentinel (null) instead.
    await waitFor(
      () => {
        const settings = onSettingsChange.mock.calls.at(-1)?.[0];
        expect(settings).toBeDefined();
        expect(settings.userGroups?.[0] ?? null).toBeNull();
      },
      { timeout: 3000 },
    );
  });

  it('accepts a replacement value after clearing a string array item', async () => {
    const user = userEvent.setup();
    const onSettingsChange = vi.fn();
    await mountForm(
      {
        type: 'object',
        properties: {
          userGroups: {
            type: 'array',
            items: { type: 'string' },
            default: ['capsule.clastix.io'],
          },
        },
      },
      onSettingsChange,
    );

    const input = document.querySelector('input[id$="_userGroups_0"]') as HTMLInputElement;
    await clearField(user, input);
    await user.keyboard('system:masters');
    expect(input.value).toBe('system:masters');

    await user.tab();
    await waitFor(
      () =>
        expect(onSettingsChange.mock.calls.at(-1)?.[0]).toMatchObject({
          userGroups: ['system:masters'],
        }),
      { timeout: 5000 },
    );
  });

  it('omits a cleared numeric array item instead of emitting null or an empty string', async () => {
    const user = userEvent.setup();
    const onSettingsChange = vi.fn();
    await mountForm(
      {
        type: 'object',
        properties: {
          ports: {
            type: 'array',
            items: { type: 'integer' },
            default: [8080, 9090],
          },
        },
      },
      onSettingsChange,
    );

    const input = document.querySelector('input[id$="_ports_0"]') as HTMLInputElement;
    expect(input.value).toBe('8080');

    await clearField(user, input);
    expect(input.value).toBe('');

    await user.tab();
    await waitFor(
      () => {
        const settings = onSettingsChange.mock.calls.at(-1)?.[0];
        expect(settings).toMatchObject({ ports: [9090] });
        expect(settings.ports).not.toContain(null);
        expect(settings.ports).not.toContain('');
        expect(JSON.stringify(settings)).not.toContain('null');
      },
      { timeout: 3000 },
    );
  });

  it('accepts a replacement value after clearing a numeric array item', async () => {
    const user = userEvent.setup();
    const onSettingsChange = vi.fn();
    await mountForm(
      {
        type: 'object',
        properties: {
          ports: {
            type: 'array',
            items: { type: 'integer' },
            default: [8080],
          },
        },
      },
      onSettingsChange,
    );

    const input = document.querySelector('input[id$="_ports_0"]') as HTMLInputElement;
    await clearField(user, input);
    await user.keyboard('90');
    expect(input.value).toBe('90');

    await user.tab();
    await waitFor(
      () => {
        const settings = onSettingsChange.mock.calls.at(-1)?.[0];
        expect(settings).toMatchObject({ ports: [90] });
        expect(typeof settings.ports[0]).toBe('number');
      },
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
