import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const { notify, importDesign, assignDesignToWorkspace } = vi.hoisted(() => ({
  notify: vi.fn(),
  importDesign: vi.fn(),
  assignDesignToWorkspace: vi.fn(),
}));

vi.mock('@/utils/hooks/useNotification', () => ({ useNotification: () => ({ notify }) }));
vi.mock('@/rtk-query/design', () => ({ useImportDesignMutation: () => [importDesign] }));
vi.mock('@/rtk-query/workspace', () => ({
  useAssignDesignToWorkspaceMutation: () => [assignDesignToWorkspace],
}));
vi.mock('@/rtk-query/user', () => ({ getAllUsers: vi.fn() }));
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
import { ImportButton } from './components';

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
