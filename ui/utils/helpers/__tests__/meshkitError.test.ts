import { describe, expect, it } from 'vitest';
import { formatApiError, formatMeshkitErrorMarkdown, hasMeshkitError } from '../meshkitError';

// ---------------------------------------------------------------------------
// Unit tests for the MeshKit error formatter that backs `notifyApiError`.
//
// The schemas v1.2.2 baseQuery wrapper attaches a structured `meshkit`
// envelope on every non-2xx JSON response that matches the MeshKit shape.
// `formatApiError` turns that envelope into a markdown string the snackbar
// renders via `BasicMarkdown`. These tests guard:
//
//   1. Pure-string inputs and unknown shapes degrade safely.
//   2. A populated MeshKit envelope produces title + remediation list + code.
//   3. A minimal MeshKit envelope renders as just the bold title — no broken
//      "Try:" header or trailing whitespace.
// ---------------------------------------------------------------------------

describe('hasMeshkitError', () => {
  it('returns true for an RTK error carrying a meshkit object with a message', () => {
    expect(hasMeshkitError({ status: 500, data: {}, meshkit: { message: 'boom' } })).toBe(true);
  });

  it('returns false when meshkit is missing or malformed', () => {
    expect(hasMeshkitError({ status: 500, data: 'plain' })).toBe(false);
    expect(hasMeshkitError({ meshkit: {} })).toBe(false);
    expect(hasMeshkitError(null)).toBe(false);
    expect(hasMeshkitError(undefined)).toBe(false);
    expect(hasMeshkitError('string error')).toBe(false);
  });
});

describe('formatMeshkitErrorMarkdown', () => {
  it('renders the message as a bold title', () => {
    const md = formatMeshkitErrorMarkdown({ message: 'Workspace name already taken' });
    expect(md).toBe('**Workspace name already taken**');
  });

  it('includes a Try: section when remediations are present', () => {
    const md = formatMeshkitErrorMarkdown({
      message: 'Failed to publish design',
      suggestedRemediation: ['Re-run with a unique name', 'Check catalog permissions'],
    });
    expect(md).toContain('**Failed to publish design**');
    expect(md).toContain('*Try:*');
    expect(md).toContain('- Re-run with a unique name');
    expect(md).toContain('- Check catalog permissions');
  });

  it('emits a muted code reference when meshkit.code is set', () => {
    const md = formatMeshkitErrorMarkdown({
      message: 'Connection refused',
      code: 'meshery-server-1033',
    });
    expect(md).toContain('`meshery-server-1033`');
  });

  it('skips empty remediation entries', () => {
    const md = formatMeshkitErrorMarkdown({
      message: 'Bad request',
      suggestedRemediation: ['', '   ', 'Fix the body'],
    });
    expect(md).toContain('- Fix the body');
    expect(md).not.toMatch(/^- *$/m);
  });

  it('falls back to the supplied title when meshkit.message is empty', () => {
    const md = formatMeshkitErrorMarkdown({ message: '' }, 'Failed to create workspace');
    expect(md).toBe('**Failed to create workspace**');
  });

  it('does not throw when suggestedRemediation is not an array', () => {
    const md = formatMeshkitErrorMarkdown({
      message: 'Malformed remediation',
      suggestedRemediation: 'try again' as unknown as string[],
    });
    expect(md).toBe('**Malformed remediation**');
  });

  it('ignores remediation entries whose getters throw', () => {
    const suggestedRemediation = ['Unreadable', 'Retry the operation'];
    Object.defineProperty(suggestedRemediation, '0', {
      get() {
        throw new Error('remediation unavailable');
      },
    });

    const meshkit = { message: 'Readable message', suggestedRemediation };
    expect(formatMeshkitErrorMarkdown(meshkit)).toBe(
      '**Readable message**\n\n*Try:*\n- Retry the operation',
    );
    expect(formatApiError({ meshkit }, 'Fallback title').message).toBe(
      '**Readable message**\n\n*Try:*\n- Retry the operation',
    );
  });

  it('keeps the readable message when remediation array proxies throw', () => {
    const lengthTrapping = new Proxy<string[]>([], {
      get(target, property, receiver) {
        if (property === 'length') throw new Error('remediation length unavailable');
        return Reflect.get(target, property, receiver);
      },
    });
    const revoked = Proxy.revocable<string[]>([], {});
    revoked.revoke();

    for (const suggestedRemediation of [lengthTrapping, revoked.proxy]) {
      const meshkit = { message: 'Readable message', suggestedRemediation };
      expect(formatMeshkitErrorMarkdown(meshkit)).toBe('**Readable message**');
      expect(formatApiError({ meshkit }, 'Fallback title').message).toBe('**Readable message**');
    }
  });

  it('keeps the readable message when optional detail getters throw', () => {
    const meshkit = { message: 'Readable message' };
    Object.defineProperty(meshkit, 'suggestedRemediation', {
      get() {
        throw new Error('remediation unavailable');
      },
    });
    Object.defineProperty(meshkit, 'code', {
      get() {
        throw new Error('code unavailable');
      },
    });

    expect(formatMeshkitErrorMarkdown(meshkit)).toBe('**Readable message**');
    expect(formatApiError({ meshkit }, 'Fallback title').message).toBe('**Readable message**');
  });

  it('uses the supplied fallback when the message getter throws', () => {
    const meshkit: { message: string } = { message: 'Unreadable message' };
    Object.defineProperty(meshkit, 'message', {
      get() {
        throw new Error('message unavailable');
      },
    });

    expect(formatMeshkitErrorMarkdown(meshkit, 'Fallback title')).toBe('**Fallback title**');
  });

  it('omits whitespace-only or non-string meshkit.code values', () => {
    expect(formatMeshkitErrorMarkdown({ message: 'Blank code', code: '   ' })).toBe(
      '**Blank code**',
    );
    expect(
      formatMeshkitErrorMarkdown({
        message: 'Numeric code',
        code: 1234 as unknown as string,
      }),
    ).toBe('**Numeric code**');
  });
});

