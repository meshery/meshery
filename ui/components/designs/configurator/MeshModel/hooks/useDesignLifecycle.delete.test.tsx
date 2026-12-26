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
  const deletion = result.current.designDelete();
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

async function resolveSave(saving: ReturnType<typeof startSave>) {
  await act(async () => {
    saving.resolve([{ id: 'copy' }]);
    await saving.pending;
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

  it('preserves a pending replacement when the original delete completes first', async () => {
    const { load, result } = await renderLifecycle();
    await load('alpha', 'Alpha');
    const deletion = startDelete(result);
    const saving = startSave(result);

    await deletion.finish();

    expect(result.current.designId).toBeUndefined();
    expect(result.current.designJson).toEqual(expectedDesign('Saved copy'));

    await resolveSave(saving);

    expect(result.current.designId).toBe('copy');
    expect(result.current.designJson).toEqual(expectedDesign('Saved copy'));
  });

  it('preserves a saved replacement when the original delete completes last', async () => {
    const { load, result } = await renderLifecycle();
    await load('alpha', 'Alpha');
    const deletion = startDelete(result);
    const saving = startSave(result);

    await resolveSave(saving);
    await deletion.finish();

    expect(result.current.designId).toBe('copy');
    expect(result.current.designJson).toEqual(expectedDesign('Saved copy'));
  });

  it('preserves a saved replacement when deletion starts after Save As', async () => {
    const { load, result } = await renderLifecycle();
    await load('alpha', 'Alpha');
    const saving = startSave(result);
    const deletion = startDelete(result);

    await resolveSave(saving);
    await deletion.finish();

    expect(result.current.designId).toBe('copy');
    expect(result.current.designJson).toEqual(expectedDesign('Saved copy'));
  });

  it('preserves a pending replacement when deletion completes before Save As', async () => {
    const { load, result } = await renderLifecycle();
    await load('alpha', 'Alpha');
    const saving = startSave(result);
    const deletion = startDelete(result);

    await deletion.finish();

    expect(result.current.designId).toBeUndefined();
    expect(result.current.designJson).toEqual(expectedDesign('Saved copy'));

    await resolveSave(saving);

    expect(result.current.designId).toBe('copy');
    expect(result.current.designJson).toEqual(expectedDesign('Saved copy'));
  });

  it('keeps replacement content after its save fails', async () => {
    const { load, result } = await renderLifecycle();
    await load('alpha', 'Alpha');
    const saving = startSave(result, 'Unsaved copy');
    const deletion = startDelete(result);

    await act(async () => {
      saving.reject(new Error('save failed'));
      await saving.pending.catch(() => undefined);
    });
    await deletion.finish();

    expect(result.current.designId).toBeUndefined();
    expect(result.current.designJson).toEqual(expectedDesign('Unsaved copy'));
  });

  it('does not bind a stale Save As response to a later loaded design', async () => {
    const { load, result } = await renderLifecycle();
    await load('alpha', 'Alpha');
    const saving = startSave(result, 'Saved copy');

    await load('bravo', 'Bravo');
    await resolveSave(saving);

    expect(result.current.designId).toBe('bravo');
    expect(result.current.designJson).toEqual({ id: 'bravo', ...expectedDesign('Bravo') });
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

  it('retains unsaved content and detaches identity if delete succeeds before Save As rejects', async () => {
    const { load, result } = await renderLifecycle();
    await load('alpha', 'Alpha');
    const deletion = startDelete(result);
    const saving = startSave(result, 'Unsaved copy');
    await deletion.finish();
    await act(async () => {
      saving.reject(new Error('save failed'));
      await saving.pending.catch(() => undefined);
    });
    expect(result.current.designId).toBeUndefined();
    expect(result.current.designJson).toEqual(expectedDesign('Unsaved copy'));
  });
});
