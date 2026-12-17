import { describe, expect, it } from 'vitest';
import { describeConsoleClosed, describeConsoleError, isTransientCapabilityError } from '../errors';

describe('isTransientCapabilityError', () => {
  it('treats a wrapped driver initialization failure as definitive even on HTTP 500', () => {
    expect(
      isTransientCapabilityError({
        status: 500,
        meshkit: { code: 'meshery-server-1514', message: 'Could not initialize the driver' },
      }),
    ).toBe(false);
  });

  it('preserves the session on a temporary service outage', () => {
    expect(isTransientCapabilityError({ status: 503 })).toBe(true);
  });
});

describe('describeConsoleError', () => {
  it('explains a missing target as a stale MeshSync view, not a generic failure', () => {
    // This is the case a user actually hits: Kanvas draws a pod from MeshSync's
    // cache, the cluster deleted it, and the capabilities call 404s.
    const described = describeConsoleError(
      {
        status: 404,
        meshkit: {
          message: 'Console target not found',
          code: 'meshery-server-1509',
          suggestedRemediation: ['Refresh the resource list.'],
        },
      },
      'meshery-nats-0',
    );

    expect(described.message).toContain('meshery-nats-0');
    expect(described.message).toContain('no longer exists');
    expect(described.detail).toContain('MeshSync');
    expect(described.code).toBe('meshery-server-1509');
    expect(described.suggestedRemediation).toEqual(['Refresh the resource list.']);
  });

  it('keeps the whole MeshKit envelope, not just its first remediation', () => {
    const described = describeConsoleError({
      status: 403,
      meshkit: {
        message: 'Not authorized to open this console',
        code: 'meshery-server-1516',
        longDescription: ['The target refused the connection’s credentials.'],
        probableCause: ['RBAC denies `pods/exec`.', 'The token expired.'],
        suggestedRemediation: ['Grant the missing permission.', 'Re-register the connection.'],
      },
    });

    expect(described).toMatchObject({
      message: 'Not authorized to open this console',
      code: 'meshery-server-1516',
      longDescription: ['The target refused the connection’s credentials.'],
      probableCause: ['RBAC denies `pods/exec`.', 'The token expired.'],
      suggestedRemediation: ['Grant the missing permission.', 'Re-register the connection.'],
    });
    expect(described.referenceUrl).toMatch(/\/reference\/error-codes#meshery-server-1516$/);
  });

  it('names a transport failure as such', () => {
    expect(describeConsoleError({ status: 'FETCH_ERROR' }).message).toContain(
      'Could not reach the Meshery server',
    );
  });

  it('degrades to a generic message when the server said nothing useful', () => {
    expect(describeConsoleError(undefined).message).toBe(
      'Could not determine what this resource supports.',
    );
    expect(describeConsoleError({ status: 500 }).message).toBe(
      'Could not determine what this resource supports.',
    );
  });
});

describe('describeConsoleClosed', () => {
  it('reports nothing for a console that ended as intended', () => {
    expect(describeConsoleClosed(null)).toBeNull();
    expect(describeConsoleClosed({ graceful: true, opened: true, exitCode: 1 })).toBeNull();
  });

  it('carries the server’s code and links it to the error reference', () => {
    const described = describeConsoleClosed({
      graceful: false,
      opened: false,
      code: 'meshery-server-1512',
      message: 'Too many concurrent consoles',
    });

    expect(described?.message).toBe('Too many concurrent consoles');
    expect(described?.code).toBe('meshery-server-1512');
    expect(described?.referenceUrl).toMatch(/#meshery-server-1512$/);
  });

  it('explains a missing target over the socket as it does over REST', () => {
    const described = describeConsoleClosed(
      { graceful: false, opened: false, code: 'meshery-server-1509', message: 'not found' },
      'web-0',
    );

    expect(described?.message).toContain('"web-0" no longer exists');
    expect(described?.detail).toContain('MeshSync');
  });

  it('tells a console that never opened from one that dropped', () => {
    expect(describeConsoleClosed({ graceful: false, opened: false })?.message).toContain(
      'Could not connect to the console',
    );
    expect(describeConsoleClosed({ graceful: false, opened: true })?.message).toBe(
      'The connection to the console was lost.',
    );
  });
});
