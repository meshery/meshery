import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { SistentThemeProvider } from '@sistent/sistent';

// The toolbar's module also defines components that call these RTK Query
// hooks and the Redux store; the toolbar itself uses none of them.
vi.mock('@/rtk-query/user', () => ({ getAllUsers: vi.fn() }));
vi.mock('@/rtk-query/design', () => ({ useImportDesignMutation: () => [vi.fn(), {}] }));
vi.mock('@/rtk-query/workspace', () => ({
  useAssignDesignToWorkspaceMutation: () => [vi.fn(), {}],
}));
vi.mock('@/utils/hooks/useNotification', () => ({ useNotification: () => ({ notify: vi.fn() }) }));
vi.mock('@/store/slices/mesheryUi', () => ({ updateProgress: vi.fn() }));
vi.mock('@/components/designs/ImportDesignModal', () => ({ ImportDesignModal: () => null }));
// Its real import graph reaches the navigator's JSX-in-.js icons, which the
// test transform cannot parse.
vi.mock('@/components/designs/import-design-request', () => ({
  buildImportDesignRequestBody: vi.fn(),
}));

import { MultiContentSelectToolbar } from '@/components/workspaces/SpacesSwitcher/components';
import { WorkspaceModalContext } from '@/utils/context/WorkspaceModalContextProvider';
import { RESOURCE_TYPE } from '@/utils/Enum';

const renderToolbar = (setMultiSelectedContent = vi.fn()) =>
  render(
    <SistentThemeProvider>
      <WorkspaceModalContext.Provider
        value={
          {
            multiSelectedContent: [{ id: 'd1', name: 'design one' }],
            setMultiSelectedContent,
          } as any
        }
      >
        <MultiContentSelectToolbar
          type={RESOURCE_TYPE.DESIGN}
          handleContentMove={vi.fn()}
          handleDownload={vi.fn()}
          handleViewDownload={vi.fn()}
          handleDelete={vi.fn()}
          handleShare={vi.fn()}
          refetch={vi.fn()}
        />
      </WorkspaceModalContext.Provider>
    </SistentThemeProvider>,
  );

describe('MultiContentSelectToolbar', () => {
  it('names the clear-selection button and clears the selection when it is clicked', () => {
    const setMultiSelectedContent = vi.fn();
    renderToolbar(setMultiSelectedContent);
    fireEvent.click(screen.getByRole('button', { name: 'Clear selection' }));
    expect(setMultiSelectedContent).toHaveBeenCalledWith([]);
  });
});
