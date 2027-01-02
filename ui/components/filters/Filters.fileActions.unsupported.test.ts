import { beforeEach, describe, expect, it, vi } from 'vitest';

const { updateProgress } = vi.hoisted(() => ({
  updateProgress: vi.fn(),
}));

vi.mock('@/store/slices/mesheryUi', () => ({
  updateProgress: (...args: unknown[]) => updateProgress(...args),
}));

vi.mock('../../lib/event-types', () => ({
  EVENT_TYPES: {
    SUCCESS: 'SUCCESS',
    ERROR: 'ERROR',
    INFO: 'INFO',
  },
}));

vi.mock('../../utils/utils', () => ({
  getUnit8ArrayDecodedFile: (s: unknown) => `decoded:${String(s)}`,
}));

vi.mock('../../lib/trueRandom', () => ({
  trueRandom: () => 0.5,
}));

vi.mock('../../utils/Enum', () => ({
  FILE_OPS: {
    DELETE: 'DELETE',
    FILE_UPLOAD: 'FILE_UPLOAD',
    URL_UPLOAD: 'URL_UPLOAD',
    UPDATE: 'UPDATE',
  },
}));

vi.mock('../../utils/fileDownloader', () => ({
  default: vi.fn(),
}));

import { createHandleSubmit } from './Filters.fileActions';

describe('createHandleSubmit – unsupported operation type', () => {
  beforeEach(() => {
    updateProgress.mockReset();
  });

  it('returns early without starting progress or mutating for unsupported operation types', async () => {
    const showmodal = vi.fn();
    const deleteFilterFile = vi.fn();
    const uploadFilterFile = vi.fn();
    const updateFilterFile = vi.fn();

    const handleSubmit = createHandleSubmit({
      notify: vi.fn(),
      handleError: vi.fn(() => () => {}),
      showmodal,
      resetSelectedRowData: vi.fn(() => vi.fn()),
      deleteFilterFile,
      uploadFilterFile,
      updateFilterFile,
    });

    await handleSubmit({ data: '', name: 'foo', type: 'UNKNOWN' });

    expect(updateProgress).not.toHaveBeenCalled();
    expect(showmodal).not.toHaveBeenCalled();
    expect(deleteFilterFile).not.toHaveBeenCalled();
    expect(uploadFilterFile).not.toHaveBeenCalled();
    expect(updateFilterFile).not.toHaveBeenCalled();
  });
});
