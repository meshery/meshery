/* eslint-disable max-lines */
import { importFilterSchema } from '@sistent/sistent';
import { describe, expect, it, vi, beforeAll, beforeEach, afterEach } from 'vitest';

const updateProgress = vi.fn();
const downloadContent = vi.fn();
const trueRandomMock = vi.fn(() => 0.5);

vi.mock('@/store/slices/mesheryUi', () => ({
  updateProgress: (...args: unknown[]) => updateProgress(...args),
}));

vi.mock('../../utils/Enum', () => ({
  FILE_OPS: {
    DELETE: 'DELETE',
    FILE_UPLOAD: 'FILE_UPLOAD',
    URL_UPLOAD: 'URL_UPLOAD',
    UPDATE: 'UPDATE',
  },
}));

vi.mock('../../lib/event-types', () => ({
  EVENT_TYPES: {
    SUCCESS: 'SUCCESS',
    ERROR: 'ERROR',
    INFO: 'INFO',
  },
}));

vi.mock('../../utils/utils', () => ({
  getUnit8ArrayDecodedFile: (s: any) => `decoded:${s}`,
}));

vi.mock('../../lib/trueRandom', () => ({
  trueRandom: () => trueRandomMock(),
}));

vi.mock('../../utils/fileDownloader', () => ({
  default: (...args: unknown[]) => downloadContent(...args),
}));

import {
  createHandleSubmit,
  createHandleDownload,
  createUploadHandler,
  createHandleImportFilter,
  createHandleUnpublishModal,
  createHandlePublish,
  createHandleClone,
  createDeleteFilter,
  createErrorHandler,
  createFetchSchemaData,
} from './Filters.fileActions';

const flush = () => new Promise((resolve) => setTimeout(resolve, 0));

const wrap = (resolved: any = {}) => ({ unwrap: () => Promise.resolve(resolved) });
const reject = () => ({ unwrap: () => Promise.reject(new Error('boom')) });

beforeEach(() => {
  updateProgress.mockReset();
  downloadContent.mockReset();
  trueRandomMock.mockReset();
  trueRandomMock.mockReturnValue(0.5);
});

