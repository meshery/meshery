import React from 'react';
import { render, screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { MesheryPatternsCatalog } from '../../../utils/Enum';

const {
  notify,
  getMeshModels,
  patternsQueryResult,
  capabilitiesQueryResult,
  TABLE_STATE,
  REDUX_STATE,
} = vi.hoisted(() => ({
  notify: vi.fn(),
  getMeshModels: vi.fn(),
  patternsQueryResult: {
    current: {
      data: { patterns: [], totalCount: 0 } as any,
      isLoading: false,
      refetch: vi.fn(),
    },
  },
  capabilitiesQueryResult: {
    current: {
      data: undefined as any,
    },
  },
  TABLE_STATE: {
    tableState: {
      page: 0,
      pageSize: 10,
      sortOrder: 'updated_at desc',
      search: '',
      filters: { vis: '' },
    },
    updateTableState: vi.fn(),
  },
  REDUX_STATE: { ui: { selectedK8sContexts: [], catalogVisibility: true, user: {} } },
}));

vi.mock('../../../api/meshmodel', () => ({ getMeshModels }));
vi.mock('../../../utils/hooks/useNotification', () => ({ useNotification: () => ({ notify }) }));
vi.mock('@/rtk-query/design', () => {
  const mutation = () => [vi.fn()];
  return {
    useClonePatternMutation: mutation,
    useDeletePatternFileMutation: mutation,
    useDeletePatternMutation: mutation,
    useDeployPatternMutation: mutation,
    useGetPatternsQuery: () => patternsQueryResult.current,
    useImportDesignMutation: mutation,
    usePublishPatternMutation: mutation,
    useUndeployPatternMutation: mutation,
    useUnpublishPatternMutation: mutation,
    useUpdatePatternFileMutation: mutation,
    useUploadPatternFileMutation: mutation,
    useEvaluateRelationshipsMutation: mutation,
  };
});
vi.mock('@/rtk-query/user', () => ({
  useGetProviderCapabilitiesQuery: () => capabilitiesQueryResult.current,
}));
vi.mock('@/utils/hooks/useTableUrlState', () => ({ useTableUrlState: () => TABLE_STATE }));
vi.mock('@/utils/hooks/useColumnVisibilityPreference', () => {
  const visibility = {
    columnVisibility: {},
    setColumnVisibilityByUser: vi.fn(),
    setColumnVisibilityByResponsive: vi.fn(),
  };
  return { useColumnVisibilityPreference: () => visibility };
});
vi.mock('next/router', () => ({
  useRouter: () => ({ query: {}, pathname: '/', push: vi.fn(), replace: vi.fn() }),
}));
vi.mock('react-redux', () => ({
  useSelector: (selector: (state: unknown) => unknown) => selector(REDUX_STATE),
  useDispatch: () => vi.fn(),
}));
vi.mock('@xstate/react', () => ({ useActorRef: () => ({}) }));
vi.mock('machines/validator/designValidator', () => ({ designValidationMachine: {} }));
vi.mock('@meshery/schemas/permissions', () => ({
  Keys: new Proxy({}, { get: () => ({ id: 'id', function: 'fn' }) }),
}));

vi.mock('./MesheryPatternGridView', () => ({
  default: ({ canPublishPattern, patterns }: any) => (
    <div
      data-testid="pattern-grid"
      data-can-publish={String(canPublishPattern)}
      data-patterns-count={String(patterns?.length ?? -1)}
    />
  ),
}));
vi.mock('./MesheryPatternsToolbar', () => ({ default: () => null }));
vi.mock('./YAMLEditor', () => ({ default: () => null }));
vi.mock('../../general/PromptComponent', () => ({ default: React.forwardRef(() => null) }));
vi.mock('../../shared/LoadingState/LoadingComponent', () => ({ default: () => null }));
vi.mock('../../shared/Modal/Information/InfoModal', () => ({ default: () => null }));
vi.mock('../../general/error-404/index', () => ({ default: () => <div>no access</div> }));
vi.mock('../export/ExportDesignModal', () => ({ default: () => null }));
vi.mock('../ImportDesignModal', () => ({ ImportDesignModal: () => null }));
vi.mock('../PublishDesignModal', () => ({ PublishDesignModal: () => null }));
vi.mock('@/assets/icons/Pattern', () => ({ default: () => null }));
vi.mock('./MesheryPatterns.columns', () => ({
  buildPatternColumns: () => [],
  buildPatternsTableOptions: () => ({}),
  PATTERN_COL_VIEWS: [],
}));
vi.mock('./design-lifecycle-handlers', () => ({ buildDesignLifecycleHandlers: () => ({}) }));
vi.mock('../../../pages/_app', () => ({ mesheryExtensionRoute: '/' }));

vi.mock('@sistent/sistent', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@sistent/sistent')>();
  return {
    ...actual,
    ResponsiveDataTable: () => null,
    useHasPermission: () => true,
  };
});

import MesheryPatterns from './MesheryPatterns';

describe('MesheryPatterns capabilitiesData and nullish patterns handling', () => {
  beforeEach(() => {
    notify.mockReset();
    getMeshModels.mockReset();
    getMeshModels.mockResolvedValue({ models: [] });
    patternsQueryResult.current = {
      data: { patterns: [], totalCount: 0 },
      isLoading: false,
      refetch: vi.fn(),
    };
    capabilitiesQueryResult.current = { data: undefined };
  });

  it('updates canPublishPattern when capabilitiesData resolves asynchronously and resets when absent', async () => {
    const { rerender } = render(<MesheryPatterns />);

    expect(screen.getByTestId('pattern-grid').getAttribute('data-can-publish')).toBe('false');

    capabilitiesQueryResult.current = {
      data: { capabilities: [{ feature: MesheryPatternsCatalog }] },
    };
    rerender(<MesheryPatterns />);

    await waitFor(() =>
      expect(screen.getByTestId('pattern-grid').getAttribute('data-can-publish')).toBe('true'),
    );

    capabilitiesQueryResult.current = {
      data: { capabilities: [] },
    };
    rerender(<MesheryPatterns />);

    await waitFor(() =>
      expect(screen.getByTestId('pattern-grid').getAttribute('data-can-publish')).toBe('false'),
    );
  });

  it('does not crash when patternsData.patterns is null or undefined', async () => {
    patternsQueryResult.current = {
      data: { patterns: null, totalCount: 0 },
      isLoading: false,
      refetch: vi.fn(),
    };

    const { rerender } = render(<MesheryPatterns />);
    await waitFor(() =>
      expect(screen.getByTestId('pattern-grid').getAttribute('data-patterns-count')).toBe('0'),
    );

    patternsQueryResult.current = {
      data: { patterns: undefined, totalCount: 0 },
      isLoading: false,
      refetch: vi.fn(),
    };
    rerender(<MesheryPatterns />);

    await waitFor(() =>
      expect(screen.getByTestId('pattern-grid').getAttribute('data-patterns-count')).toBe('0'),
    );

    patternsQueryResult.current = {
      data: {
        patterns: [{ id: 'p1', name: 'Sample Pattern', visibility: 'private' }],
        totalCount: 1,
      },
      isLoading: false,
      refetch: vi.fn(),
    };
    rerender(<MesheryPatterns />);

    await waitFor(() =>
      expect(screen.getByTestId('pattern-grid').getAttribute('data-patterns-count')).toBe('1'),
    );
  });
});
