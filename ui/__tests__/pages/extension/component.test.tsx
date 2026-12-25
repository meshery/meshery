import React from 'react';
import { render, screen } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { Keys } from '@meshery/schemas/permissions';

const { useHasPermission, useGetProviderCapabilitiesQuery } = vi.hoisted(() => ({
  useHasPermission: vi.fn(),
  useGetProviderCapabilitiesQuery: vi.fn(() => ({ data: null, isLoading: false })),
}));

vi.mock('@sistent/sistent', () => ({
  CircularProgress: () => <div data-testid="circular-progress" />,
  NoSsr: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  useHasPermission,
}));

vi.mock('next/router', () => ({
  useRouter: () => ({ query: { component: ['meshmap'] } }),
}));

vi.mock('react-redux', () => ({
  useDispatch: () => vi.fn(),
  useSelector: (selector: (state: { ui: { extensionType: string | null } }) => unknown) =>
    selector({ ui: { extensionType: 'navigator' } }),
}));

vi.mock('@/components/general/MesheryPage', () => ({
  MesheryPage: ({ children }: { children: React.ReactNode }) => (
    <div data-testid="meshery-page">{children}</div>
  ),
}));

vi.mock('@/components/shared/LoadingState/DynamicFullscreenLoader', () => ({
  DynamicFullScreenLoader: ({ children }: { children: React.ReactNode }) => (
    <div data-testid="extension-loader">{children}</div>
  ),
}));

vi.mock('../../../components/layout/Navigator/NavigatorExtension', () => ({
  default: () => <div data-testid="navigator-extension" />,
}));

vi.mock('../../../components/ExtensionSandbox', () => ({
  default: () => <div data-testid="extension-sandbox" />,
  getComponentTitleFromPath: () => 'MeshMap',
  getComponentIsBetaFromPath: () => false,
}));

vi.mock('../../../components/general/RemoteComponent', () => ({
  default: () => <div data-testid="remote-component" />,
}));

vi.mock('../../../utils/ExtensionPointSchemaValidator', () => ({
  default: () => (items: unknown) => items,
}));

vi.mock('@/rtk-query/user', () => ({
  useGetProviderCapabilitiesQuery: (...args: unknown[]) => useGetProviderCapabilitiesQuery(...args),
}));

vi.mock('@/store/slices/mesheryUi', () => ({
  updateBetaBadge: vi.fn(),
  updateExtensionType: vi.fn(),
  updatePagePath: vi.fn(),
  updateTitle: vi.fn(),
  updateProviderCapabilities: vi.fn(),
}));

vi.mock('@/components/general/error-404', () => ({
  default: ({ permissionKey }: { permissionKey: { id: string } }) => (
    <div data-testid="default-error">{permissionKey?.id}</div>
  ),
}));

import RemoteExtension from '../../../pages/extension/[...component]';

describe('RemoteExtension page access gate', () => {
  beforeEach(() => {
    useHasPermission.mockReset();
    useGetProviderCapabilitiesQuery.mockClear();
  });

  it('renders DefaultError inside MesheryPage and skips provider capabilities when denied', () => {
    useHasPermission.mockReturnValue(false);

    render(<RemoteExtension />);

    expect(useHasPermission).toHaveBeenCalledWith(Keys.ExtensibilityViewExtensions);
    expect(useGetProviderCapabilitiesQuery).toHaveBeenCalledWith(undefined, { skip: true });
    const page = screen.getByTestId('meshery-page');
    expect(page).toContainElement(screen.getByTestId('default-error'));
    expect(screen.getByTestId('default-error')).toHaveTextContent(
      Keys.ExtensibilityViewExtensions.id,
    );
    expect(screen.queryByTestId('extension-loader')).not.toBeInTheDocument();
  });

  it('renders extension loader inside MesheryPage when granted', () => {
    useHasPermission.mockReturnValue(true);

    render(<RemoteExtension />);

    expect(useGetProviderCapabilitiesQuery).toHaveBeenCalledWith(undefined, { skip: false });
    expect(screen.getByTestId('extension-loader')).toBeInTheDocument();
    expect(screen.queryByTestId('default-error')).not.toBeInTheDocument();
  });
});