describe('createHandleSubmit', () => {
  it('deletes via deleteFilterFile only when modal returns "Delete"', async () => {
    const deleteFilterFile = vi.fn(() => wrap());
    const showmodal = vi.fn().mockResolvedValueOnce('Delete');
    const notify = vi.fn();
    const handleError = vi.fn(() => () => {});
    const resetSelectedRowData = vi.fn(() => vi.fn());

    const handleSubmit = createHandleSubmit({
      notify,
      handleError,
      showmodal,
      resetSelectedRowData,
      deleteFilterFile,
      uploadFilterFile: vi.fn(),
      updateFilterFile: vi.fn(),
    });

    await handleSubmit({ data: '', name: 'foo', id: 'i-1', type: 'DELETE' });
    await flush();

    expect(showmodal).toHaveBeenCalledWith(1, 'foo');
    expect(deleteFilterFile).toHaveBeenCalledWith({ id: 'i-1' });
    expect(notify).toHaveBeenCalledWith({
      message: '"foo" filter deleted',
      event_type: 'SUCCESS',
    });
  });

  it('reports a failed delete through the error handler', async () => {
    const errorHandler = vi.fn();
    const handleError = vi.fn(() => errorHandler);
    const notify = vi.fn();

    const handleSubmit = createHandleSubmit({
      notify,
      handleError,
      showmodal: vi.fn().mockResolvedValueOnce('Delete'),
      resetSelectedRowData: vi.fn(() => vi.fn()),
      deleteFilterFile: vi.fn(() => reject()),
      uploadFilterFile: vi.fn(),
      updateFilterFile: vi.fn(),
    });

    await handleSubmit({ data: '', name: 'foo', id: 'i-1', type: 'DELETE' });
    await flush();

    expect(handleError).toHaveBeenCalledWith(expect.objectContaining({ name: 'DELETE_FILTERS' }));
    expect(errorHandler).toHaveBeenCalledWith(expect.objectContaining({ message: 'boom' }));
    expect(notify).not.toHaveBeenCalled();
  });

  it('aborts when modal cancels the delete', async () => {
    const deleteFilterFile = vi.fn(() => wrap());
    const showmodal = vi.fn().mockResolvedValueOnce('Cancel');
    const resetSelectedRowData = vi.fn(() => vi.fn());

    const handleSubmit = createHandleSubmit({
      notify: vi.fn(),
      handleError: vi.fn(() => () => {}),
      showmodal,
      resetSelectedRowData,
      deleteFilterFile,
      uploadFilterFile: vi.fn(),
      updateFilterFile: vi.fn(),
    });

    await handleSubmit({ data: '', name: 'foo', id: 'i-1', type: 'DELETE' });
    expect(deleteFilterFile).not.toHaveBeenCalled();
  });

  it('handles a file upload by sending a JSON body to uploadFilterFile', async () => {
    const uploadFilterFile = vi.fn(() => wrap());

    const handleSubmit = createHandleSubmit({
      notify: vi.fn(),
      handleError: vi.fn(() => () => {}),
      showmodal: vi.fn(),
      resetSelectedRowData: vi.fn(() => vi.fn()),
      deleteFilterFile: vi.fn(),
      uploadFilterFile,
      updateFilterFile: vi.fn(),
    });

    await handleSubmit({
      data: 'binary',
      name: 'foo',
      type: 'FILE_UPLOAD',
      metadata: { name: 'foo', config: { x: 1 } },
    });

    expect(uploadFilterFile).toHaveBeenCalled();
    const body = JSON.parse(uploadFilterFile.mock.calls[0][0].uploadBody);
    expect(body).toEqual({
      save: true,
      filterData: { filterFile: 'binary', name: 'foo' },
      config: { x: 1 },
    });
  });

  it('handles a URL upload', async () => {
    const uploadFilterFile = vi.fn(() => wrap());
    const handleSubmit = createHandleSubmit({
      notify: vi.fn(),
      handleError: vi.fn(() => () => {}),
      showmodal: vi.fn(),
      resetSelectedRowData: vi.fn(() => vi.fn()),
      deleteFilterFile: vi.fn(),
      uploadFilterFile,
      updateFilterFile: vi.fn(),
    });

    await handleSubmit({
      data: 'http://example.com',
      name: 'foo',
      type: 'URL_UPLOAD',
      metadata: { name: 'foo', config: { y: 2 } },
    });

    const body = JSON.parse(uploadFilterFile.mock.calls[0][0].uploadBody);
    expect(body).toEqual({
      save: true,
      url: 'http://example.com',
      name: 'foo',
      config: { y: 2 },
    });
  });

  it('reports a failed UPDATE as an update error, not an upload error', async () => {
    const errorHandler = vi.fn();
    const handleError = vi.fn(() => errorHandler);

    const handleSubmit = createHandleSubmit({
      notify: vi.fn(),
      handleError,
      showmodal: vi.fn(),
      resetSelectedRowData: vi.fn(() => vi.fn()),
      deleteFilterFile: vi.fn(),
      uploadFilterFile: vi.fn(),
      updateFilterFile: vi.fn(() => reject()),
    });

    await handleSubmit({ data: 'cfg', name: 'n', id: 'i-1', type: 'UPDATE' });
    await flush();

    expect(handleError).toHaveBeenCalledWith(expect.objectContaining({ name: 'UPDATE_FILTERS' }));
    expect(errorHandler).toHaveBeenCalledWith(expect.objectContaining({ message: 'boom' }));
  });

  it('handles an UPDATE with the filter id, name and catalogData', async () => {
    const updateFilterFile = vi.fn(() => wrap());
    const handleSubmit = createHandleSubmit({
      notify: vi.fn(),
      handleError: vi.fn(() => () => {}),
      showmodal: vi.fn(),
      resetSelectedRowData: vi.fn(() => vi.fn()),
      deleteFilterFile: vi.fn(),
      uploadFilterFile: vi.fn(),
      updateFilterFile,
    });

    await handleSubmit({
      data: 'apiVersion: v1',
      id: 'i-1',
      name: 'foo',
      type: 'UPDATE',
      catalogData: { kind: 'wasm' },
    });

    const body = JSON.parse(updateFilterFile.mock.calls[0][0].updateBody);
    expect(body).toEqual({
      filterData: { id: 'i-1', name: 'foo', catalogData: { kind: 'wasm' } },
      config: 'apiVersion: v1',
      save: true,
    });
  });
});

