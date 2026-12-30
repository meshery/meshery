import { act, renderHook } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { EVENT_TYPES } from '../../../../../lib/event-types';
import useDesignLifecycle from './useDesignLifecycle';

const { fetchDesign, notify, remove, save } = vi.hoisted(() => ({
  fetchDesign: vi.fn(),
  notify: vi.fn(),
  remove: vi.fn(),
  save: vi.fn(),
}));

vi.mock('@/rtk-query/design', () => ({
  useUpdatePatternFileMutation: () => [save],
  useDeletePatternFileMutation: () => [remove],
  useLazyGetDesignQuery: () => [fetchDesign],
}));

vi.mock('../../../../../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify }),
}));

const untitledDesign = {
  name: 'Untitled Design',
  components: [],
  schemaVersion: 'designs.meshery.io/v1beta1',
};

type Lifecycle = ReturnType<typeof useDesignLifecycle>;

function expectedDesign(name: string) {
  return { name, components: [] };
}

async function renderLifecycle() {
  const rendered = renderHook(() => useDesignLifecycle());
  const { result } = rendered;

  async function load(id: string, name = id) {
    fetchDesign.mockReturnValue({
      unwrap: async () => ({ patternFile: `id: ${id}\nname: ${name}\ncomponents: []` }),
    });
    await act(async () => result.current.loadDesign(id));
  }

  return { ...rendered, load };
}

function startDelete(result: { current: Lifecycle }) {
  let resolve!: () => void;
  const pending = new Promise<void>((done) => {
    resolve = done;
  });
  remove.mockReturnValue({ unwrap: () => pending });
  let deletion!: Promise<void>;
  act(() => {
    deletion = result.current.designDelete();
  });
  const finish = () =>
    act(async () => {
      resolve();
      await deletion;
    });
  return { finish };
}

function startSave(result: { current: Lifecycle }, name = 'Saved copy') {
  let resolve!: (value: { id: string }[]) => void;
  let reject!: (reason: Error) => void;
  const pending = new Promise<{ id: string }[]>((done, fail) => {
    resolve = done;
    reject = fail;
  });
  save.mockReturnValue({ unwrap: () => pending });
  act(() => {
    result.current.updateDesignName(name);
  });
  act(() => {
    result.current.designSave();
  });
  return { pending, reject, resolve };
}

function startLoad(result: { current: Lifecycle }, id: string) {
  let resolve!: (value: { patternFile: string }) => void;
  let reject!: (reason: Error) => void;
  const pending = new Promise<{ patternFile: string }>((done, fail) => {
    resolve = done;
    reject = fail;
  });
  fetchDesign.mockReturnValueOnce({ unwrap: () => pending });
  let loading!: Promise<void>;
  act(() => {
    loading = result.current.loadDesign(id);
  });
  return { id, loading, pending, reject, resolve };
}

async function resolveSave(saving: ReturnType<typeof startSave>) {
  await act(async () => {
    saving.resolve([{ id: 'copy' }]);
    await saving.pending;
  });
}

async function resolveLoad(loading: ReturnType<typeof startLoad>, name = loading.id) {
  await act(async () => {
    loading.resolve({ patternFile: `id: ${loading.id}\nname: ${name}\ncomponents: []` });
    await loading.loading;
  });
}

async function rejectLoad(loading: ReturnType<typeof startLoad>) {
  await act(async () => {
    loading.reject(new Error('load failed'));
    await loading.loading;
  });
}

beforeEach(() => {
  vi.clearAllMocks();
});

