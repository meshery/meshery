import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { SistentThemeProvider } from '@sistent/sistent';
import { expect, it, vi } from 'vitest';

const { sentBodies, updateView } = vi.hoisted(() => {
  const sentBodies: string[] = [];
  // Serialize the body as a real request does, so an unserializable body fails.
  const updateView = ({ body }: any) => ({
    unwrap: async () => {
      sentBodies.push(JSON.stringify(body));
    },
  });
  return { sentBodies, updateView };
});

vi.mock('@/rtk-query/view', () => ({
  useGetViewQuery: () => ({
    data: { id: 'v1', userId: 'user-1', metadata: { notes: 'old notes' } },
  }),
  useUpdateViewVisibilityMutation: () => [updateView],
}));
vi.mock('@/rtk-query/user', () => ({
  useGetLoggedInUserQuery: () => ({ data: { id: 'user-1' } }),
  useGetUserProfileSummaryByIdQuery: () => ({ data: {} }),
}));
vi.mock('@/utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify: vi.fn() }),
  useNotificationHandlers: () => ({ notifyApiError: vi.fn() }),
}));
vi.mock('./SpacesSwitcher/hooks', () => ({
  handleUpdateViewVisibility: vi.fn(),
  viewPath: () => '/views/v1',
}));
vi.mock('@/store/ProviderStoreWrapper', () => ({
  default: ({ children }: any) => <>{children}</>,
}));
vi.mock('../general/Markdown', () => ({
  MDEditor: ({ value, onChange }: any) => (
    <textarea data-testid="md-editor" value={value} onChange={(e) => onChange(e.target.value)} />
  ),
}));

import { ViewInfoModal_ } from './ViewInfoModal';

// Uses the real RJSFWrapper, which reports form changes only after a 400ms debounce.
it('saves the latest notes when Save is clicked right after typing', async () => {
  const closeModal = vi.fn();
  render(
    <SistentThemeProvider>
      <ViewInfoModal_ open closeModal={closeModal} viewId="v1" viewName="My View" metadata={{}} />
    </SistentThemeProvider>,
  );
  const editor = await screen.findByTestId('md-editor', {}, { timeout: 5000 });
  await waitFor(() => expect(editor).toHaveValue('old notes'));

  fireEvent.change(editor, { target: { value: 'new notes' } });
  fireEvent.click(screen.getByRole('button', { name: 'Save' }));

  await waitFor(() => expect(sentBodies).toEqual(['{"metadata":{"notes":"new notes"}}']));
  expect(closeModal).toHaveBeenCalled();
});