describe('createHandleDownload', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('downloads via downloadContent and emits an info notification', async () => {
    const notify = vi.fn();
    const handler = createHandleDownload({ notify });
    const ev = { stopPropagation: vi.fn() } as any;
    await handler(ev, 'i-1', 'foo');
    expect(ev.stopPropagation).toHaveBeenCalled();
    expect(downloadContent).toHaveBeenCalledWith({ id: 'i-1', name: 'foo', type: 'filter' });
    expect(notify).toHaveBeenCalledWith({
      message: '"foo" filter downloaded',
      event_type: 'INFO',
    });
  });

  it('keeps progress visible and waits to notify until the download finishes', async () => {
    let finish!: () => void;
    downloadContent.mockReturnValueOnce(
      new Promise<void>((resolve) => {
        finish = resolve;
      }),
    );
    const notify = vi.fn();
    const pending = createHandleDownload({ notify })(
      { stopPropagation: vi.fn() } as any,
      'i-1',
      'foo',
    );
    expect(updateProgress).toHaveBeenCalledTimes(1);
    expect(updateProgress).toHaveBeenLastCalledWith({ showProgress: true });
    expect(notify).not.toHaveBeenCalled();
    finish();
    await pending;
    expect(updateProgress).toHaveBeenLastCalledWith({ showProgress: false });
    expect(notify).toHaveBeenCalledWith({ message: '"foo" filter downloaded', event_type: 'INFO' });
  });

  it('resets progress and reports an HTTP 404 without announcing success', async () => {
    const notify = vi.fn();
    const actual = await vi.importActual<typeof import('../../utils/fileDownloader')>(
      '../../utils/fileDownloader',
    );
    downloadContent.mockImplementationOnce(actual.default);
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: false, status: 404 }));
    const handler = createHandleDownload({ notify });
    const ev = { stopPropagation: vi.fn() } as any;

    await handler(ev, 'i-1', 'foo');

    expect(notify).toHaveBeenCalledTimes(1);
    expect(updateProgress).toHaveBeenCalledWith({ showProgress: true });
    expect(updateProgress).toHaveBeenLastCalledWith({ showProgress: false });
    expect(notify).toHaveBeenCalledWith({
      message: 'Error downloading "foo" filter',
      event_type: 'ERROR',
      details: 'Download failed (HTTP 404)',
    });
  });
});

describe('createUploadHandler', () => {
  it('reads the file as ArrayBuffer and calls handleSubmit with the byte array', async () => {
    const handleSubmit = vi.fn();
    const upload = createUploadHandler({ handleSubmit });

    const file = new File([new Uint8Array([1, 2, 3])], 'a.wasm');
    const ev = { target: { files: [file] } } as any;

    upload(ev, undefined, { name: 'a.wasm', config: { c: 1 } });

    // FileReader is async; wait briefly
    await new Promise((resolve) => setTimeout(resolve, 50));

    expect(handleSubmit).toHaveBeenCalledWith(
      expect.objectContaining({
        type: 'FILE_UPLOAD',
        name: 'a.wasm',
        metadata: { name: 'a.wasm', config: { c: 1 } },
      }),
    );
  });

  it('no-ops if there are no files in the input event', () => {
    const handleSubmit = vi.fn();
    const upload = createUploadHandler({ handleSubmit });
    upload({ target: { files: null } } as any, undefined, {});
    expect(handleSubmit).not.toHaveBeenCalled();
  });
});

