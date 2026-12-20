import React from 'react';
import { render, screen } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { Keys } from '@meshery/schemas/permissions';

const { useHasPermission } = vi.hoisted(() => ({ useHasPermission: vi.fn() }));

vi.mock('@sistent/sistent', () => ({ useHasPermission }));

vi.mock('@/components/general/MesheryPage', () => ({
  MesheryPage: ({ title, children }: { title: string; children: React.ReactNode }) => (
    <div data-testid="meshery-page" data-title={title}>
      {children}
    </div>
  ),
}));

vi.mock('@/components/designs/patterns/MesheryPatterns', () => ({
  default: () => <div data-testid="meshery-catalog" />,
}));

vi.mock('@/components/general/error-404/index', () => ({
  default: ({ permissionKey }: { permissionKey: { id: string } }) => (
    <div data-testid="default-error">{permissionKey?.id}</div>
  ),
}));

import CatalogPage from '../../../pages/configuration/catalog';

describe('CatalogPage access gate', () => {
  beforeEach(() => {
    useHasPermission.mockReset();
  });

  it('renders DefaultError inside MesheryPage when View Catalog permission is denied', () => {
    useHasPermission.mockReturnValue(false);

    render(<CatalogPage />);

    expect(useHasPermission).toHaveBeenCalledWith(Keys.CatalogManagementViewCatalog);
    expect(screen.getByTestId('meshery-page')).toBeInTheDocument();
    expect(screen.queryByTestId('meshery-catalog')).not.toBeInTheDocument();
    expect(screen.getByTestId('default-error')).toHaveTextContent(
      Keys.CatalogManagementViewCatalog.id,
    );
  });

  it('renders catalog content when View Catalog permission is granted', () => {
    useHasPermission.mockReturnValue(true);

    render(<CatalogPage />);

    expect(screen.getByTestId('meshery-catalog')).toBeInTheDocument();
    expect(screen.queryByTestId('default-error')).not.toBeInTheDocument();
  });
});
