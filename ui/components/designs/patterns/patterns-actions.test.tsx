import { beforeEach, describe, expect, it, vi } from 'vitest';

const encodeDesignFile = vi.fn((d: any) => `encoded:${JSON.stringify(d)}`);
const getUnit8ArrayDecodedFile = vi.fn((f: any) => `decoded:${f}`);
const downloadContent = vi.fn();
const updateProgress = vi.fn();
const buildImportDesignRequestBody = vi.fn();

vi.mock('@sistent/sistent', () => ({
  PROMPT_VARIANTS: { DANGER: 'danger' },
}));

vi.mock('../../../utils/utils', () => ({
  encodeDesignFile: (d: any) => encodeDesignFile(d),
  getUnit8ArrayDecodedFile: (f: any) => getUnit8ArrayDecodedFile(f),
}));

vi.mock('../../../utils/Enum', () => ({
  FILE_OPS: {
    DELETE: 'DELETE',
    UPDATE: 'UPDATE',
    FILE_UPLOAD: 'FILE_UPLOAD',
    URL_UPLOAD: 'URL_UPLOAD',
  },
}));

vi.mock('../../../lib/event-types', () => ({
  EVENT_TYPES: {
    ERROR: 'error',
    SUCCESS: 'success',
    WARNING: 'warning',
    INFO: 'info',
  },
}));

vi.mock('../../../utils/fileDownloader', () => ({
  default: (...args: any[]) => downloadContent(...args),
}));

vi.mock('@/store/slices/mesheryUi', () => ({
  updateProgress: (...args: any[]) => updateProgress(...args),
}));

vi.mock('../import-design-request', () => ({
  buildImportDesignRequestBody: (data: any) => buildImportDesignRequestBody(data),
}));

import { createPatternsActions } from './patterns-actions';

const baseDeps = () => {
  const setSelectedRowData = vi.fn();
  const setImportModal = vi.fn();
  const setInfoModal = vi.fn();
  const setPublishModal = vi.fn();
  const notify = vi.fn();
  const getPatterns = vi.fn();
  const sistentInfoModal = {
    openModal: vi.fn(),
    closeModal: vi.fn(),
  };
  return {
    clonePattern: vi.fn(),
    publishCatalog: vi.fn(),
    unpublishCatalog: vi.fn(),
    deletePattern: vi.fn(),
    deletePatternFile: vi.fn(),
    importDesign: vi.fn(),
    updatePattern: vi.fn(),
    uploadPatternFile: vi.fn(),
    deployPatternMutation: vi.fn().mockResolvedValue({}),
    undeployPatternMutation: vi.fn().mockResolvedValue({}),
    modalRef: { current: { show: vi.fn() } },
    meshModels: [],
    infoModal: { selectedResource: { id: 'res-1' } },
    publishModal: { name: 'Catalog Item' },
    user: { roleNames: ['admin'] },
    setImportModal,
    setPublishModal,
    setSelectedRowData,
    setInfoModal,
    notify,
    sistentInfoModal,
    getPatterns,
  };
};