describe('Design Configurator deletion', () => {
  it('resets the editor when the deleted design is still active', async () => {
    const { load, result } = await renderLifecycle();
    await load('alpha', 'Alpha');
    const deletion = startDelete(result);

    expect(remove).toHaveBeenLastCalledWith({ id: 'alpha' });
    await deletion.finish();

    expect(result.current.designId).toBeUndefined();
    expect(result.current.designJson).toEqual(untitledDesign);
  });

  it.each(['designSave', 'designDelete', 'designUpdate'] as const)(
    'locks all mutations synchronously during %s, even before a render',
    async (first) => {
      const { load, result } = await renderLifecycle();
      await load('alpha');
      let finish!: () => void;
      const pending = new Promise<{ id: string }[]>((resolve) => {
        finish = () => resolve([{ id: 'alpha' }]);
      });
      const trigger = { unwrap: () => pending };
      save.mockReturnValue(trigger);
      remove.mockReturnValue(trigger);
      act(() => {
        void result.current[first]();
        void result.current.designSave();
        void result.current.designUpdate();
        void result.current.designDelete();
      });
      expect(save).toHaveBeenCalledTimes(first === 'designDelete' ? 0 : 1);
      expect(remove).toHaveBeenCalledTimes(first === 'designDelete' ? 1 : 0);
      expect(result.current.isMutating).toBe(true);
      await act(async () => {
        finish();
        await pending;
      });
      expect(result.current.isMutating).toBe(false);
      if (first === 'designDelete') {
        expect(result.current.designId).toBeUndefined();
      } else {
        expect(result.current.designId).toBe('alpha');
      }
    },
  );

  it('blocks Save As during deletion, then allows saving the edited draft without the deleted ID', async () => {
    const { load, result } = await renderLifecycle();
    await load('alpha');
    const deletion = startDelete(result);
    act(() => result.current.updateDesignName('New draft'));
    await act(async () => {
      await result.current.designSave();
    });
    expect(save).not.toHaveBeenCalled();
    await deletion.finish();
    expect(result.current.designJson).toEqual(expectedDesign('New draft'));
    const saving = startSave(result, 'New draft');
    expect(save.mock.calls[0][0].updateBody.id).toBeUndefined();
    await resolveSave(saving);
    expect(result.current.designId).toBe('copy');
  });

  it('blocks deletion until a same-ID Save As finishes, then permits deletion', async () => {
    const { load, result } = await renderLifecycle();
    await load('alpha');
    const saving = startSave(result);
    expect(save.mock.lastCall?.[0].updateBody.id).toBeUndefined();
    expect(save.mock.lastCall?.[0].updateBody.design_file).toEqual(expectedDesign('Saved copy'));
    await act(async () => {
      await result.current.designDelete();
    });
    expect(remove).not.toHaveBeenCalled();
    await act(async () => {
      saving.resolve([{ id: 'alpha' }]);
      await saving.pending;
    });
    expect(result.current.designId).toBe('alpha');
    const deletion = startDelete(result);
    expect(remove).toHaveBeenCalledWith({ id: 'alpha' });
    await deletion.finish();
    expect(result.current.designId).toBeUndefined();
    expect(result.current.designJson).toEqual(untitledDesign);
  });

  it('ignores a same-ID load received after a successful delete', async () => {
    const { load, result } = await renderLifecycle();
    await load('alpha');
    const deletion = startDelete(result);
    const loading = startLoad(result, 'alpha');
    await deletion.finish();
    await resolveLoad(loading);
    expect(result.current.designId).toBeUndefined();
    expect(result.current.designJson).toEqual(untitledDesign);
  });

  it('allows a different pending load to finish after delete', async () => {
    const { load, result } = await renderLifecycle();
    await load('alpha');
    const deletion = startDelete(result);
    const loading = startLoad(result, 'bravo');
    await deletion.finish();
    await resolveLoad(loading);
    expect(result.current.designId).toBe('bravo');
    expect(result.current.designJson.name).toBe('bravo');
  });

  it.each(['succeeds', 'fails'])(
    'keeps navigation current when Save As %s during loading',
    async (outcome) => {
      const { load, result } = await renderLifecycle();
      await load('alpha');
      const loading = startLoad(result, 'bravo');
      const saving = startSave(result);
      if (outcome === 'succeeds') await resolveSave(saving);
      else
        await act(async () => {
          saving.reject(new Error('save failed'));
          await saving.pending.catch(() => undefined);
        });
      expect(result.current.isMutating).toBe(false);
      await resolveLoad(loading);
      expect(result.current.designId).toBe('bravo');
      expect(result.current.designJson.name).toBe('bravo');
    },
  );

  it('keeps the current design and unlocks after a failed delete', async () => {
    const { load, result } = await renderLifecycle();
    await load('alpha');
    remove.mockReturnValue({
      unwrap: async () => {
        throw new Error('failed');
      },
    });
    await act(async () => {
      await result.current.designDelete();
    });
    expect(result.current.designId).toBe('alpha');
    expect(result.current.isMutating).toBe(false);
    await resolveSave(startSave(result));
    expect(result.current.designId).toBe('copy');
  });

  it('does not bind a stale Save As response to a later loaded design', async () => {
    const { load, result } = await renderLifecycle();
    await load('alpha', 'Alpha');
    const saving = startSave(result, 'Saved copy');

    await load('bravo', 'Bravo');
    await resolveSave(saving);
    expect(notify).toHaveBeenCalledWith({
      message: '"Saved copy" saved',
      event_type: EVENT_TYPES.SUCCESS,
    });

    expect(result.current.designId).toBe('bravo');
    expect(result.current.designJson).toEqual({ id: 'bravo', ...expectedDesign('Bravo') });
  });

  it('targets the saved copy on Update when navigation fails', async () => {
    const { load, result } = await renderLifecycle();
    await load('alpha', 'Alpha');
    const saving = startSave(result, 'Saved copy');
    const loading = startLoad(result, 'bravo');

    await resolveSave(saving);
    await rejectLoad(loading);

    expect(result.current.designId).toBe('copy');
    expect(result.current.designJson.name).toBe('Saved copy');
    await act(async () => {
      await result.current.designUpdate();
    });
    expect(save.mock.lastCall?.[0].updateBody.id).toBe('copy');
    expect(save.mock.lastCall?.[0].updateBody.design_file.id).not.toBe('alpha');
  });

  it('keeps the most recently requested design when loads complete out of order', async () => {
    const { result } = await renderLifecycle();
    const bravo = startLoad(result, 'bravo');
    const charlie = startLoad(result, 'charlie');

    await resolveLoad(charlie, 'Charlie');
    await resolveLoad(bravo, 'Bravo');

    expect(result.current.designId).toBe('charlie');
    expect(result.current.designJson).toEqual({ id: 'charlie', ...expectedDesign('Charlie') });
  });

  it('preserves a same-ID reopen while detaching the deleted identity', async () => {
    const { load, result } = await renderLifecycle();
    await load('alpha', 'Alpha');
    const deletion = startDelete(result);

    await load('alpha', 'Reopened Alpha');
    await deletion.finish();

    expect(result.current.designId).toBeUndefined();
    expect(result.current.designJson).toEqual(expectedDesign('Reopened Alpha'));
  });

  it('names the deleted design in its completion notification', async () => {
    const { load, result } = await renderLifecycle();
    await load('alpha', 'Alpha');
    const deletion = startDelete(result);

    await load('bravo', 'Bravo');
    await deletion.finish();

    expect(notify).toHaveBeenCalledWith({
      message: 'Design "Alpha" Deleted',
      event_type: EVENT_TYPES.SUCCESS,
    });
    expect(result.current.designId).toBe('bravo');
    expect(result.current.designJson).toEqual({ id: 'bravo', ...expectedDesign('Bravo') });
  });
});

