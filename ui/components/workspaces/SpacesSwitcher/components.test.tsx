import React from 'react';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const { notify, importDesign, assignDesignToWorkspace, getAllUsers } = vi.hoisted(() => ({
  notify: vi.fn(),
  importDesign: vi.fn(),
  assignDesignToWorkspace: vi.fn(),
  getAllUsers: vi.fn(),
}));

vi.mock('@/utils/hooks/useNotification', () => ({ useNotification: () => ({ notify }) }));
vi.mock('@/rtk-query/design', () => ({ useImportDesignMutation: () => [importDesign] }));
vi.mock('@/rtk-query/workspace', () => ({
  useAssignDesignToWorkspaceMutation: () => [assignDesignToWorkspace],
}));
vi.mock('@/rtk-query/user', () => ({ getAllUsers: (...args: unknown[]) => getAllUsers(...args) }));
vi.mock('@/store/slices/mesheryUi', () => ({ updateProgress: vi.fn() }));
vi.mock('@/utils/context/WorkspaceModalContextProvider', () => ({
  WorkspaceModalContext: React.createContext({}),
}));
vi.mock('@/components/designs/import-design-request', () => ({
  buildImportDesignRequestBody: async () => ({ requestBody: {} }),
}));
vi.mock('@/components/designs/ImportDesignModal', () => ({
  ImportDesignModal: ({ handleImportDesign }: any) => (
    <button onClick={() => handleImportDesign({ name: 'demo' })}>Submit import</button>
  ),
}));

import { SistentThemeProvider } from '@sistent/sistent';
import { ImportButton, UserSearchAutoComplete } from './components';

// Mirrors an RTK Query mutation: the returned promise never rejects, only unwrap() does.
const mutationResult = (result: { data?: unknown; error?: unknown }) =>
  Object.assign(Promise.resolve(result), {
    unwrap: () => ('error' in result ? Promise.reject(result.error) : Promise.resolve(result.data)),
  });

const importIntoWorkspace = async (refetch: () => void) => {
  render(
    <SistentThemeProvider>
      <ImportButton workspaceId="ws-1" refetch={refetch} permissionKey={undefined} />
    </SistentThemeProvider>,
  );
  fireEvent.click(screen.getByRole('button'));
  fireEvent.click(await screen.findByText('Submit import'));
  await waitFor(() => expect(refetch).toHaveBeenCalled());
};

const errorMessages = () =>
  notify.mock.calls.map(([n]) => n).filter((n) => n.event_type.type === 'error');

describe('ImportButton', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    importDesign.mockReturnValue(mutationResult({ data: [{ id: 'design-1' }] }));
  });

  it.each([
    ['server message', { status: 403, data: 'permission denied' }, 'permission denied'],
    ['status only', { status: 500 }, 'Request failed with status 500'],
  ])(
    'reports why the design was not added and still refetches (%s)',
    async (_name, error, reason) => {
      assignDesignToWorkspace.mockReturnValue(mutationResult({ error }));
      const refetch = vi.fn();

      await importIntoWorkspace(refetch);

      expect(errorMessages()).toEqual([
        expect.objectContaining({
          message: `"demo" was imported but could not be added to the workspace\n\n${reason}`,
        }),
      ]);
      expect(refetch).toHaveBeenCalledTimes(1);
      expect(screen.queryByText('Submit import')).not.toBeInTheDocument();
    },
  );

  it.each([
    ['empty array', []],
    ['undefined response', undefined],
    ['entry without id', [{}]],
  ])(
    'reports a missing design ID without calling assignDesignToWorkspace (%s)',
    async (_name, data) => {
      importDesign.mockReturnValue(mutationResult({ data }));
      const refetch = vi.fn();

      await importIntoWorkspace(refetch);

      expect(assignDesignToWorkspace).not.toHaveBeenCalled();
      expect(errorMessages()).toEqual([
        expect.objectContaining({
          message:
            '"demo" was imported but could not be added to the workspace\n\nThe server did not return the design ID',
        }),
      ]);
      expect(refetch).toHaveBeenCalledTimes(1);
      expect(screen.queryByText('Submit import')).not.toBeInTheDocument();
    },
  );

  it('refetches the workspace only after the design has been added to it', async () => {
    let finishAssignment: () => void = () => {};
    assignDesignToWorkspace.mockReturnValue({
      unwrap: () => new Promise<void>((resolve) => (finishAssignment = resolve)),
    });
    const refetch = vi.fn();

    const imported = importIntoWorkspace(refetch);
    await waitFor(() => expect(assignDesignToWorkspace).toHaveBeenCalled());
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(refetch).not.toHaveBeenCalled();

    finishAssignment();
    await imported;

    expect(assignDesignToWorkspace).toHaveBeenCalledWith({
      workspaceId: 'ws-1',
      designId: 'design-1',
    });
    expect(errorMessages()).toEqual([]);
  });
});

