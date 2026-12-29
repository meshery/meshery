import React from 'react';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { SistentThemeProvider } from '@sistent/sistent';

// The bug sits between the page's selection, the card and its flip state, so
// these tests keep all three real and stub only the data and the prompt.
const { list, pages, deleteEnvironment } = vi.hoisted(() => {
  const page = (...names: string[]) => ({
    environments: names.map((name) => ({ id: name, name, description: '' })),
    totalCount: 12,
  });
  return {
    list: { isFetching: false },
    pages: [page('alpha', 'beta'), page('gamma')],
    deleteEnvironment: vi.fn(() => ({ unwrap: () => Promise.resolve() })),
  };
});

vi.mock('../../rtk-query/environments', () => ({
  useCreateEnvironmentMutation: () => [vi.fn(), {}],
  useUpdateEnvironmentMutation: () => [vi.fn(), {}],
  useDeleteEnvironmentMutation: () => [deleteEnvironment],
  useAddConnectionToEnvironmentMutation: () => [vi.fn()],
  useRemoveConnectionFromEnvironmentMutation: () => [vi.fn()],
  useGetEnvironmentsQuery: ({ page }: { page: number }) => ({
    currentData: pages[page],
    isFetching: list.isFetching,
  }),
  useGetEnvironmentConnectionsQuery: () => ({}),
}));
vi.mock('../../rtk-query/user', () => ({
  useGetSelectedOrganization: () => ({ selectedOrganization: { id: 'org-1' }, isLoading: false }),
}));
vi.mock('next/router', () => ({ withRouter: (Component: unknown) => Component }));
vi.mock('@/store/slices/mesheryUi', () => ({ updateProgress: vi.fn() }));
vi.mock('../../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify: vi.fn() }),
}));
vi.mock('../shared/Modal/Modal', () => ({ RJSFModalWrapper: () => null }));
vi.mock('../general/error-404/index', () => ({ default: () => null }));
vi.mock('../general/PromptComponent', () => ({
  default: React.forwardRef((_props, ref) => {
    React.useImperativeHandle(ref, () => ({ show: () => Promise.resolve('DELETE') }));
    return null;
  }),
}));
vi.mock('@sistent/sistent', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@sistent/sistent')>()),
  useHasPermission: () => true,
}));

import Environments from './index';

const environmentsPage = () => (
  <SistentThemeProvider initialMode="light">
    <Environments />
  </SistentThemeProvider>
);

// The checkbox is on the back of the card; alpha is the first card on page 1.
const firstCheckbox = () => screen.getAllByRole<HTMLInputElement>('checkbox', { hidden: true })[0];
const firstCard = () => {
  let side: HTMLElement = firstCheckbox();
  while (!getComputedStyle(side).transform.startsWith('rotateY')) side = side.parentElement!;
  return side.parentElement!;
};
const isShowingCheckbox = () => getComputedStyle(firstCard()).transform === 'rotateY(180deg)';
const banner = () => screen.queryByText(/environments? selected$/);

const selectAlpha = () => {
  fireEvent.click(firstCard());
  fireEvent.click(firstCheckbox());
};
const goToPage = async (number: number, environmentOnPage: string) => {
  fireEvent.click(screen.getByRole('button', { name: new RegExp(`page ${number}$`, 'i') }));
  await waitFor(() => expect(screen.getAllByText(environmentOnPage)).not.toHaveLength(0));
};
const reloadList = (rerender: (ui: React.ReactElement) => void) => {
  list.isFetching = true;
  rerender(environmentsPage());
  expect(screen.getByTestId('environments-loading')).toBeInTheDocument();
  list.isFetching = false;
  rerender(environmentsPage());
};

describe('Environments bulk selection', () => {
  beforeEach(() => {
    list.isFetching = false;
    deleteEnvironment.mockClear();
  });

  it('keeps a selected environment ticked, and lets it be unselected, after the list reloads', () => {
    const { rerender } = render(environmentsPage());
    selectAlpha();
    reloadList(rerender);

    expect(banner()).toHaveTextContent('1 environment selected');
    expect(firstCheckbox()).toBeChecked();
    expect(isShowingCheckbox()).toBe(true);

    fireEvent.click(firstCheckbox());
    expect(firstCheckbox()).not.toBeChecked();
    expect(banner()).not.toBeInTheDocument();

    fireEvent.click(firstCard());
    expect(isShowingCheckbox()).toBe(false);
  });

  it('keeps the selection across pages and deletes the environment once', async () => {
    render(environmentsPage());
    selectAlpha();
    await goToPage(2, 'gamma');
    expect(firstCheckbox()).not.toBeChecked(); // gamma
    await goToPage(1, 'alpha');

    expect(firstCheckbox()).toBeChecked();
    expect(isShowingCheckbox()).toBe(true);

    await act(async () => {
      fireEvent.click(banner()!.parentElement!.querySelector('button')!);
    });
    expect(deleteEnvironment.mock.calls).toEqual([[{ environmentId: 'alpha' }]]);
  });

  it('starts unselected cards on their front side after the list reloads', () => {
    const { rerender } = render(environmentsPage());
    fireEvent.click(firstCard());
    expect(isShowingCheckbox()).toBe(true);

    reloadList(rerender);
    expect(firstCheckbox()).not.toBeChecked();
    expect(isShowingCheckbox()).toBe(false);
  });
});