describe('createHandleImportFilter', () => {
  // Use the field names the real form submits, so a rename in the schema fails here.
  let fileField: string;
  let urlField: string;

  beforeAll(() => {
    expect(
      importFilterSchema,
      'importFilterSchema changed shape: expected "File Upload" (then) and "URL Upload" (else) branches, each requiring one field',
    ).toMatchObject({
      allOf: [
        {
          if: { properties: { uploadType: { const: 'File Upload' } } },
          then: { required: [expect.any(String)] },
          else: { required: [expect.any(String)] },
        },
      ],
    });
    const [{ then: fileBranch, else: urlBranch }] = importFilterSchema.allOf as any[];
    [fileField] = fileBranch.required;
    [urlField] = urlBranch.required;
  });

  it('imports a File Upload payload and refreshes filters on success', async () => {
    const updateFilterFile = vi.fn(() => wrap());
    const notify = vi.fn();
    const getFilters = vi.fn();
    const handler = createHandleImportFilter({
      notify,
      handleError: vi.fn(() => () => {}),
      updateFilterFile,
      getFilters,
    });

    handler({
      uploadType: 'File Upload',
      config: 'cfg',
      name: 'n',
      [fileField]: 'rawdata',
    });
    await flush();

    // The server decodes the binary from `filterData.filterFile`
    // (server/models/meshery_filter.go); a snake_case `filter_file` is
    // silently dropped and the filter is saved without its WASM file.
    const body = JSON.parse(updateFilterFile.mock.calls[0][0].updateBody);
    expect(body).toEqual({
      config: 'cfg',
      save: true,
      filterData: { name: 'n', filterFile: 'decoded:rawdata' },
    });
    expect(notify).toHaveBeenCalledWith({
      message: '"n" filter uploaded',
      event_type: 'SUCCESS',
    });
    expect(getFilters).toHaveBeenCalled();
  });

  it('imports a URL Upload payload', async () => {
    const updateFilterFile = vi.fn(() => wrap());
    const handler = createHandleImportFilter({
      notify: vi.fn(),
      handleError: vi.fn(() => () => {}),
      updateFilterFile,
      getFilters: vi.fn(),
    });

    handler({
      uploadType: 'URL Upload',
      config: 'cfg',
      name: 'n',
      [urlField]: 'http://e.com',
    });
    await flush();

    // A URL import must not carry `filterData`: handleFilterPOST takes the
    // local-upload branch whenever filterData is present, before it ever
    // looks at `url`, so the remote filter would never be fetched.
    const body = JSON.parse(updateFilterFile.mock.calls[0][0].updateBody);
    expect(body).toEqual({
      config: 'cfg',
      save: true,
      url: 'http://e.com',
    });
  });

  it('handles errors by calling handleError(UPLOAD_FILTERS)', async () => {
    const updateFilterFile = vi.fn(() => reject());
    const errorHandler = vi.fn();
    const handleError = vi.fn(() => errorHandler);
    const handler = createHandleImportFilter({
      notify: vi.fn(),
      handleError,
      updateFilterFile,
      getFilters: vi.fn(),
    });

    handler({
      uploadType: 'File Upload',
      config: 'cfg',
      name: 'n',
      [fileField]: 'rd',
    });
    await flush();

    expect(handleError).toHaveBeenCalledWith(expect.objectContaining({ name: 'UPLOAD_FILTERS' }));
    expect(errorHandler).toHaveBeenCalledWith(expect.objectContaining({ message: 'boom' }));
  });

  it('reports an error and clears progress when a File Upload has no file', () => {
    const updateFilterFile = vi.fn(() => wrap());
    const notify = vi.fn();
    const handler = createHandleImportFilter({
      notify,
      handleError: createErrorHandler({ notify }),
      updateFilterFile,
      getFilters: vi.fn(),
    });

    handler({ uploadType: 'File Upload', name: 'n' });

    expect(updateFilterFile).not.toHaveBeenCalled();
    expect(updateProgress).toHaveBeenLastCalledWith({ showProgress: false });
    expect(notify).toHaveBeenCalledWith(expect.objectContaining({ event_type: 'ERROR' }));
  });
});

describe('createHandleUnpublishModal', () => {
  it('returns a function that unpublishes only when modal yields "Yes" and canPublishFilter is true', async () => {
    const unpublishFilter = vi.fn(() => wrap());
    const showMock = vi.fn().mockResolvedValueOnce('Yes');
    const modalRef = { current: { show: showMock } } as any;
    const notify = vi.fn();

    const handleUnpublishModal = createHandleUnpublishModal({
      canPublishFilter: true,
      modalRef,
      unpublishFilter,
      notify,
      handleError: vi.fn(() => () => {}),
    });

    const fn = handleUnpublishModal({} as any, { id: 'f-1', name: 'flt' });
    expect(typeof fn).toBe('function');
    await fn!();
    await flush();

    expect(unpublishFilter).toHaveBeenCalledWith({
      unpublishBody: JSON.stringify({ id: 'f-1' }),
    });
    expect(notify).toHaveBeenCalledWith({
      message: '"flt" filter unpublished',
      event_type: 'SUCCESS',
    });
  });

  it('returns a callable no-op without opening the modal or unpublishing when canPublishFilter is false', async () => {
    const showMock = vi.fn();
    const unpublishFilter = vi.fn();
    const notify = vi.fn();
    const handler = createHandleUnpublishModal({
      canPublishFilter: false,
      modalRef: { current: { show: showMock } } as any,
      unpublishFilter,
      notify,
      handleError: vi.fn(() => () => {}),
    });

    const fn = handler({} as any, { id: 'f-1', name: 'flt' });
    expect(typeof fn).toBe('function');
    await expect(fn()).resolves.toBeUndefined();
    expect(showMock).not.toHaveBeenCalled();
    expect(unpublishFilter).not.toHaveBeenCalled();
    expect(notify).not.toHaveBeenCalled();
  });
});

