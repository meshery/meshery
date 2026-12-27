import { expect, it } from 'vitest';
import { modelOptionLabel } from './relationshipModel';

it.each([
  [{ model: { version: 'v1' }, version: '1.0.0' }, 'Pod (v1, definition 1.0.0) · registry-id'],
  [{ version: '1.0.0' }, 'Pod (definition 1.0.0) · registry-id'],
  [{ model: { version: 'v1' } }, 'Pod (v1) · registry-id'],
  [{}, 'Pod · registry-id'],
])('labels the available registry versions for %o', (versions, label) => {
  expect(modelOptionLabel({ name: 'Pod', id: 'registry-id', ...versions })).toBe(label);
});