describe('createPatternsActions', () => {
  beforeEach(() => {
    downloadContent.mockReset();
    updateProgress.mockReset();
    buildImportDesignRequestBody.mockReset();
  });

  it('returns the canonical set of action methods', () => {
    const actions = createPatternsActions(baseDeps());
    const keys = [
      'handleError',
      'resetSelectedRowData',
      'handleDeploy',
      'handleUndeploy',
      'handleUploadImport',
      'handleUploadImportClose',
      'handleInfoModalClose',
      'handleInfoModal',
      'handleUnpublishModal',
      'handlePublishModalClose',
      'handlePublish',
      'handleClone',
      'handleSubmit',
      'handleImportDesign',
      'deletePatterns',
      'handleDownload',
      'showModal',
    ];
    keys.forEach((key) => expect(typeof (actions as any)[key]).toBe('function'));
  });

  it('handleDeploy encodes the design file and invokes the deploy mutation', async () => {
    const deps = baseDeps();
    const actions = createPatternsActions(deps);

    await actions.handleDeploy({ design: { id: 'd1', body: 'x' }, selectedK8sContexts: ['ctx-1'] });

    expect(encodeDesignFile).toHaveBeenCalledWith({ id: 'd1', body: 'x' });
    expect(deps.deployPatternMutation).toHaveBeenCalledWith({
      patternFile: 'encoded:{"id":"d1","body":"x"}',
      patternId: 'd1',
      selectedK8sContexts: ['ctx-1'],
    });
  });

  it('handleUndeploy invokes the undeploy mutation', async () => {
    const deps = baseDeps();
    const actions = createPatternsActions(deps);

    await actions.handleUndeploy({ design: { id: 'd2' }, selectedK8sContexts: ['ctx-2'] });

    expect(deps.undeployPatternMutation).toHaveBeenCalledWith({
      patternFile: 'encoded:{"id":"d2"}',
      patternId: 'd2',
      selectedK8sContexts: ['ctx-2'],
    });
  });

  it('handleUploadImport opens the import modal', () => {
    const deps = baseDeps();
    const actions = createPatternsActions(deps);
    actions.handleUploadImport();
    expect(deps.setImportModal).toHaveBeenCalledWith({ open: true });
  });

  it('handleUploadImportClose closes the import modal', () => {
    const deps = baseDeps();
    const actions = createPatternsActions(deps);
    actions.handleUploadImportClose();
    expect(deps.setImportModal).toHaveBeenCalledWith({ open: false });
  });

  it('handleInfoModal opens both the sistent modal and the in-app info modal', () => {
    const deps = baseDeps();
    const actions = createPatternsActions(deps);
    actions.handleInfoModal({ name: 'My Pattern', userId: 'u-1', id: 'p-1' });

    expect(deps.sistentInfoModal.openModal).toHaveBeenCalledWith({ title: 'My Pattern' });
    expect(deps.setInfoModal).toHaveBeenCalledWith({
      open: true,
      ownerID: 'u-1',
      selectedResource: { name: 'My Pattern', userId: 'u-1', id: 'p-1' },
    });
  });

  it('handleInfoModalClose closes both sistent and the in-app info modal', () => {
    const deps = baseDeps();
    const actions = createPatternsActions(deps);
    actions.handleInfoModalClose();
    expect(deps.sistentInfoModal.closeModal).toHaveBeenCalled();
    expect(deps.setInfoModal).toHaveBeenCalledWith({ open: false });
  });

  it('handlePublishModalClose resets publish modal state', () => {
    const deps = baseDeps();
    const actions = createPatternsActions(deps);
    actions.handlePublishModalClose();
    expect(deps.setPublishModal).toHaveBeenCalledWith({ open: false, pattern: {}, name: '' });
  });

  it('resetSelectedRowData returns a callable that clears the selection', () => {
    const deps = baseDeps();
    const actions = createPatternsActions(deps);
    actions.resetSelectedRowData()();
    expect(deps.setSelectedRowData).toHaveBeenCalledWith(null);
  });

  it('handleDownload triggers download, notifies, and resets progress', async () => {
    const deps = baseDeps();
    const actions = createPatternsActions(deps);
    const stop = vi.fn();
    await actions.handleDownload(
      { stopPropagation: stop } as any,
      { id: 'd1', name: 'Design 1' },
      'manifest',
      { param: 'v' },
    );

    expect(stop).toHaveBeenCalled();
    expect(downloadContent).toHaveBeenCalledWith({
      id: 'd1',
      name: 'Design 1',
      type: 'pattern',
      source_type: 'manifest',
      params: { param: 'v' },
    });
    expect(updateProgress.mock.calls).toEqual([
      [{ showProgress: true }],
      [{ showProgress: false }],
    ]);
    expect(deps.notify).toHaveBeenCalledWith({
      message: '"Design 1" design downloaded',
      event_type: 'info',
    });
  });

  it('handleDownload clears progress and notifies error when downloadContent throws', async () => {
    const deps = baseDeps();
    const actions = createPatternsActions(deps);
    const stop = vi.fn();
    downloadContent.mockImplementationOnce(() => {
      throw new Error('Download blocked');
    });

    await actions.handleDownload(
      { stopPropagation: stop } as any,
      { id: 'd1', name: 'Broken Design' },
      undefined,
      undefined,
    );

    expect(stop).toHaveBeenCalled();
    expect(updateProgress.mock.calls).toEqual([
      [{ showProgress: true }],
      [{ showProgress: false }],
    ]);
    expect(deps.notify).toHaveBeenCalledTimes(1);
    expect(deps.notify).toHaveBeenCalledWith({
      message: 'Failed to download "Broken Design": Download blocked',
      event_type: 'error',
    });
  });

  it('handleDownload falls back to generic design label and clears progress when design is null', async () => {
    const deps = baseDeps();
    const actions = createPatternsActions(deps);
    const stop = vi.fn();

    await actions.handleDownload({ stopPropagation: stop } as any, null, undefined, undefined);

    expect(stop).toHaveBeenCalled();
    expect(downloadContent).not.toHaveBeenCalled();
    expect(updateProgress.mock.calls).toEqual([
      [{ showProgress: true }],
      [{ showProgress: false }],
    ]);
    expect(deps.notify).toHaveBeenCalledTimes(1);
    expect(deps.notify).toHaveBeenCalledWith({
      message: 'Failed to download "design": Missing design ID',
      event_type: 'error',
    });
  });

  it('handleDownload does not call downloadContent and clears progress when design.id is missing', async () => {
    const deps = baseDeps();
    const actions = createPatternsActions(deps);
    const stop = vi.fn();

    await actions.handleDownload(
      { stopPropagation: stop } as any,
      { name: 'No ID Design' },
      undefined,
      undefined,
    );

    expect(stop).toHaveBeenCalled();
    expect(downloadContent).not.toHaveBeenCalled();
    expect(updateProgress.mock.calls).toEqual([
      [{ showProgress: true }],
      [{ showProgress: false }],
    ]);
    expect(deps.notify).toHaveBeenCalledTimes(1);
    expect(deps.notify).toHaveBeenCalledWith({
      message: 'Failed to download "No ID Design": Missing design ID',
      event_type: 'error',
    });
  });

  it('handleError surfaces the failure as a notification', () => {
    const deps = baseDeps();
    const actions = createPatternsActions(deps);
    actions.handleError({ name: 'FAIL', error_msg: 'Something went wrong' })('boom');
    expect(deps.notify).toHaveBeenCalledWith({
      message: 'Something went wrong: boom',
      event_type: 'error',
    });
  });

  it('handleSubmit deletes the design and toggles progress once deletion is confirmed', async () => {
    const deps = baseDeps();
    deps.modalRef.current.show.mockResolvedValue('DELETE');
    deps.deletePatternFile.mockReturnValue({ unwrap: () => Promise.resolve({}) });

    const actions = createPatternsActions(deps);
    await actions.handleSubmit({ id: 'p-1', name: 'Design 1', type: 'DELETE' } as any);
    await vi.waitFor(() => expect(deps.getPatterns).toHaveBeenCalled());

    expect(deps.deletePatternFile).toHaveBeenCalledWith({ id: 'p-1' });
    expect(updateProgress).toHaveBeenNthCalledWith(1, { showProgress: true });
    expect(updateProgress).toHaveBeenLastCalledWith({ showProgress: false });
  });

  it('handleSubmit does not start progress when deletion is cancelled', async () => {
    const deps = baseDeps();
    deps.modalRef.current.show.mockResolvedValue('CANCEL');

    const actions = createPatternsActions(deps);
    await actions.handleSubmit({ id: 'p-1', name: 'Design 1', type: 'DELETE' } as any);

    expect(deps.deletePatternFile).not.toHaveBeenCalled();
    expect(updateProgress).not.toHaveBeenCalled();
  });

  it('handleSubmit does not start progress when the delete prompt is dismissed', async () => {
    const deps = baseDeps();
    // A dismissed prompt (close button, backdrop, Escape) never settles the show() promise.
    deps.modalRef.current.show.mockReturnValue(new Promise(() => {}));

    const actions = createPatternsActions(deps);
    actions.handleSubmit({ id: 'p-1', name: 'Design 1', type: 'DELETE' } as any);
    await Promise.resolve();

    expect(deps.modalRef.current.show).toHaveBeenCalled();
    expect(deps.deletePatternFile).not.toHaveBeenCalled();
    expect(updateProgress).not.toHaveBeenCalled();
  });

  it('handleSubmit does not start progress when the updated design is malformed YAML', async () => {
    const deps = baseDeps();

    const actions = createPatternsActions(deps);
    await expect(
      actions.handleSubmit({ id: 'p-1', name: 'Design 1', type: 'UPDATE', data: 'a: [' } as any),
    ).rejects.toThrow();

    expect(deps.updatePattern).not.toHaveBeenCalled();
    expect(updateProgress).not.toHaveBeenCalled();
  });

  it('handleSubmit does not start progress when the uploaded file cannot be decoded', async () => {
    const deps = baseDeps();
    getUnit8ArrayDecodedFile.mockImplementationOnce(() => {
      throw new Error('bad file');
    });

    const actions = createPatternsActions(deps);
    await expect(
      actions.handleSubmit({ name: 'Design 1', type: 'FILE_UPLOAD', data: [1, 2, 3] } as any),
    ).rejects.toThrow('bad file');

    expect(deps.uploadPatternFile).not.toHaveBeenCalled();
    expect(updateProgress).not.toHaveBeenCalled();
  });

  it('handleImportDesign uploads file imports using the resolved file metadata', async () => {
    const deps = baseDeps();
    deps.importDesign.mockReturnValue({ unwrap: () => Promise.resolve({}) });
    buildImportDesignRequestBody.mockResolvedValue({
      requestBody: {
        name: 'Imported design',
        fileName: 'imported-design.yaml',
        file: [1, 2, 3],
      },
    });

    const actions = createPatternsActions(deps);
    await actions.handleImportDesign({
      uploadType: 'File Upload',
      name: 'Imported design',
      file: 'data:text/plain;base64,QQ==',
    });

    expect(buildImportDesignRequestBody).toHaveBeenCalledWith({
      uploadType: 'File Upload',
      name: 'Imported design',
      file: 'data:text/plain;base64,QQ==',
    });
    expect(deps.importDesign).toHaveBeenCalledWith({
      body: {
        name: 'Imported design',
        fileName: 'imported-design.yaml',
        file: [1, 2, 3],
      },
    });
  });

  it('handleImportDesign surfaces a missing file instead of dereferencing a null input', async () => {
    const deps = baseDeps();
    buildImportDesignRequestBody.mockResolvedValue({
      errorMessage: 'Please choose a design file before continuing.',
    });

    const actions = createPatternsActions(deps);
    await actions.handleImportDesign({
      uploadType: 'File Upload',
      name: 'Imported design',
      file: undefined,
    });

    expect(deps.importDesign).not.toHaveBeenCalled();
    expect(deps.notify).toHaveBeenCalledWith({
      message: 'Please choose a design file before continuing.',
      event_type: 'error',
    });
  });

  it('deletePatterns returns a thenable promise that resolves true on success', async () => {
    const deps = baseDeps();
    deps.deletePattern.mockReturnValue({ unwrap: () => Promise.resolve({}) });
    const actions = createPatternsActions(deps);

    const result = actions.deletePatterns({ patterns: [{ id: 'p1', name: 'Design 1' }] });

    expect(result).toBeDefined();
    expect(typeof result?.then).toBe('function');
    await expect(result).resolves.toBe(true);
    expect(deps.deletePattern).toHaveBeenCalledWith({
      deleteBody: JSON.stringify({ patterns: [{ id: 'p1', name: 'Design 1' }] }),
    });
  });

  it('deletePatterns reports the error and resolves false when deletePattern rejects', async () => {
    const deps = baseDeps();
    deps.deletePattern.mockReturnValue({ unwrap: () => Promise.reject('delete failed') });
    const actions = createPatternsActions(deps);

    const result = actions.deletePatterns({ patterns: [{ id: 'p1', name: 'Design 1' }] });

    await expect(result).resolves.toBe(false);
    expect(updateProgress).toHaveBeenLastCalledWith({ showProgress: false });
    expect(deps.notify).toHaveBeenCalledWith({
      message: 'Failed to delete design file: delete failed',
      event_type: 'error',
    });
    expect(deps.getPatterns).not.toHaveBeenCalled();
    expect(deps.setSelectedRowData).not.toHaveBeenCalled();
  });
});