describe('createHandlePublish', () => {
  it('builds the catalog payload using normalised compatibility names', async () => {
    const publishFilter = vi.fn(() => wrap());
    const notify = vi.fn();
    const meshModels = [
      { displayName: 'Kubernetes', name: 'kubernetes' },
      { displayName: 'kubernetes', name: 'kubernetes-dup' },
      { displayName: 'Istio', name: 'istio' },
    ];
    const handler = createHandlePublish({
      meshModels,
      publishModal: { filter: { id: 'f', name: 'n' } } as any,
      user: { roleNames: ['admin'] } as any,
      publishFilter,
      notify,
      handleError: vi.fn(() => () => {}),
    });

    handler({ compatibility: ['Kubernetes', 'ISTIO'], type: 'WASM' });
    await flush();

    expect(publishFilter).toHaveBeenCalled();
    const body = JSON.parse(publishFilter.mock.calls[0][0].publishBody);
    expect(body).toEqual({
      id: 'f',
      catalogData: {
        compatibility: ['kubernetes', 'istio'],
        type: 'wasm',
      },
    });
    expect(notify).toHaveBeenCalledWith({
      message: 'n filter published to Meshery Catalog',
      event_type: 'SUCCESS',
    });
  });

  it('uses the moderation-flow notification for non-admin users', async () => {
    const publishFilter = vi.fn(() => wrap());
    const notify = vi.fn();
    const handler = createHandlePublish({
      meshModels: [],
      publishModal: { filter: { id: 'f', name: 'n' } } as any,
      user: { roleNames: ['user'] } as any,
      publishFilter,
      notify,
      handleError: vi.fn(() => () => {}),
    });

    handler({});
    await flush();
    expect(notify).toHaveBeenCalledWith(
      expect.objectContaining({ message: expect.stringContaining('Maintainers notified') }),
    );
  });

  it('treats missing, null, or non-array roleNames as non-admin without throwing', async () => {
    for (const user of [
      { id: 'u-1' },
      { id: 'u-1', roleNames: null },
      { id: 'u-1', roleNames: 'admin' },
      null,
    ]) {
      const publishFilter = vi.fn(() => wrap());
      const notify = vi.fn();
      const handleError = vi.fn(() => vi.fn());
      const handler = createHandlePublish({
        meshModels: [],
        publishModal: { filter: { id: 'f', name: 'n' } } as any,
        user: user as any,
        publishFilter,
        notify,
        handleError,
      });

      handler({});
      await flush();

      expect(notify).toHaveBeenCalledWith({
        message:
          'filters queued for publishing into Meshery Catalog. Maintainers notified for review',
        event_type: 'SUCCESS',
      });
      expect(handleError).not.toHaveBeenCalled();
    }
  });
});

describe('createHandleClone', () => {
  it('clones a filter and notifies on success', async () => {
    const cloneFilter = vi.fn(() => wrap());
    const notify = vi.fn();
    const clone = createHandleClone({
      cloneFilter,
      notify,
      handleError: vi.fn(() => () => {}),
    });
    clone('f-1', 'flt');
    await flush();
    expect(cloneFilter).toHaveBeenCalledWith({
      body: JSON.stringify({ name: 'flt (Copy)' }),
      filterID: 'f-1',
    });
    expect(notify).toHaveBeenCalledWith({
      message: '"flt" filter cloned',
      event_type: 'SUCCESS',
    });
  });
});

describe('createHandleClone errors', () => {
  it('reports a failed clone through the error handler', async () => {
    const errorHandler = vi.fn();
    const handleError = vi.fn(() => errorHandler);
    const clone = createHandleClone({
      cloneFilter: vi.fn(() => reject()),
      notify: vi.fn(),
      handleError,
    });
    clone('f-1', 'flt');
    await flush();
    expect(handleError).toHaveBeenCalledWith(expect.objectContaining({ name: 'CLONE_FILTER' }));
    expect(errorHandler).toHaveBeenCalledWith(expect.objectContaining({ message: 'boom' }));
  });
});