describe('Additional overlap scenarios', () => {
  it('preserves a renamed draft after its delete starts', async () => {
    const { load, result } = await renderLifecycle();
    await load('alpha', 'Alpha');
    const deletion = startDelete(result);
    act(() => result.current.updateDesignName('Renamed Alpha'));

    await deletion.finish();

    expect(result.current.designId).toBeUndefined();
    expect(result.current.designJson).toEqual(expectedDesign('Renamed Alpha'));
  });

  it('preserves settings-form edits after their delete starts', async () => {
    const { load, result } = await renderLifecycle();
    await load('alpha', 'Alpha');
    const deletion = startDelete(result);
    act(() => {
      result.current.onSettingsChange(
        {
          component: {
            kind: 'VirtualService',
            version: 'networking.istio.io/v1alpha3',
          },
          schemaVersion: 'components.meshery.io/v1beta1',
          version: 'v1.0.0',
          model: {
            name: 'istio-base',
            registrant: { kind: 'github' },
            version: 'v1.0.0',
            category: { name: 'Cloud Native Network' },
          },
        },
        { current: { referKey: 'reviews' } },
      )({ name: 'Reviews', namespace: 'default', labels: {}, annotations: {}, spec: {} });
    });

    await deletion.finish();

    expect(result.current.designId).toBeUndefined();
    expect(result.current.designJson).toEqual({
      name: 'Alpha',
      components: [
        {
          id: 'reviews',
          schemaVersion: 'components.meshery.io/v1beta1',
          version: 'v1.0.0',
          component: {
            kind: 'VirtualService',
            version: 'networking.istio.io/v1alpha3',
          },
          displayName: 'Reviews',
          model: {
            name: 'istio-base',
            registrant: { kind: 'github' },
            version: 'v1.0.0',
            category: { name: 'Cloud Native Network' },
          },
          configuration: {
            metadata: {
              labels: {},
              annotations: {},
              namespace: 'default',
            },
            spec: {},
          },
        },
      ],
    });
  });

  it('preserves unfinished YAML entered after its delete starts', async () => {
    const { load, result } = await renderLifecycle();
    await load('alpha', 'Alpha');
    const deletion = startDelete(result);
    const yamlData = 'id: alpha\nname: Edited Alpha\ncomponents: [';
    act(() => result.current.updateDesignData({ yamlData }));

    await deletion.finish();

    expect(result.current.designId).toBeUndefined();
    expect(result.current.designJson).toEqual(expectedDesign('Alpha'));
    expect(result.current.designYaml).toBe(yamlData);
  });

  it('retains raw invalid YAML in a reopened editing session while detaching its deleted ID', async () => {
    const { load, result } = await renderLifecycle();
    await load('alpha', 'Alpha');
    const deletion = startDelete(result);
    await load('alpha', 'Reopened Alpha');
    const yamlData = 'id: alpha\nname: Reopened Alpha\n# work in progress\ncomponents: [';
    act(() => result.current.updateDesignData({ yamlData }));
    expect(result.current.designYaml).toBe(yamlData);
    await deletion.finish();
    expect(result.current.designId).toBeUndefined();
    expect(result.current.designJson).toEqual(expectedDesign('Reopened Alpha'));
    expect(result.current.designYaml).toBe(yamlData);
    const finishedYaml = yamlData + ']';
    act(() => result.current.updateDesignData({ yamlData: finishedYaml }));
    expect(result.current.designYaml).toBe(finishedYaml);
    expect(result.current.designJson).toEqual(expectedDesign('Reopened Alpha'));
    save.mockReturnValue({ unwrap: async () => [{ id: 'copy' }] });
    await act(async () => {
      result.current.designSave();
    });
    expect(save).toHaveBeenCalledWith({
      updateBody: {
        id: undefined,
        name: 'Reopened Alpha',
        design_file: expectedDesign('Reopened Alpha'),
      },
    });
  });

  it('preserves another loaded design and its unfinished YAML after deletion', async () => {
    const { load, result } = await renderLifecycle();
    await load('alpha', 'Alpha');
    const deletion = startDelete(result);
    await load('bravo', 'Bravo');
    const yamlData = 'id: bravo\nname: Bravo\n# work in progress\ncomponents: [';
    act(() => result.current.updateDesignData({ yamlData }));

    await deletion.finish();

    expect(result.current.designId).toBe('bravo');
    expect(result.current.designJson).toEqual({ id: 'bravo', ...expectedDesign('Bravo') });
    expect(result.current.designYaml).toBe(yamlData);
  });

  it('keeps a replacement and its name edit while the earlier delete completes', async () => {
    const { load, result } = await renderLifecycle();
    await load('alpha');
    const deletion = startDelete(result);
    await load('bravo');
    act(() => result.current.updateDesignName('Unsaved changes'));
    await deletion.finish();
    expect(result.current.designId).toBe('bravo');
    expect(result.current.designJson).toEqual({
      id: 'bravo',
      ...expectedDesign('Unsaved changes'),
    });
    expect(result.current.designYaml).toContain('name: Unsaved changes');
  });

  it.each([
    ['deleting a saved copy', 'copy'],
    ['renaming the retained draft', 'alpha'],
  ])('keeps restored YAML unbound after %s', async (_, id) => {
    const { load, result } = await renderLifecycle();
    await load('alpha');
    if (id === 'copy') await resolveSave(startSave(result));
    const deletion = startDelete(result);
    expect(remove).toHaveBeenLastCalledWith({ id });
    const yamlData = `id: ${id}\nname: Draft\ncomponents: [`;
    act(() => result.current.updateDesignData({ yamlData }));
    await deletion.finish();
    expect(result.current.designYaml).toBe(yamlData);
    if (id === 'alpha') act(() => result.current.updateDesignName('Renamed'));
    act(() => result.current.updateDesignData({ yamlData: yamlData + ']' }));
    expect(result.current.designId).toBeUndefined();
    expect(result.current.designJson).toStrictEqual(expectedDesign('Draft'));
    save.mockReturnValue({ unwrap: async () => [{ id: 'fresh' }] });
    await act(async () => {
      await result.current.designSave();
    });
    expect(save).toHaveBeenLastCalledWith({
      updateBody: { id: undefined, name: 'Draft', design_file: expectedDesign('Draft') },
    });
    expect(result.current.designId).toBe('fresh');
  });

  it('keeps top-level identity bound to the open document across successive copies and another open', async () => {
    const { load, result } = await renderLifecycle();
    await load('alpha');
    await resolveSave(startSave(result));
    const saving = startSave(result, 'Second copy');
    await act(async () => {
      saving.resolve([{ id: 'second' }]);
      await saving.pending;
    });
    for (const id of ['alpha', 'copy', 'unrelated']) {
      const yamlData = `id: ${id}\nname: Draft\ncomponents: []`;
      act(() => result.current.updateDesignData({ yamlData }));
      expect(result.current.designJson).toEqual({ ...expectedDesign('Draft'), id: 'second' });
      expect(result.current.designYaml).toBe(yamlData);
    }
    await load('bravo');
    const importedYaml = 'id: alpha\nname: Imported\ncomponents: []';
    act(() => result.current.updateDesignData({ yamlData: importedYaml }));
    expect(result.current.designJson).toEqual({ id: 'bravo', ...expectedDesign('Imported') });
    expect(result.current.designYaml).toBe(importedYaml);
  });
});

