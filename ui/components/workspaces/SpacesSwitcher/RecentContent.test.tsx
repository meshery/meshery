import React from 'react';
import { render, screen } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const isInOperatorMode = vi.fn();
const useHasPermission = vi.fn();
const useGetUserDesignsQuery = vi.fn();
const useFetchViewsQuery = vi.fn();

vi.mock('@/utils/Enum', () => ({
  APP_MODE: { DESIGN: 'design', OPERATOR: 'operator' },
  RESOURCE_TYPE: { DESIGN: 'design', VIEW: 'view', CATALOG: 'catalog' },
  VISIBILITY: { PUBLIC: 'public', PRIVATE: 'private' },
}));

vi.mock('@/utils/utils', () => ({
  isInOperatorMode: () => isInOperatorMode(),
  JsonParse: (s: string) => JSON.parse(s),
}));

vi.mock('@/rtk-query/design', () => ({
  useGetUserDesignsQuery: (...args: unknown[]) => useGetUserDesignsQuery(...args),
  useDeletePatternFileMutation: () => [vi.fn()],
}));

vi.mock('@/rtk-query/view', () => ({
  useFetchViewsQuery: (...args: unknown[]) => useFetchViewsQuery(...args),
  useDeleteViewMutation: () => [vi.fn()],
}));

vi.mock('@/utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify: vi.fn() }),
}));

vi.mock('lib/event-types', () => ({
  EVENT_TYPES: { SUCCESS: 'SUCCESS', ERROR: 'ERROR', INFO: 'INFO' },
}));

vi.mock('css/icons.styles', () => ({ iconMedium: {} }));

vi.mock('@/store/slices/mesheryUi', () => ({ updateProgress: vi.fn() }));

vi.mock('@/utils/fileDownloader', () => ({
  default: vi.fn(),
  downloadFileFromContent: vi.fn(),
}));

vi.mock('@sistent/sistent', () => ({
  Box: ({ children }: any) => <div>{children}</div>,
  FormControl: ({ children }: any) => <div>{children}</div>,
  Grid2: ({ children }: any) => <div>{children}</div>,
  InputLabel: ({ children }: any) => <label>{children}</label>,
  MenuItem: ({ children, value }: any) => (
    <div data-testid={`type-option-${value}`}>{children}</div>
  ),
  Select: ({ children, value }: any) => (
    <div data-testid="type-select" data-value={value}>
      {children}
    </div>
  ),
  StyledSearchBar: ({ placeholder }: any) => <input placeholder={placeholder} />,
  useHasPermission: (...args: unknown[]) => useHasPermission(...args),
  useTheme: () => ({ palette: { text: { default: 'text-default' }, icon: { brand: 'brand' } } }),
  DesignIcon: () => <svg />,
  ViewIcon: () => <svg />,
  PROMPT_VARIANTS: { DANGER: 'danger' },
}));

vi.mock('./components', () => ({
  ImportButton: () => null,
  SortBySelect: () => null,
  TableListHeader: () => null,
  UserSearchAutoComplete: () => null,
  VisibilitySelect: () => null,
}));

vi.mock('./MainDesignsContent', () => ({
  default: () => <div data-testid="designs-content" />,
}));

vi.mock('./MainViewsContent', () => ({
  default: () => <div data-testid="views-content" />,
}));

import RecentContent from './RecentContent';

const queryResult = { data: undefined, isLoading: false, isFetching: false, refetch: vi.fn() };

// The options of the most recent call to a query hook.
const lastQueryOptions = (hook: ReturnType<typeof vi.fn>) => hook.mock.calls.at(-1)?.[1];

describe('RecentContent view permission', () => {
  beforeEach(() => {
    isInOperatorMode.mockReturnValue(true);
    useGetUserDesignsQuery.mockReset().mockReturnValue(queryResult);
    useFetchViewsQuery.mockReset().mockReturnValue(queryResult);
  });

  it('shows designs and skips the views query in operator mode without the permission', () => {
    useHasPermission.mockReturnValue(false);

    render(<RecentContent />);

    expect(screen.getByTestId('type-select')).toHaveAttribute('data-value', 'design');
    expect(screen.queryByTestId('type-option-view')).not.toBeInTheDocument();
    expect(lastQueryOptions(useFetchViewsQuery)).toEqual({ skip: true });
    expect(lastQueryOptions(useGetUserDesignsQuery)).toEqual({ skip: false });
    expect(screen.getByTestId('designs-content')).toBeInTheDocument();
    expect(screen.queryByTestId('views-content')).not.toBeInTheDocument();
  });

  it('keeps defaulting to views in operator mode with the permission', () => {
    useHasPermission.mockReturnValue(true);

    render(<RecentContent />);

    expect(screen.getByTestId('type-select')).toHaveAttribute('data-value', 'view');
    expect(screen.getByTestId('type-option-view')).toBeInTheDocument();
    expect(lastQueryOptions(useFetchViewsQuery)).toEqual({ skip: false });
    expect(lastQueryOptions(useGetUserDesignsQuery)).toEqual({ skip: true });
    expect(screen.getByTestId('views-content')).toBeInTheDocument();
    expect(screen.queryByTestId('designs-content')).not.toBeInTheDocument();
  });

  it('falls back to designs when the permission is revoked mid-session', () => {
    useHasPermission.mockReturnValue(true);
    const { rerender } = render(<RecentContent />);
    expect(screen.getByTestId('views-content')).toBeInTheDocument();

    useHasPermission.mockReturnValue(false);
    rerender(<RecentContent />);

    expect(screen.getByTestId('type-select')).toHaveAttribute('data-value', 'design');
    expect(lastQueryOptions(useFetchViewsQuery)).toEqual({ skip: true });
    expect(screen.getByTestId('designs-content')).toBeInTheDocument();
    expect(screen.queryByTestId('views-content')).not.toBeInTheDocument();
  });
});