describe('createDeleteFilter', () => {
  it('reports a failed delete through the error handler', async () => {
    const errorHandler = vi.fn();
    const handleError = vi.fn(() => errorHandler);
    const del = createDeleteFilter({
      deleteFilterFile: vi.fn(() => reject()),
      notify: vi.fn(),
      handleError,
    });
    del('f-1');
    await flush();
    expect(handleError).toHaveBeenCalledWith(expect.objectContaining({ name: 'DELETE_FILTERS' }));
    expect(errorHandler).toHaveBeenCalledWith(expect.objectContaining({ message: 'boom' }));
  });

  it('deletes a filter and notifies on success', async () => {
    const deleteFilterFile = vi.fn(() => wrap());
    const notify = vi.fn();
    const del = createDeleteFilter({
      deleteFilterFile,
      notify,
      handleError: vi.fn(() => () => {}),
    });
    del('f-1');
    await flush();
    expect(deleteFilterFile).toHaveBeenCalledWith({ id: 'f-1' });
    expect(notify).toHaveBeenCalledWith({
      message: 'Filter deleted',
      event_type: 'SUCCESS',
    });
  });
});

describe('createFetchSchemaData', () => {
  it('passes the fetched models to onModels', async () => {
    const models = [{ displayName: 'istio' }];
    const onModels = vi.fn();
    const handleError = vi.fn(() => vi.fn());
    const fetchSchemaData = createFetchSchemaData({
      getMeshModels: vi.fn().mockResolvedValue({ models }),
      onModels,
      handleError,
    });

    await fetchSchemaData();

    expect(onModels).toHaveBeenCalledWith(models);
    expect(handleError).not.toHaveBeenCalled();
  });

  it('reports a failed model fetch through the error handler', async () => {
    const errorHandler = vi.fn();
    const handleError = vi.fn(() => errorHandler);
    const onModels = vi.fn();
    const fetchSchemaData = createFetchSchemaData({
      getMeshModels: vi.fn().mockRejectedValue(new Error('boom')),
      onModels,
      handleError,
    });

    await fetchSchemaData();

    expect(onModels).not.toHaveBeenCalled();
    expect(handleError).toHaveBeenCalledWith(expect.objectContaining({ name: 'SCHEMA_FETCH' }));
    expect(errorHandler).toHaveBeenCalledWith(expect.objectContaining({ message: 'boom' }));
  });
});

describe('createErrorHandler', () => {
  it('shows an error notification when a delete is rejected', async () => {
    const notify = vi.fn();
    const handleSubmit = createHandleSubmit({
      notify,
      handleError: createErrorHandler({ notify }),
      showmodal: vi.fn().mockResolvedValueOnce('Delete'),
      resetSelectedRowData: vi.fn(() => vi.fn()),
      deleteFilterFile: vi.fn(() => ({
        unwrap: () => Promise.reject({ status: 403, data: { message: 'not allowed' } }),
      })),
      uploadFilterFile: vi.fn(),
      updateFilterFile: vi.fn(),
    });

    await handleSubmit({ data: '', name: 'foo', id: 'i-1', type: 'DELETE' });
    await flush();

    expect(notify).toHaveBeenCalledTimes(1);
    expect(notify).toHaveBeenCalledWith({ message: 'not allowed', event_type: 'ERROR' });
    expect(updateProgress).toHaveBeenCalledWith({ showProgress: false });
  });

  it('falls back to the action message when the error has none', () => {
    const notify = vi.fn();
    createErrorHandler({ notify })({ error_msg: 'Failed to delete filter file' })({});
    expect(notify).toHaveBeenCalledWith({
      message: 'Failed to delete filter file',
      event_type: 'ERROR',
    });
  });

  it('falls back to the action message when error formatting throws', () => {
    const notify = vi.fn();
    // Hostile object whose getter throws exercises createErrorHandler's try/catch guard.
    const throwingError = Object.defineProperty({}, 'meshkit', {
      get() {
        throw new Error('unexpected getter failure');
      },
    });
    expect(() =>
      createErrorHandler({ notify })({ error_msg: 'Failed to delete filter file' })(throwingError),
    ).not.toThrow();
    expect(notify).toHaveBeenCalledWith({
      message: 'Failed to delete filter file',
      event_type: 'ERROR',
    });
  });
});
