import React from 'react';
import { render, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

// Hook results must be referentially stable across renders: the container
// keys effects on them.
const {
  notify,
  getMeshModels,
  actionDeps,
  toolbarProps,
  PATTERNS_QUERY_RESULT,
  router,
  REDUX_STATE,
} = vi.hoisted(() => ({
  notify: vi.fn(),
  getMeshModels: vi.fn(),
  actionDeps: vi.fn(),
  toolbarProps: vi.fn(),
  PATTERNS_QUERY_RESULT: {
    data: {
      patterns: [
        { name: 'mine', visibility: 'private' },
        { name: 'shared', visibility: 'published' },
      ],
      totalCount: 2,
    },
    isLoading: false,
    refetch: () => {},
  },
  router: { query: {} as { des_vis?: string } },
  REDUX_STATE: { ui: { selectedK8sContexts: [], catalogVisibility: true, user: {} } },
}));

vi.mock('../../../api/meshmodel', () => ({ getMeshModels }));
// Record what the container passes to its actions so a test can tell when the
// mesh models have been stored in state.
vi.mock('./patterns-actions', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./patterns-actions')>();
  return {
    ...actual,
    createPatternsActions: (deps) => {
      actionDeps(deps);
      return actual.createPatternsActions(deps);
    },
  };
});
vi.mock('../../../utils/hooks/useNotification', () => ({ useNotification: () => ({ notify }) }));
vi.mock('@/rtk-query/design', () => {
  const mutation = () => [vi.fn()];
  return {
    useClonePatternMutation: mutation,
    useDeletePatternFileMutation: mutation,
    useDeletePatternMutation: mutation,
    useDeployPatternMutation: mutation,
    useGetPatternsQuery: vi.fn(() => PATTERNS_QUERY_RESULT),
    useImportDesignMutation: mutation,
    usePublishPatternMutation: mutation,
    useUndeployPatternMutation: mutation,
    useUnpublishPatternMutation: mutation,
    useUpdatePatternFileMutation: mutation,
    useUploadPatternFileMutation: mutation,
    useEvaluateRelationshipsMutation: mutation,
  };
});
vi.mock('@/rtk-query/user', () => ({ useGetProviderCapabilitiesQuery: () => ({ data: {} }) }));
vi.mock('@/utils/hooks/useColumnVisibilityPreference', () => {
  const visibility = {
    columnVisibility: {},
    setColumnVisibilityByUser: () => {},
    setColumnVisibilityByResponsive: () => {},
  };
  return { useColumnVisibilityPreference: () => visibility };
});
vi.mock('next/router', () => ({
  useRouter: () => ({ query: router.query, pathname: '/', push: vi.fn(), replace: vi.fn() }),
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

vi.mock('../../general/MesheryPage', () => ({
  MesheryPage: ({ children }: { children: React.ReactNode }) => children,
}));
vi.mock('./MesheryPatternGridView', () => ({
  default: ({ patterns }: { patterns: { name: string }[] }) =>
    patterns.map(({ name }) => <article key={name}>{name}</article>),
}));
vi.mock('./MesheryPatternsToolbar', () => ({
  default: (props: Record<string, unknown>) => {
    toolbarProps(props);
    return null;
  },
}));
vi.mock('./YAMLEditor', () => ({ default: () => null }));
vi.mock('../../general/PromptComponent', () => ({ default: React.forwardRef(() => null) }));
vi.mock('../../shared/LoadingState/LoadingComponent', () => ({ default: () => null }));
vi.mock('../../shared/Modal/Information/InfoModal', () => ({ default: () => null }));
vi.mock('../../general/error-404/index', () => ({ default: () => <div>no access</div> }));
vi.mock('../export/ExportDesignModal', () => ({ default: () => null }));
vi.mock('../ImportDesignModal', () => ({ ImportDesignModal: () => null }));
vi.mock('../PublishDesignModal', () => ({ PublishDesignModal: () => null }));
vi.mock('@/assets/icons/Pattern', () => ({ default: () => null }));
// The column and lifecycle builders import JSX icon files from public/ that the
// test transform can't parse; they're covered by their own tests.
vi.mock('./MesheryPatterns.columns', () => ({
  buildPatternColumns: () => [],
  buildPatternsTableOptions: () => ({}),
  PATTERN_COL_VIEWS: [],
}));
vi.mock('./design-lifecycle-handlers', () => ({ buildDesignLifecycleHandlers: () => ({}) }));
// utils/utils imports pages/_app, which pulls in the JSX drawer icons.
vi.mock('../../../pages/_app', () => ({ mesheryExtensionRoute: '/' }));

vi.mock('@sistent/sistent', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@sistent/sistent')>();
  return {
    ...actual,
    ResponsiveDataTable: () => null,
    useHasPermission: () => true,
  };
});

import { useGetPatternsQuery } from '@/rtk-query/design';
import CatalogPage from '../../../pages/configuration/catalog';
import MesheryPatterns from './MesheryPatterns';

const notifiedEventTypes = () =>
  notify.mock.calls.map(([arg]) => arg?.event_type?.type ?? arg?.event_type);

describe('MesheryPatterns publish schema notifications', () => {
  beforeEach(() => {
    notify.mockReset();
    getMeshModels.mockReset();
    actionDeps.mockReset();
  });

  it('shows an error notification when the mesh models fail to load', async () => {
    getMeshModels.mockRejectedValue(new Error('registry unavailable'));

    render(<MesheryPatterns />);

    await waitFor(() => expect(notify).toHaveBeenCalledTimes(1));
    expect(notifiedEventTypes()).toEqual(['error']);
    expect(notify.mock.calls[0][0].message).toContain('registry unavailable');
  });

  it('does not notify when the mesh models load', async () => {
    getMeshModels.mockResolvedValue({ models: [{ displayName: 'Kubernetes' }] });

    render(<MesheryPatterns />);

    // Wait until the loaded models reach state, i.e. the fetch has fully settled.
    await waitFor(() =>
      expect(actionDeps).toHaveBeenLastCalledWith(
        expect.objectContaining({ meshModels: [{ displayName: 'Kubernetes' }] }),
      ),
    );
    expect(notify).not.toHaveBeenCalled();
  });
});

describe('MesheryPatterns visibility', () => {
  const AllDesigns = () => <MesheryPatterns hideVisibility />;

  afterEach(() => {
    router.query = {};
  });

  it.each([
    { Page: CatalogPage, vis: '', visibility: '["published"]', visible: ['shared'] },
    { Page: CatalogPage, vis: 'private', visibility: '["published"]', visible: ['shared'] },
    { Page: AllDesigns, vis: 'private', visibility: '', visible: ['mine', 'shared'] },
    { Page: MesheryPatterns, vis: '', visibility: '', visible: ['mine', 'shared'] },
    { Page: MesheryPatterns, vis: 'private', visibility: '["private"]', visible: ['mine'] },
  ])(
    'when I go to $Page.name with des_vis=$vis, I see $visible',
    async ({ Page, vis, visibility, visible }) => {
      getMeshModels.mockResolvedValue({ models: [] });
      vi.mocked(useGetPatternsQuery).mockClear();
      router.query = vis ? { des_vis: vis } : {};
      const { findAllByRole } = render(<Page />);

      const cards = await findAllByRole('article');
      expect(useGetPatternsQuery).toHaveBeenLastCalledWith(
        expect.objectContaining({ visibility }),
        {
          skip: false,
        },
      );
      expect(cards.map((card) => card.textContent)).toEqual(visible);
    },
  );

  it('syncs selectedFilters.visibility with des_vis on initial load and Back/Forward navigation', async () => {
    getMeshModels.mockResolvedValue({ models: [] });
    toolbarProps.mockClear();

    router.query = { des_vis: 'private' };
    const { rerender } = render(<MesheryPatterns />);
    await waitFor(() =>
      expect(toolbarProps).toHaveBeenLastCalledWith(
        expect.objectContaining({ selectedFilters: { visibility: 'private' } }),
      ),
    );

    router.query = {};
    rerender(<MesheryPatterns />);
    await waitFor(() =>
      expect(toolbarProps).toHaveBeenLastCalledWith(
        expect.objectContaining({ selectedFilters: { visibility: 'All' } }),
      ),
    );

    router.query = { des_vis: 'private' };
    rerender(<MesheryPatterns />);
    await waitFor(() =>
      expect(toolbarProps).toHaveBeenLastCalledWith(
        expect.objectContaining({ selectedFilters: { visibility: 'private' } }),
      ),
    );
  });
});