describe('formatApiError', () => {
  it('renders MeshKit metadata when the envelope is present', () => {
    const error = {
      status: 409,
      data: { error: 'duplicate' },
      meshkit: {
        message: 'Workspace "demo" already exists',
        code: 'meshery-server-1014',
        suggestedRemediation: ['Pick a different name'],
      },
    };
    const result = formatApiError(error, 'Failed to create workspace');
    expect(result.meshkit).toBeDefined();
    expect(result.message).toContain('**Workspace "demo" already exists**');
    expect(result.message).toContain('- Pick a different name');
    expect(result.message).toContain('`meshery-server-1014`');
  });

  // Since @meshery/schemas v1.3.37 (meshery/schemas#1081) the baseQuery wrapper
  // populates the MeshKit detail arrays on `error.meshkit` directly - camelCase,
  // with a snake_case fallback - so `formatApiError` reads them straight off the
  // envelope. The real transform is exercised end-to-end in
  // `meshkitErrorChain.test.ts`; these pin the rendering in isolation.
  it('surfaces every detail array carried on the envelope', () => {
    const result = formatApiError({
      status: 403,
      data: { error: 'Unable to create the environment' },
      meshkit: {
        message: 'Unable to create the environment',
        code: 'meshery-server-1448',
        probableCause: ['Missing permission.'],
        suggestedRemediation: ['Ask an owner for the Environment role.'],
        longDescription: ['The provider rejected the request.'],
      },
    });

    expect(result.message).toContain('*Try:*');
    expect(result.message).toContain('- Ask an owner for the Environment role.');
    expect(result.meshkit?.probableCause).toEqual(['Missing permission.']);
    expect(result.meshkit?.longDescription).toEqual(['The provider rejected the request.']);
  });

  it('renders no Try: section when the envelope carries no remediations', () => {
    const result = formatApiError({
      status: 500,
      data: { error: 'boom' },
      meshkit: { message: 'boom' },
    });

    expect(result.message).toBe('**boom**');
    expect(result.meshkit?.suggestedRemediation).toBeUndefined();
  });

  it('falls back to FetchBaseQueryError.data string', () => {
    const result = formatApiError(
      { status: 500, data: 'internal server error' },
      'Failed to create workspace',
    );
    expect(result.meshkit).toBeUndefined();
    expect(result.message).toBe('internal server error');
  });

  it('falls back to nested data.error', () => {
    const result = formatApiError({ status: 400, data: { error: 'bad input' } });
    expect(result.message).toBe('bad input');
  });

  it('falls back to a SerializedError.message', () => {
    const result = formatApiError(new Error('network down'), 'Request failed');
    expect(result.message).toBe('network down');
  });

  it('uses fallbackTitle when no payload information is available', () => {
    const result = formatApiError({}, 'Failed to load workspaces');
    expect(result.message).toBe('Failed to load workspaces');
  });

  it('uses a generic fallback when nothing is supplied', () => {
    const result = formatApiError(undefined);
    expect(result.message).toBe('An unexpected error occurred');
  });

  it('does not throw on a malformed MeshKit envelope with non-array suggestedRemediation', () => {
    const result = formatApiError(
      { status: 500, meshkit: { message: 'Server failed', suggestedRemediation: 'retry' } },
      'Fallback title',
    );
    expect(result.message).toBe('**Server failed**');
  });

  it('ignores empty or whitespace-only error strings and falls back cleanly', () => {
    expect(formatApiError({ status: 500, data: { message: '' } }, 'Failed to load').message).toBe(
      'Failed to load',
    );
    expect(
      formatApiError({ status: 500, data: { error: '   ', message: 'Real error' } }, 'Fallback')
        .message,
    ).toBe('Real error');
    expect(formatApiError(new Error('   '), 'Operation failed').message).toBe('Operation failed');
    expect(formatApiError('   ', '   ').message).toBe('An unexpected error occurred');
  });

  it('fails closed when error getters throw', () => {
    const throwingMeshkit = {};
    Object.defineProperty(throwingMeshkit, 'meshkit', {
      get() {
        throw new Error('meshkit getter failed');
      },
    });

    const throwingData = {};
    Object.defineProperty(throwingData, 'data', {
      get() {
        throw new Error('data getter failed');
      },
    });

    const throwingMessage = {};
    Object.defineProperty(throwingMessage, 'message', {
      get() {
        throw new Error('message getter failed');
      },
    });

    expect(formatApiError(throwingMeshkit, 'Failed to save')).toEqual({
      message: 'Failed to save',
    });
    expect(formatApiError(throwingMeshkit)).toEqual({
      message: 'An unexpected error occurred',
    });
    expect(formatApiError(throwingData, 'Custom fallback')).toEqual({
      message: 'Custom fallback',
    });
    expect(formatApiError(throwingMessage, '   ')).toEqual({
      message: 'An unexpected error occurred',
    });
  });

  it('uses the normalized default fallback when meshkit.message is blank', () => {
    expect(formatApiError({ meshkit: { message: '   ' } }).message).toBe(
      '**An unexpected error occurred**',
    );
    expect(formatApiError({ meshkit: { message: '   ' } }, '   ').message).toBe(
      '**An unexpected error occurred**',
    );
    expect(formatApiError({ meshkit: { message: '   ' } }, 'Failed to save').message).toBe(
      '**Failed to save**',
    );
  });

  it('prefers the caller fallback over raw payload text for a blank MeshKit message', () => {
    expect(
      formatApiError(
        {
          status: 403,
          data: { error: 'Raw server detail' },
          meshkit: { message: ' ' },
        },
        'Unable to create environment',
      ).message,
    ).toBe('**Unable to create environment**');
  });

  it('reads a meshkit getter only once', () => {
    const meshkit = { message: 'Readable message' };
    let reads = 0;
    const error = {};
    Object.defineProperty(error, 'meshkit', {
      get() {
        reads += 1;
        if (reads === 1) return meshkit;
        throw new Error('second read unavailable');
      },
    });

    expect(formatApiError(error, 'Fallback title').message).toBe('**Readable message**');
    expect(reads).toBe(1);
  });

  it('uses the caller fallback instead of raw payload text when meshkit.message throws', () => {
    const meshkit = { message: 'Unreadable message' };
    Object.defineProperty(meshkit, 'message', {
      get() {
        throw new Error('message unavailable');
      },
    });

    expect(
      formatApiError(
        { data: { error: 'Raw server detail' }, meshkit },
        'Unable to create environment',
      ).message,
    ).toBe('**Unable to create environment**');
  });
});
