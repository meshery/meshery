import React from 'react';
import { render, screen } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { ACTIONS } from '../../../utils/Enum';

let mockUiState: Record<string, unknown> = {};

vi.mock('react-redux', () => ({
  useDispatch: () => vi.fn(),
  useSelector: (selector: (state: { ui: Record<string, unknown> }) => unknown) =>
    selector({ ui: mockUiState }),
}));

vi.mock('@sistent/sistent', () => ({
  Box: ({ children }: any) => <div>{children}</div>,
  Checkbox: () => <input type="checkbox" />,
  DialogContent: ({ children }: any) => <div>{children}</div>,
  DialogContentText: ({ children }: any) => <div>{children}</div>,
  DoneAllIcon: () => <svg />,
  DoneIcon: () => <svg />,
  RemoveDoneIcon: () => <svg />,
  SearchIcon: () => <svg />,
  Tab: ({ label }: any) => <div>{label}</div>,
  Tabs: ({ children }: any) => <div>{children}</div>,
  TextField: () => <input />,
  Typography: ({ children }: any) => <span>{children}</span>,
  useHasPermission: () => true,
}));

vi.mock('@/theme', () => ({
  useTheme: () => ({
    palette: {
      common: { white: '#fff' },
      icon: { default: '#000' },
      warning: { main: '#ffaa00' },
      error: { main: '#ff0000' },
      action: { disabledBackground: '#eee' },
    },
  }),
}));

vi.mock('@/components/shared/Modal', () => ({
  Modal: ({ isOpen, children, actions }: any) =>
    isOpen ? (
      <div data-testid="deploy-modal">
        {children}
        {actions}
      </div>
    ) : null,
}));

vi.mock('@/utils/helpers/common', () => ({
  errorHandlerGenerator: () => vi.fn(),
  successHandlerGenerator: () => vi.fn(),
}));

vi.mock('@/rtk-query/connection', () => ({
  useLazyPingKubernetesQuery: () => [vi.fn()],
}));

vi.mock('@/utils/multi-ctx', () => ({
  getK8sConfigIdsFromK8sConfig: () => [],
}));

vi.mock('../../../css/icons.styles', () => ({
  iconMedium: {},
  iconSmall: {},
}));

vi.mock('@/assets/icons/shapes/RoundedTriangle', () => ({
  RoundedTriangleShape: () => <svg />,
}));

vi.mock('@/assets/icons/shapes/Octagon', () => ({
  default: () => <svg />,
}));

vi.mock('@/assets/icons/Pattern', () => ({
  default: () => <svg />,
}));

vi.mock('@/utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify: vi.fn() }),
}));

vi.mock('../../shared/EmptyState/K8sContextEmptyState', () => ({
  K8sEmptyState: () => <div data-testid="k8s-empty" />,
}));

vi.mock('@/store/slices/mesheryUi', () => ({
  setK8sContexts: vi.fn(),
  updateProgress: vi.fn(),
}));

vi.mock('../../connections/ConnectionChip', () => ({
  TooltipWrappedConnectionChip: ({ title, iconSrc }: any) => (
    <div data-testid="connection-chip" data-icon-src={iconSrc || ''}>
      {title}
    </div>
  ),
}));

vi.mock('./DeployConfirmationModal.styles', () => ({
  ActionButton: ({ children }: any) => <button type="button">{children}</button>,
  ActionsRow: ({ children }: any) => <div>{children}</div>,
  ContextsContainer: ({ children }: any) => <div>{children}</div>,
  DialogSubtitle: ({ children }: any) => <div>{children}</div>,
  OctagonContainer: ({ children }: any) => <div>{children}</div>,
  OctagonText: ({ children }: any) => <span>{children}</span>,
  TabLabelWrapper: ({ children }: any) => <span>{children}</span>,
  TriangleContainer: ({ children }: any) => <div>{children}</div>,
  TriangleNumber: ({ children }: any) => <span>{children}</span>,
}));

import ConfirmationMsg from './DeployConfirmationModal';

describe('DeployConfirmationModal', () => {
  beforeEach(() => {
    mockUiState = {
      selectedK8sContexts: ['ctx-1'],
      k8sConfig: [{ id: 'ctx-1', name: 'kind-cluster', connectionId: 'conn-1' }],
      connectionMetadataState: {
        kubernetes: {
          icon: 'ui/public/static/img/meshmodels/kubernetes/color/kubernetes-color.svg',
        },
      },
    };
  });

  it('uses the kubernetes icon from connectionMetadataState for context chips', () => {
    render(
      <ConfirmationMsg
        open={true}
        handleClose={vi.fn()}
        submit={{ deploy: vi.fn(), unDeploy: vi.fn() }}
        tab={ACTIONS.DEPLOY}
      />,
    );

    expect(screen.getByTestId('connection-chip')).toHaveAttribute(
      'data-icon-src',
      '/ui/public/static/img/meshmodels/kubernetes/color/kubernetes-color.svg',
    );
  });

  it('falls back to the static kubernetes icon when connectionMetadataState is not yet loaded', () => {
    mockUiState.connectionMetadataState = null;

    render(
      <ConfirmationMsg
        open={true}
        handleClose={vi.fn()}
        submit={{ deploy: vi.fn(), unDeploy: vi.fn() }}
        tab={ACTIONS.DEPLOY}
      />,
    );

    expect(screen.getByTestId('connection-chip')).toHaveAttribute(
      'data-icon-src',
      '/static/img/integrations/kubernetes.svg',
    );
  });

  it('prefers per-connection kindLogo over connectionMetadataState and static fallback', () => {
    mockUiState.k8sConfig = [
      {
        id: 'ctx-1',
        name: 'kind-cluster',
        connectionId: 'conn-1',
        kindLogo: 'static/img/custom-k8s.svg',
      },
    ];

    render(
      <ConfirmationMsg
        open={true}
        handleClose={vi.fn()}
        submit={{ deploy: vi.fn(), unDeploy: vi.fn() }}
        tab={ACTIONS.DEPLOY}
      />,
    );

    expect(screen.getByTestId('connection-chip')).toHaveAttribute(
      'data-icon-src',
      '/static/img/custom-k8s.svg',
    );
  });

  it('ignores placeholder kindLogo values and falls back to connectionMetadataState or static icon', () => {
    mockUiState.k8sConfig = [
      {
        id: 'ctx-1',
        name: 'kind-cluster',
        connectionId: 'conn-1',
        kindLogo: 'null',
      },
    ];

    render(
      <ConfirmationMsg
        open={true}
        handleClose={vi.fn()}
        submit={{ deploy: vi.fn(), unDeploy: vi.fn() }}
        tab={ACTIONS.DEPLOY}
      />,
    );

    expect(screen.getByTestId('connection-chip')).toHaveAttribute(
      'data-icon-src',
      '/ui/public/static/img/meshmodels/kubernetes/color/kubernetes-color.svg',
    );
  });
});
