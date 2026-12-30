import { describe, it, expect, vi, beforeEach } from 'vitest';
import {
  createPerformanceFormChangeHandler,
  shouldDisablePerformanceTest,
} from './performance-handlers';

describe('performance-handlers: URL validation state', () => {
  const setProfileName = vi.fn();
  const setMeshName = vi.fn();
  const setC = vi.fn();
  const setQps = vi.fn();
  const setHeaders = vi.fn();
  const setCookies = vi.fn();
  const setContentType = vi.fn();
  const setReqBody = vi.fn();
  const setLoadGenerator = vi.fn();
  const setUrl = vi.fn();
  const setCaCertificate = vi.fn();
  const setAdditionalOptions = vi.fn();
  const setJsonError = vi.fn();
  const setDisableTest = vi.fn();
  const setUrlError = vi.fn();

  const buildHandler = (
    additionalOptions = '',
    url = '',
    getUrl?: () => string,
    editGuard?: Partial<{
      beginAdditionalOptionsEdit: () => number;
      isAdditionalOptionsEditCurrent: (version: number) => boolean;
    }>,
  ) =>
    createPerformanceFormChangeHandler({
      setProfileName,
      setMeshName,
      setC,
      setQps,
      setHeaders,
      setCookies,
      setContentType,
      setReqBody,
      setLoadGenerator,
      setUrl,
      setCaCertificate,
      setAdditionalOptions,
      setJsonError,
      setDisableTest,
      setUrlError,
      url,
      getUrl,
      additionalOptions,
      ...editGuard,
    });

  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('sets urlError and disableTest to true when an invalid URL is entered', () => {
    const handleChange = buildHandler();
    handleChange('url')({ target: { value: 'not-a-url' } });

    expect(setUrlError).toHaveBeenCalledWith(true);
    expect(setDisableTest).toHaveBeenCalledWith(true);
  });

  it('preserves urlError when editing an unrelated field after entering an invalid URL', () => {
    const handleChange = buildHandler();

    handleChange('url')({ target: { value: 'not-a-url' } });
    handleChange('qps')({ target: { value: '10' } });
    handleChange('profileName')({ target: { value: 'load-test-1' } });

    expect(setUrlError).toHaveBeenCalledTimes(1);
    expect(setUrlError).toHaveBeenCalledWith(true);
    expect(setUrlError).not.toHaveBeenCalledWith(false);
  });

  it('clears urlError and re-enables test when URL is cleared with valid additionalOptions JSON', () => {
    const handleChange = buildHandler('{"headers":{"Authorization":"Bearer token"}}');
    handleChange('url')({ target: { value: '' } });

    expect(setUrlError).toHaveBeenCalledWith(false);
    expect(setDisableTest).toHaveBeenCalledWith(false);
  });

  it('clears urlError and keeps test disabled when URL is cleared with empty additionalOptions', () => {
    const handleChange = buildHandler('');
    handleChange('url')({ target: { value: '' } });

    expect(setUrlError).toHaveBeenCalledWith(false);
    expect(setDisableTest).toHaveBeenCalledWith(true);
  });

  it('clears urlError and keeps test disabled when URL is cleared with invalid additionalOptions', () => {
    const handleChange = buildHandler('{invalid-json');
    handleChange('url')({ target: { value: '' } });

    expect(setUrlError).toHaveBeenCalledWith(false);
    expect(setDisableTest).toHaveBeenCalledWith(true);
  });

  it('clears urlError and enables test when a valid URL is entered with empty or valid additionalOptions', () => {
    const handleChange = buildHandler('');
    handleChange('url')({ target: { value: 'https://example.com' } });

    expect(setUrlError).toHaveBeenCalledWith(false);
    expect(setDisableTest).toHaveBeenCalledWith(false);
  });

  it('clears urlError but keeps test disabled when a valid URL is entered with invalid additionalOptions', () => {
    const handleChange = buildHandler('{invalid-json');
    handleChange('url')({ target: { value: 'https://example.com' } });

    expect(setUrlError).toHaveBeenCalledWith(false);
    expect(setDisableTest).toHaveBeenCalledWith(true);
  });

  it('disables the test when typed additional options become invalid after a valid URL', () => {
    const handleChange = buildHandler('', 'https://example.com');
    handleChange('additional_options')({
      target: { value: '{invalid-json', getAttribute: () => 'text' },
    });

    expect(setJsonError).toHaveBeenCalledWith(true);
    expect(setDisableTest).toHaveBeenCalledWith(true);
  });

  it('keeps the test disabled when typed additional options become valid while a nonempty URL is invalid', () => {
    const handleChange = buildHandler('', 'not-a-url');
    handleChange('additional_options')({
      target: { value: '{"profile":"fast"}', getAttribute: () => 'text' },
    });

    expect(setJsonError).toHaveBeenCalledWith(false);
    expect(setDisableTest).toHaveBeenCalledWith(true);
  });

  it('enables the test when typed additional options become valid with an empty URL', () => {
    const handleChange = buildHandler('', '');
    handleChange('additional_options')({
      target: { value: '{"profile":"fast"}', getAttribute: () => 'text' },
    });

    expect(setJsonError).toHaveBeenCalledWith(false);
    expect(setDisableTest).toHaveBeenCalledWith(false);
  });

  it('keeps the test disabled when a valid additionalOptions JSON exists and an invalid nonempty URL is entered', () => {
    const handleChange = buildHandler('{"profile":"fast"}', '');
    handleChange('url')({ target: { value: 'not-a-url' } });

    expect(setUrlError).toHaveBeenCalledWith(true);
    expect(setDisableTest).toHaveBeenCalledWith(true);
  });

  const uploadAdditionalOptionsFile = (content: string, url: string) => {
    const originalFileReader = globalThis.FileReader;
    class FileReaderMock {
      onload: ((event: any) => void) | null = null;

      readAsText() {
        this.onload?.({ target: { result: content } });
      }
    }
    globalThis.FileReader = FileReaderMock as any;

    try {
      const handleChange = buildHandler('', url);
      handleChange('additional_options')({
        target: {
          value: '',
          files: [{ name: 'options.json' }],
          getAttribute: () => 'file',
        },
      });
    } finally {
      globalThis.FileReader = originalFileReader;
    }
  };

  it('reconciles test enablement after an additional-options file upload', () => {
    uploadAdditionalOptionsFile('{invalid-json', 'https://example.com');

    expect(setAdditionalOptions).toHaveBeenCalledWith('{invalid-json');
    expect(setJsonError).toHaveBeenCalledWith(true);
    expect(setDisableTest).toHaveBeenCalledWith(true);
  });

  it('clears jsonError and reconciles test enablement after an empty-file upload', () => {
    uploadAdditionalOptionsFile('', 'https://example.com');

    expect(setAdditionalOptions).toHaveBeenCalledWith('');
    expect(setJsonError).toHaveBeenCalledWith(false);
    expect(setDisableTest).toHaveBeenCalledWith(false);

    vi.clearAllMocks();

    uploadAdditionalOptionsFile('', 'not-a-url');

    expect(setAdditionalOptions).toHaveBeenCalledWith('');
    expect(setJsonError).toHaveBeenCalledWith(false);
    expect(setDisableTest).toHaveBeenCalledWith(true);
  });

  it('keeps test disabled when a valid URL is entered with whitespace-only additionalOptions', () => {
    const handleChange = buildHandler('   ');
    handleChange('url')({ target: { value: 'https://example.com' } });

    expect(setUrlError).toHaveBeenCalledWith(false);
    expect(setDisableTest).toHaveBeenCalledWith(true);
  });

  it('uses the current URL when an empty-file upload completes after URL changes', () => {
    const originalFileReader = globalThis.FileReader;
    const readers: Array<{ onload: ((event: any) => void) | null }> = [];
    class PendingFileReaderMock {
      onload: ((event: any) => void) | null = null;
      readAsText() {
        readers.push(this);
      }
    }
    globalThis.FileReader = PendingFileReaderMock as any;

    try {
      let currentUrl = '';
      const handleChange = buildHandler('', currentUrl, () => currentUrl);
      handleChange('additional_options')({
        target: { value: '', files: [{ name: 'empty.json' }], getAttribute: () => 'file' },
      });

      currentUrl = 'https://example.com';
      readers[0].onload?.({ target: { result: '' } });

      expect(setJsonError).toHaveBeenCalledWith(false);
      expect(setDisableTest).toHaveBeenCalledWith(false);

      vi.clearAllMocks();

      currentUrl = 'https://example.com';
      const handleChangeReverse = buildHandler('', currentUrl, () => currentUrl);
      handleChangeReverse('additional_options')({
        target: { value: '', files: [{ name: 'empty.json' }], getAttribute: () => 'file' },
      });

      currentUrl = '';
      readers[1].onload?.({ target: { result: '' } });

      expect(setJsonError).toHaveBeenCalledWith(false);
      expect(setDisableTest).toHaveBeenCalledWith(true);
    } finally {
      globalThis.FileReader = originalFileReader;
    }
  });

  const withPendingFileReader = (
    run: (readers: Array<{ onload: ((event: any) => void) | null }>) => void,
  ) => {
    const originalFileReader = globalThis.FileReader;
    const readers: Array<{ onload: ((event: any) => void) | null }> = [];
    class PendingFileReaderMock {
      onload: ((event: any) => void) | null = null;
      readAsText() {
        readers.push(this);
      }
    }
    globalThis.FileReader = PendingFileReaderMock as any;
    try {
      run(readers);
    } finally {
      globalThis.FileReader = originalFileReader;
    }
  };

  const selectAdditionalOptionsFile = (
    handleChange: (name: string) => (event: any) => void,
    name: string,
  ) =>
    handleChange('additional_options')({
      target: { value: '', files: [{ name }], getAttribute: () => 'file' },
    });

  it('keeps the newest additional-options file when reads complete out of order', () => {
    withPendingFileReader((readers) => {
      const handleChange = buildHandler('', 'https://example.com');
      selectAdditionalOptionsFile(handleChange, 'older.json');
      selectAdditionalOptionsFile(handleChange, 'newer.json');

      readers[1].onload?.({ target: { result: '{"requestPerSecond":20}' } });
      readers[0].onload?.({ target: { result: '{"requestPerSecond":5}' } });

      expect(setAdditionalOptions).toHaveBeenCalledTimes(1);
      expect(setAdditionalOptions).toHaveBeenCalledWith('{"requestPerSecond":20}');
      expect(setJsonError).toHaveBeenCalledWith(false);
      expect(setDisableTest).toHaveBeenCalledWith(false);
    });
  });

  it('ignores a pending file read after a newer invalid manual edit', () => {
    withPendingFileReader((readers) => {
      const handleChange = buildHandler('', 'https://example.com');
      selectAdditionalOptionsFile(handleChange, 'options.json');
      handleChange('additional_options')({
        target: { value: '{', getAttribute: () => 'text' },
      });

      expect(setAdditionalOptions).toHaveBeenCalledWith('{');
      expect(setJsonError).toHaveBeenCalledWith(true);
      expect(setDisableTest).toHaveBeenCalledWith(true);
      vi.clearAllMocks();

      readers[0].onload?.({ target: { result: '{"requestPerSecond":5}' } });

      expect(setAdditionalOptions).not.toHaveBeenCalled();
      expect(setJsonError).not.toHaveBeenCalled();
      expect(setDisableTest).not.toHaveBeenCalled();
    });
  });

  it('keeps the guard across handlers recreated by a render', () => {
    withPendingFileReader((readers) => {
      let latestEditVersion = 0;
      const editGuard = {
        beginAdditionalOptionsEdit: () => ++latestEditVersion,
        isAdditionalOptionsEditCurrent: (version: number) => version === latestEditVersion,
      };
      const beforeRender = buildHandler('', 'https://example.com', undefined, editGuard);
      selectAdditionalOptionsFile(beforeRender, 'options.json');

      const afterRender = buildHandler('', 'https://example.com', undefined, editGuard);
      afterRender('additional_options')({
        target: { value: '{', getAttribute: () => 'text' },
      });
      vi.clearAllMocks();

      readers[0].onload?.({ target: { result: '{"requestPerSecond":5}' } });

      expect(setAdditionalOptions).not.toHaveBeenCalled();
      expect(setJsonError).not.toHaveBeenCalled();
      expect(setDisableTest).not.toHaveBeenCalled();
    });
  });

  it('ignores a lone beginAdditionalOptionsEdit callback and keeps local version tracking', () => {
    withPendingFileReader((readers) => {
      const begin = vi.fn(() => 7);
      const handleChange = buildHandler('', 'https://example.com', undefined, {
        beginAdditionalOptionsEdit: begin,
      });
      selectAdditionalOptionsFile(handleChange, 'options.json');
      readers[0].onload?.({ target: { result: '{"requestPerSecond":5}' } });

      expect(begin).not.toHaveBeenCalled();
      expect(setAdditionalOptions).toHaveBeenCalledWith('{"requestPerSecond":5}');
      expect(setJsonError).toHaveBeenCalledWith(false);
      expect(setDisableTest).toHaveBeenCalledWith(false);
    });
  });

  it('ignores a lone isAdditionalOptionsEditCurrent callback and keeps local stale-read rejection', () => {
    withPendingFileReader((readers) => {
      const isCurrent = vi.fn(() => true);
      const handleChange = buildHandler('', 'https://example.com', undefined, {
        isAdditionalOptionsEditCurrent: isCurrent,
      });
      selectAdditionalOptionsFile(handleChange, 'older.json');
      selectAdditionalOptionsFile(handleChange, 'newer.json');

      readers[0].onload?.({ target: { result: '{"requestPerSecond":5}' } });
      expect(setAdditionalOptions).not.toHaveBeenCalled();

      readers[1].onload?.({ target: { result: '{"requestPerSecond":20}' } });
      expect(isCurrent).not.toHaveBeenCalled();
      expect(setAdditionalOptions).toHaveBeenCalledTimes(1);
      expect(setAdditionalOptions).toHaveBeenCalledWith('{"requestPerSecond":20}');
    });
  });

  it('disables test for whitespace-only, non-string additionalOptions, or invalid nonempty URLs without throwing', () => {
    expect(shouldDisablePerformanceTest('https://example.com', '   ')).toBe(true);
    expect(shouldDisablePerformanceTest('https://example.com', { invalid: true })).toBe(true);
    expect(shouldDisablePerformanceTest('https://example.com', 123)).toBe(true);
    expect(shouldDisablePerformanceTest('https://example.com', null)).toBe(false);
    expect(shouldDisablePerformanceTest('not-a-url', null)).toBe(true);
    expect(shouldDisablePerformanceTest('not-a-url', '{"profile":"fast"}')).toBe(true);
    expect(shouldDisablePerformanceTest('', '{"profile":"fast"}')).toBe(false);
  });

  it('safely handles nullish, empty, or missing event targets without throwing', () => {
    const handleChange = buildHandler();
    expect(() => handleChange('url')(null as any)).not.toThrow();
    expect(() => handleChange('url')(undefined as any)).not.toThrow();
    expect(() => handleChange('url')({} as any)).not.toThrow();
    expect(() => handleChange('profileName')({} as any)).not.toThrow();
    expect(() => handleChange('caCertificate')({ target: {} } as any)).not.toThrow();
  });

  it('handles additional_options events when target lacks getAttribute method', () => {
    const handleChange = buildHandler('', 'https://example.com');
    // Without getAttribute, should fallback to target.type and parse valid json string
    expect(() =>
      handleChange('additional_options')({
        target: { value: '{"profile":"fast"}' },
      }),
    ).not.toThrow();
    expect(setJsonError).toHaveBeenCalledWith(false);
    expect(setDisableTest).toHaveBeenCalledWith(false);

    // Fallback when target.type === 'file'
    const originalFileReader = globalThis.FileReader;
    const readAsTextMock = vi.fn();
    class MockFileReader {
      readAsText = readAsTextMock;
      onload: ((event: any) => void) | null = null;
    }
    globalThis.FileReader = MockFileReader as any;

    try {
      expect(() =>
        handleChange('additional_options')({
          target: { type: 'file', files: [{ name: 'options.json' }] },
        }),
      ).not.toThrow();
      expect(readAsTextMock).toHaveBeenCalled();
    } finally {
      globalThis.FileReader = originalFileReader;
    }
  });
});