describe('UUID equivalence and single-owner document identity', () => {
  const UUID_A_LOWER = '550e8400-e29b-41d4-a716-446655440000';
  const UUID_A_UPPER = '550E8400-E29B-41D4-A716-446655440000';
  const UUID_A_MIXED = '550E8400-e29b-41D4-a716-446655440000';
  const UUID_B_LOWER = '660e8400-e29b-41d4-a716-446655440000';

  it('detaches a same-UUID reopen that uses a different letter case', async () => {
    const { load, result } = await renderLifecycle();
    await load(UUID_A_LOWER, 'Alpha');
    const deletion = startDelete(result);

    await load(UUID_A_UPPER, 'Reopened Alpha');
    await deletion.finish();

    expect(result.current.designId).toBeUndefined();
    expect(result.current.designJson).toEqual(expectedDesign('Reopened Alpha'));
    save.mockReturnValueOnce({ unwrap: async () => [{ id: UUID_B_LOWER }] });
    await act(async () => {
      await result.current.designSave();
    });
    expect(save).toHaveBeenLastCalledWith({
      updateBody: {
        id: undefined,
        name: 'Reopened Alpha',
        design_file: expectedDesign('Reopened Alpha'),
      },
    });
  });

  it('detaches embedded YAML UUID matching the deleted route UUID in another case', async () => {
    const { load, result } = await renderLifecycle();
    await load(UUID_A_LOWER, 'Alpha');
    const deletion = startDelete(result);
    const yamlData = `id: ${UUID_A_MIXED}\nname: Edited Alpha\ncomponents: []`;
    act(() => result.current.updateDesignData({ yamlData }));

    await deletion.finish();

    expect(result.current.designId).toBeUndefined();
    expect(result.current.designJson).toEqual(expectedDesign('Edited Alpha'));
    expect(result.current.designYaml).toBe(yamlData);
    save.mockReturnValueOnce({ unwrap: async () => [{ id: UUID_B_LOWER }] });
    await act(async () => {
      await result.current.designSave();
    });
    expect(save).toHaveBeenLastCalledWith({
      updateBody: {
        id: undefined,
        name: 'Edited Alpha',
        design_file: expectedDesign('Edited Alpha'),
      },
    });
  });

  it('ignores a pending load of a deleted UUID even when letter case differs', async () => {
    const { load, result } = await renderLifecycle();
    await load(UUID_A_LOWER, 'Alpha');
    const deletion = startDelete(result);
    const loading = startLoad(result, UUID_A_UPPER);

    await deletion.finish();
    await resolveLoad(loading, 'Stale Alpha');

    expect(result.current.designId).toBeUndefined();
    expect(result.current.designJson).toEqual(untitledDesign);
  });

  it('preserves case sensitivity for non-UUID identifiers on reopen', async () => {
    const { load, result } = await renderLifecycle();
    await load('alpha', 'Lower');
    const deletion = startDelete(result);

    await load('Alpha', 'Upper');
    await deletion.finish();

    expect(result.current.designId).toBe('Alpha');
    expect(result.current.designJson).toEqual({ id: 'Alpha', ...expectedDesign('Upper') });
  });

  it.each([
    ['valid YAML edited before delete finishes', false],
    ['unfinished YAML completed after delete finishes', true],
  ])(
    'prevents a different embedded UUID from targeting another design on Save (%s)',
    async (_label, finishAfterDelete) => {
      const { load, result } = await renderLifecycle();
      await load(UUID_A_LOWER, 'Alpha');
      const deletion = startDelete(result);
      const validYaml = [
        `id: ${UUID_B_LOWER}`,
        'name: Copied Draft',
        'components:',
        '  - id: comp-1',
        '    displayName: Web',
        'relationships:',
        '  - id: rel-1',
      ].join('\n');
      const pendingYaml = validYaml + '\n    selectors: [';
      act(() =>
        result.current.updateDesignData({ yamlData: finishAfterDelete ? pendingYaml : validYaml }),
      );

      await deletion.finish();

      if (finishAfterDelete) {
        act(() => result.current.updateDesignData({ yamlData: validYaml }));
      }

      const expectedNested = {
        name: 'Copied Draft',
        components: [{ id: 'comp-1', displayName: 'Web' }],
        relationships: [{ id: 'rel-1' }],
      };
      expect(result.current.designId).toBeUndefined();
      expect(result.current.designJson).toStrictEqual(expectedNested);
      save.mockReturnValueOnce({ unwrap: async () => [{ id: 'fresh-id' }] });
      await act(async () => {
        await result.current.designSave();
      });
      expect(save).toHaveBeenLastCalledWith({
        updateBody: {
          id: undefined,
          name: 'Copied Draft',
          design_file: expectedNested,
        },
      });
    },
  );

  it('strips top-level ID from YAML pasted into a fresh unsaved draft while keeping nested IDs', async () => {
    const { result } = await renderLifecycle();
    const yamlData = [
      `id: ${UUID_B_LOWER}`,
      'name: Pasted Draft',
      'components:',
      '  - id: comp-1',
      'relationships:',
      '  - id: rel-1',
    ].join('\n');
    act(() => result.current.updateDesignData({ yamlData }));

    const expected = {
      name: 'Pasted Draft',
      components: [{ id: 'comp-1' }],
      relationships: [{ id: 'rel-1' }],
    };
    expect(result.current.designId).toBeUndefined();
    expect(result.current.designJson).toStrictEqual(expected);
    expect(result.current.designYaml).toBe(yamlData);
    save.mockReturnValueOnce({ unwrap: async () => [{ id: 'new-id' }] });
    await act(async () => {
      await result.current.designSave();
    });
    expect(save).toHaveBeenLastCalledWith({
      updateBody: {
        id: undefined,
        name: 'Pasted Draft',
        design_file: expected,
      },
    });
  });

  it('omits top-level ID on Save as New File while keeping Update bound to the open design', async () => {
    const { load, result } = await renderLifecycle();
    await load(UUID_A_LOWER, 'Alpha');
    const yamlData = [
      `id: ${UUID_B_LOWER}`,
      'name: Alpha Copy',
      'components:',
      '  - id: comp-1',
      'relationships:',
      '  - id: rel-1',
    ].join('\n');
    act(() => result.current.updateDesignData({ yamlData }));

    const expectedCopy = {
      name: 'Alpha Copy',
      components: [{ id: 'comp-1' }],
      relationships: [{ id: 'rel-1' }],
    };
    save.mockReturnValueOnce({ unwrap: async () => [{ id: 'new-copy-id' }] });
    await act(async () => {
      await result.current.designSave();
    });
    expect(save).toHaveBeenLastCalledWith({
      updateBody: {
        id: undefined,
        name: 'Alpha Copy',
        design_file: expectedCopy,
      },
    });
    expect(result.current.designId).toBe('new-copy-id');

    save.mockReturnValueOnce({ unwrap: async () => [{ id: 'new-copy-id' }] });
    await act(async () => {
      await result.current.designUpdate();
    });
    expect(save).toHaveBeenLastCalledWith({
      updateBody: {
        id: 'new-copy-id',
        name: 'Alpha Copy',
        design_file: { id: 'new-copy-id', ...expectedCopy },
      },
    });
  });

  it('keeps top-level ID aligned even if updateDesignData runs in the same tick as delete completion', async () => {
    const { load, result } = await renderLifecycle();
    await load(UUID_A_LOWER, 'Alpha');
    let resolveDelete!: () => void;
    const pendingDelete = new Promise<void>((done) => {
      resolveDelete = done;
    });
    remove.mockReturnValueOnce({ unwrap: () => pendingDelete });
    let deletion!: Promise<void>;
    act(() => {
      deletion = result.current.designDelete();
      result.current.updateDesignName('Edited Alpha');
    });
    await act(async () => {
      resolveDelete();
      await deletion;
      result.current.updateDesignData({
        yamlData: `id: ${UUID_A_LOWER}\nname: Restored\ncomponents: []`,
      });
    });
    expect(result.current.designId).toBeUndefined();
    expect(result.current.designJson).toStrictEqual(expectedDesign('Restored'));
  });
});
