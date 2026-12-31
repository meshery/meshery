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

  it('handleDeploy unwraps RTK Query MeshKit error objects, notifies formatted markdown, clears progress, and rethrows', async () => {
    const deps = baseDeps();
    const apiError = {
      status: 500,
      data: {
        error: "Failed to deploy design 'web'",
        code: 'meshery-server-1091',
        severity: 'ALERT',
        probableCause: ['Cluster unreachable'],
        suggestedRemediation: ['Verify cluster connectivity.'],
      },
      meshkit: {
        message: "Failed to deploy design 'web'",
        code: 'meshery-server-1091',
        severity: 'ALERT',
        probableCause: ['Cluster unreachable'],
        suggestedRemediation: ['Verify cluster connectivity.'],
      },
    };
    const unwrap = vi.fn().mockRejectedValue(apiError);
    deps.deployPatternMutation = vi.fn().mockReturnValue({ unwrap });
    const actions = createPatternsActions(deps);

    await expect(
      actions.handleDeploy({ design: { id: 'd1' }, selectedK8sContexts: ['ctx-1'] }),
    ).rejects.toBe(apiError);

    expect(unwrap).toHaveBeenCalledTimes(1);
    expect(deps.notify).toHaveBeenCalledTimes(1);
    const notification = deps.notify.mock.calls[0][0];
    expect(notification.event_type).toBe('error');
    expect(notification.message).not.toContain('[object Object]');
    expect(notification.message).toContain("**Failed to deploy design 'web'**");
    expect(notification.message).toContain('- Verify cluster connectivity.');
    expect(notification.message).toContain('`meshery-server-1091`');
    expect(updateProgress).toHaveBeenNthCalledWith(1, { showProgress: true });
    expect(updateProgress).toHaveBeenLastCalledWith({ showProgress: false });
  });

  it('handleUndeploy unwraps RTK Query FETCH_ERROR objects, notifies error message, clears progress, and rethrows', async () => {
    const deps = baseDeps();
    const fetchError = { status: 'FETCH_ERROR', error: 'TypeError: Failed to fetch' };
    const unwrap = vi.fn().mockRejectedValue(fetchError);
    deps.undeployPatternMutation = vi.fn().mockReturnValue({ unwrap });
    const actions = createPatternsActions(deps);

    await expect(
      actions.handleUndeploy({ design: { id: 'd2' }, selectedK8sContexts: ['ctx-2'] }),
    ).rejects.toBe(fetchError);

    expect(unwrap).toHaveBeenCalledTimes(1);
    expect(deps.notify).toHaveBeenCalledWith({
      message: 'TypeError: Failed to fetch',
      event_type: 'error',
    });
    expect(updateProgress).toHaveBeenNthCalledWith(1, { showProgress: true });
    expect(updateProgress).toHaveBeenLastCalledWith({ showProgress: false });
  });

  it('handleDeploy surfaces resolved { error } FetchBaseQueryError payloads when unwrap is absent, clears progress, and rethrows', async () => {
    const deps = baseDeps();
    const apiError = { status: 502, data: { error: 'Bad gateway' } };
    deps.deployPatternMutation = vi.fn().mockResolvedValue({ error: apiError });
    const actions = createPatternsActions(deps);

    await expect(
      actions.handleDeploy({ design: { id: 'd3' }, selectedK8sContexts: ['ctx-3'] }),
    ).rejects.toBe(apiError);

    expect(deps.notify).toHaveBeenCalledWith({
      message: 'Bad gateway',
      event_type: 'error',
    });
    expect(updateProgress).toHaveBeenLastCalledWith({ showProgress: false });
  });

  it('handleUndeploy surfaces resolved { error } MeshKit payloads when unwrap is absent, clears progress, and rethrows', async () => {
    const deps = baseDeps();
    const apiError = {
      status: 400,
      data: { error: 'Invalid design file', code: 'meshery-server-1001' },
      meshkit: { message: 'Invalid design file', code: 'meshery-server-1001' },
    };
    deps.undeployPatternMutation = vi.fn().mockResolvedValue({ error: apiError });
    const actions = createPatternsActions(deps);

    await expect(
      actions.handleUndeploy({ design: { id: 'd4' }, selectedK8sContexts: ['ctx-4'] }),
    ).rejects.toBe(apiError);

    expect(deps.notify).toHaveBeenCalledWith({
      message: '**Invalid design file**\n\n`meshery-server-1001`',
      event_type: 'error',
    });
    expect(updateProgress).toHaveBeenLastCalledWith({ showProgress: false });
  });

  it('handleDeploy does not treat a 200 OK unwrapped payload containing a component named "error" as a failure', async () => {
    const deps = baseDeps();
    const unwrap = vi.fn().mockResolvedValue({ error: { status: 'deployed' } });
    deps.deployPatternMutation = vi.fn().mockReturnValue({ unwrap });
    const actions = createPatternsActions(deps);

    await expect(
      actions.handleDeploy({ design: { id: 'd5' }, selectedK8sContexts: ['ctx-5'] }),
    ).resolves.toBeUndefined();

    expect(unwrap).toHaveBeenCalledTimes(1);
    expect(deps.notify).not.toHaveBeenCalled();
    expect(updateProgress).toHaveBeenNthCalledWith(1, { showProgress: true });
    expect(updateProgress).toHaveBeenLastCalledWith({ showProgress: false });
  });

  it('handleUndeploy does not treat a 200 OK unwrapped payload containing a component named "error" as a failure', async () => {
    const deps = baseDeps();
    const unwrap = vi.fn().mockResolvedValue({ error: { status: 'undeployed' } });
    deps.undeployPatternMutation = vi.fn().mockReturnValue({ unwrap });
    const actions = createPatternsActions(deps);

    await expect(
      actions.handleUndeploy({ design: { id: 'd6' }, selectedK8sContexts: ['ctx-6'] }),
    ).resolves.toBeUndefined();

    expect(unwrap).toHaveBeenCalledTimes(1);
    expect(deps.notify).not.toHaveBeenCalled();
    expect(updateProgress).toHaveBeenNthCalledWith(1, { showProgress: true });
    expect(updateProgress).toHaveBeenLastCalledWith({ showProgress: false });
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

  it('handleError formats MeshKit object errors instead of stringifying them', () => {
    const deps = baseDeps();
    const actions = createPatternsActions(deps);
    actions.handleError({ name: 'FAIL', error_msg: 'Fallback error' })({
      status: 500,
      meshkit: {
        message: 'Database unavailable',
        code: 'meshery-server-1500',
        suggestedRemediation: ['Retry in a moment.'],
      },
    });
    expect(deps.notify).toHaveBeenCalledWith({
      message: '**Database unavailable**\n\n*Try:*\n- Retry in a moment.\n\n`meshery-server-1500`',
      event_type: 'error',
    });
  });

  it('handleError falls back to action.error_msg when error getters throw or string is blank', () => {
    const deps = baseDeps();
    const actions = createPatternsActions(deps);
    const throwingError = {};
    Object.defineProperty(throwingError, 'meshkit', {
      get() {
        throw new Error('getter exploded');
      },
    });

    actions.handleError({ name: 'FAIL', error_msg: 'Fallback error' })(throwingError);
    actions.handleError({ name: 'FAIL', error_msg: 'Fallback error' })('   ');

    expect(deps.notify).toHaveBeenNthCalledWith(1, {
      message: 'Fallback error',
      event_type: 'error',
    });
    expect(deps.notify).toHaveBeenNthCalledWith(2, {
      message: 'Fallback error',
      event_type: 'error',
    });
  });

  it('handleSubmit reports invalid YAML and does not touch the progress bar', async () => {
    const deps = baseDeps();
    const actions = createPatternsActions(deps);

    await actions.handleSubmit({
      type: 'UPDATE',
      id: 'd1',
      name: 'Design 1',
      data: 'replicas: [5',
    } as any);

    expect(deps.updatePattern).not.toHaveBeenCalled();
    // The flag is shared, so turning it off would hide the progress of another operation.
    expect(updateProgress).not.toHaveBeenCalled();
    expect(deps.notify).toHaveBeenCalledTimes(1);
    expect(deps.notify).toHaveBeenCalledWith({
      message: expect.stringMatching(/^Failed to update design file: .*\(\d+:\d+\)/),
      event_type: 'error',
    });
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

  it('handleSubmit resolves to the stored design only when the update succeeds', async () => {
    const deps = baseDeps();
    const update = { type: 'UPDATE', id: 'd1', name: 'Design 1', data: 'name: web' } as any;
    const actions = createPatternsActions(deps);

    deps.updatePattern.mockReturnValueOnce({
      unwrap: () => Promise.resolve([{ id: 'd1', patternFile: 'stored' }]),
    });
    await expect(actions.handleSubmit({ ...update, expectedUpdatedAt: 't1' })).resolves.toEqual({
      id: 'd1',
      patternFile: 'stored',
    });
    expect(JSON.parse(deps.updatePattern.mock.calls[0][0].updateBody)).toMatchObject({
      id: 'd1',
      expectedUpdatedAt: 't1',
    });

    deps.updatePattern.mockReturnValueOnce({ unwrap: () => Promise.reject(new Error('boom')) });
    await expect(actions.handleSubmit(update)).resolves.toBeUndefined();
  });

  it('handleSubmit shows why the server refused an update', async () => {
    const deps = baseDeps();
    const actions = createPatternsActions(deps);
    deps.updatePattern.mockReturnValueOnce({
      unwrap: () => Promise.reject({ status: 412, data: { error: 'The design has changed' } }),
    });

    await actions.handleSubmit({ type: 'UPDATE', id: 'd1', name: 'web', data: 'name: web' } as any);

    expect(deps.notify).toHaveBeenCalledWith(
      expect.objectContaining({ message: expect.stringContaining('The design has changed') }),
    );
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

  it('handlePublish treats missing or null roleNames as non-admin without throwing', async () => {
    for (const user of [
      { id: 'u-1' },
      { id: 'u-1', roleNames: null },
      { id: 'u-1', roleNames: 'admin' },
      null,
    ]) {
      const deps = baseDeps();
      deps.user = user as any;
      deps.publishCatalog.mockReturnValue({
        unwrap: () => Promise.resolve({ status: 'approved' }),
      });
      const actions = createPatternsActions(deps);

      actions.handlePublish({});
      await Promise.resolve();
      await Promise.resolve();

      expect(deps.notify).toHaveBeenCalledTimes(1);
      expect(deps.notify).toHaveBeenCalledWith({
        message:
          'Design queued for publishing into Meshery Catalog. Maintainers notified for review',
        event_type: 'success',
      });
    }
  });
});