interface Deferred<T> {
  promise: Promise<T>;
  resolve: (value: T) => void;
  reject: (reason?: unknown) => void;
}

const createDeferred = <T,>(): Deferred<T> => {
  let resolve!: (value: T) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
};

const renderAuthorSearch = () =>
  render(
    <SistentThemeProvider>
      <UserSearchAutoComplete handleAuthorChange={vi.fn()} />
    </SistentThemeProvider>,
  );

const userResult = (
  users: Array<{
    id: string;
    firstName?: string;
    lastName?: string;
    email: string;
    deletedAt?: string | null;
  }>,
) => ({
  data: { data: users },
  isSuccess: true,
  isError: false,
});

describe('UserSearchAutoComplete', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    getAllUsers.mockResolvedValue(userResult([]));
  });

  it('ignores out-of-order responses so stale results do not overwrite newer ones', async () => {
    const reqAl = createDeferred<ReturnType<typeof userResult>>();
    const reqAlice = createDeferred<ReturnType<typeof userResult>>();

    getAllUsers.mockImplementation(({ search }: { search: string }) => {
      if (search === 'al') return reqAl.promise;
      if (search === 'alice') return reqAlice.promise;
      return Promise.resolve(userResult([]));
    });

    renderAuthorSearch();
    const input = screen.getByRole('combobox', { name: 'Author' });

    fireEvent.focus(input);
    fireEvent.mouseDown(input);
    fireEvent.change(input, { target: { value: 'al' } });
    fireEvent.change(input, { target: { value: 'alice' } });
    expect(getAllUsers.mock.calls.map(([arg]) => arg.search)).toEqual(['', 'al', 'alice']);

    await act(async () => {
      reqAlice.resolve(userResult([{ id: '2', firstName: 'Alice', email: 'alice@example.com' }]));
      await reqAlice.promise;
    });

    expect(await screen.findByText('alice@example.com')).toBeInTheDocument();

    await act(async () => {
      reqAl.resolve(
        userResult([
          { id: '1', firstName: 'Albert', email: 'albert@example.com' },
          { id: '3', firstName: 'Alex', email: 'alex@example.com' },
        ]),
      );
      await reqAl.promise;
    });

    expect(screen.getByText('alice@example.com')).toBeInTheDocument();
    expect(screen.queryByText('albert@example.com')).not.toBeInTheDocument();
    expect(screen.queryByText('alex@example.com')).not.toBeInTheDocument();
  });

  it('keeps the loading indicator visible while a newer request is still pending', async () => {
    const reqA = createDeferred<ReturnType<typeof userResult>>();
    const reqAb = createDeferred<ReturnType<typeof userResult>>();

    getAllUsers.mockImplementation(({ search }: { search: string }) => {
      if (search === 'a') return reqA.promise;
      if (search === 'ab') return reqAb.promise;
      return Promise.resolve(userResult([]));
    });

    renderAuthorSearch();
    const input = screen.getByRole('combobox', { name: 'Author' });

    fireEvent.focus(input);
    fireEvent.mouseDown(input);
    fireEvent.change(input, { target: { value: 'a' } });
    fireEvent.change(input, { target: { value: 'ab' } });

    expect(screen.getByRole('progressbar')).toBeInTheDocument();

    await act(async () => {
      reqA.resolve(userResult([{ id: '1', firstName: 'A', email: 'a@example.com' }]));
      await reqA.promise;
    });

    expect(screen.getByRole('progressbar')).toBeInTheDocument();
    expect(screen.queryByText('a@example.com')).not.toBeInTheDocument();

    await act(async () => {
      reqAb.resolve(userResult([{ id: '2', firstName: 'Ab', email: 'ab@example.com' }]));
      await reqAb.promise;
    });

    await waitFor(() => expect(screen.queryByRole('progressbar')).not.toBeInTheDocument());
    expect(screen.getByText('ab@example.com')).toBeInTheDocument();
  });

  it('ignores in-flight responses that settle after the dropdown closes', async () => {
    const reqBob = createDeferred<ReturnType<typeof userResult>>();

    getAllUsers.mockImplementation(({ search }: { search: string }) => {
      if (search === 'bob') return reqBob.promise;
      return Promise.resolve(userResult([]));
    });

    renderAuthorSearch();
    const input = screen.getByRole('combobox', { name: 'Author' });

    fireEvent.focus(input);
    fireEvent.mouseDown(input);
    fireEvent.change(input, { target: { value: 'bob' } });
    expect(screen.getByRole('progressbar')).toBeInTheDocument();

    fireEvent.keyDown(input, { key: 'Escape' });
    expect(screen.queryByRole('progressbar')).not.toBeInTheDocument();

    await act(async () => {
      reqBob.resolve(userResult([{ id: '4', firstName: 'Bob', email: 'bob@example.com' }]));
      await reqBob.promise;
    });

    // Re-opening after close must not surface stale results from before close;
    // keep the new open request pending so we inspect the state immediately on open.
    const reqReopen = createDeferred<ReturnType<typeof userResult>>();
    getAllUsers.mockReturnValueOnce(reqReopen.promise);
    fireEvent.mouseDown(input);
    expect(screen.queryByText('bob@example.com')).not.toBeInTheDocument();
  });

  it('handles resolved RTK Query error results without throwing a TypeError', async () => {
    const consoleErrorSpy = vi.spyOn(console, 'error').mockImplementation(() => {});
    const queryError = { status: 500, data: { message: 'boom' } };
    getAllUsers.mockResolvedValue({
      data: undefined,
      error: queryError,
      isError: true,
    });

    renderAuthorSearch();
    const input = screen.getByRole('combobox', { name: 'Author' });

    fireEvent.focus(input);
    fireEvent.mouseDown(input);
    fireEvent.change(input, { target: { value: 'carol' } });

    await waitFor(() => expect(screen.queryByRole('progressbar')).not.toBeInTheDocument());
    expect(consoleErrorSpy).toHaveBeenCalledWith('Failed to fetch users', queryError);
    expect(consoleErrorSpy.mock.calls.some(([, err]) => err instanceof TypeError)).toBe(false);

    consoleErrorSpy.mockRestore();
  });

  it('ignores responses that settle after unmount', async () => {
    const consoleErrorSpy = vi.spyOn(console, 'error').mockImplementation(() => {});
    const req = createDeferred<ReturnType<typeof userResult>>();
    getAllUsers.mockImplementation(({ search }: { search: string }) =>
      search === 'dave' ? req.promise : Promise.resolve(userResult([])),
    );

    const { unmount } = renderAuthorSearch();
    const input = screen.getByRole('combobox', { name: 'Author' });

    fireEvent.focus(input);
    fireEvent.mouseDown(input);
    fireEvent.change(input, { target: { value: 'dave' } });
    unmount();

    await act(async () => {
      req.reject(new Error('late failure'));
      await req.promise.catch(() => {});
    });

    expect(consoleErrorSpy).not.toHaveBeenCalled();
    consoleErrorSpy.mockRestore();
  });

  it.each([
    [
      'an ISO timestamp string',
      '2026-01-15T12:00:00Z',
      'ada@example.com (deleted)',
      'Ada Lovelace',
    ],
    ['null', null, 'Ada Lovelace', 'ada@example.com (deleted)'],
  ])('shows the matching label when deletedAt is %s', async (_name, deletedAt, shown, hidden) => {
    getAllUsers.mockResolvedValue(
      userResult([
        {
          id: 'user-1',
          firstName: 'Ada',
          lastName: 'Lovelace',
          email: 'ada@example.com',
          deletedAt,
        },
      ]),
    );

    renderAuthorSearch();
    await userEvent.type(screen.getByRole('combobox', { name: 'Author' }), 'ada');

    expect(await screen.findByText(shown)).toBeInTheDocument();
    expect(screen.queryByText(hidden)).not.toBeInTheDocument();
  });
});
