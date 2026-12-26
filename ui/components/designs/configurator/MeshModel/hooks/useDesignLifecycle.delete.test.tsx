import { act, renderHook } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import useDesignLifecycle from './useDesignLifecycle';

const { remove, fetchDesign, save } = vi.hoisted(() => ({
  remove: vi.fn(),
  fetchDesign: vi.fn(),
  save: vi.fn(),
}));

vi.mock('@/rtk-query/design', () => ({
  useUpdatePatternFileMutation: () => [save],
  useDeletePatternFileMutation: () => [remove],
  useLazyGetDesignQuery: () => [fetchDesign],
}));

vi.mock('../../../../../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify: vi.fn() }),
}));

async function startDelete() {
  let resolve!: () => void;
  const pending = new Promise<void>((done) => {
    resolve = done;
  });
  remove.mockReturnValue({ unwrap: () => pending });
  const { result } = renderHook(() => useDesignLifecycle());
  async function load(id: string) {
    fetchDesign.mockReturnValue({
      unwrap: async () => ({ patternFile: `name: ${id}\ncomponents: []` }),
    });
    await act(async () => result.current.loadDesign(id));
  }

  await load('alpha');
  const deletion = result.current.designDelete();
  expect(remove).toHaveBeenLastCalledWith({ id: 'alpha' });
  const finish = () =>
    act(async () => {
      resolve();
      await deletion;
    });
  return { result, load, finish };
}

describe('Design Configurator deletion', () => {
  it('resets the editor when the deleted design is still active', async () => {
    const { result, finish } = await startDelete();
    await finish();
    expect(result.current.designId).toBeUndefined();
    expect(result.current.designJson.name).toBe('Untitled Design');
  });

  it('keeps a newly saved copy when the original delete completes', async () => {
    const { result, finish } = await startDelete();
    save.mockReturnValue({ unwrap: async () => [{ id: 'copy' }] });
    act(() => result.current.updateDesignName('Saved copy'));
    await act(async () => {
      result.current.designSave();
    });
    expect(result.current.designId).toBe('copy');
    await finish();
    expect(result.current.designId).toBe('copy');
    expect(result.current.designJson.name).toBe('Saved copy');
  });

  it.each(['unchanged', 'edited', 'reopened'])(
    'preserves the new editing session after an earlier delete resolves (%s)',
    async (scenario) => {
      const { result, load, finish } = await startDelete();
      await load('bravo');
      if (scenario === 'reopened') await load('alpha');
      if (scenario !== 'unchanged') {
        act(() => result.current.updateDesignName('Unsaved changes'));
      }
      const { designId, designJson, designYaml } = result.current;
      expect(designId).toBe(scenario === 'reopened' ? 'alpha' : 'bravo');
      await finish();
      expect(result.current.designId).toBe(designId);
      expect(result.current.designJson).toEqual(designJson);
      expect(result.current.designYaml).toBe(designYaml);
    },
  );
});
