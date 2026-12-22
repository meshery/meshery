import { afterEach, expect, it, vi } from 'vitest';
import resetDatabase from './ResetDatabaseQuery';

// Vitest does not run Next's Relay tag transform; use the checked-in compiled query.
vi.mock('react-relay', async (importOriginal) => {
  const actual = await importOriginal<typeof import('react-relay')>();
  const { default: request } = await import('./__generated__/ResetDatabaseQuery.graphql');
  return { ...actual, graphql: () => request };
});

afterEach(() => vi.unstubAllGlobals());

it('passes a serialized workspace index error code to the Relay error callback', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn().mockResolvedValue(
      new Response(
        JSON.stringify({
          data: null,
          errors: [
            {
              message:
                'meshery-server-1531: Meshery Server could not index workspace design mappings',
              path: ['resyncCluster'],
            },
          ],
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      ),
    ),
  );

  const error = await new Promise<unknown>((resolve, reject) => {
    resetDatabase({
      selector: { clearDB: 'true', ReSync: 'true', hardReset: 'true' } as any,
      k8scontextID: '',
    }).subscribe({ error: resolve, next: () => reject(new Error('unexpected successful reset')) });
  });

  expect(error).toMatchObject({
    source: { errors: [{ message: expect.stringContaining('meshery-server-1531') }] },
  });
  expect(String(error)).toContain('meshery-server-1531');
});
