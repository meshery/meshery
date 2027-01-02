import React from 'react';
import { render, screen, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';

// The toolbar is mostly a thin wrapper over sistent's SearchBar, UniversalFilter
// and CustomColumnVisibilityControl, which the playwright suite covers. These
// tests only guard which icon each of the Create and Import buttons draws.
vi.mock('@sistent/sistent', () => {
  const styled = (Component: any) => () => {
    const Wrapped = (props: any) =>
      typeof Component === 'string' ? <span {...props} /> : <Component {...props} />;
    return Wrapped;
  };
  return {
    styled,
    Box: ({ children, ...rest }: any) => <div {...rest}>{children}</div>,
    DialogTitle: ({ children }: any) => <div>{children}</div>,
    Typography: ({ children }: any) => <span>{children}</span>,
    Button: ({ children, permissionKey: _permissionKey, ...rest }: any) => (
      <button type="button" {...rest}>
        {children}
      </button>
    ),
    IconButton: ({ children }: any) => <button type="button">{children}</button>,
    CustomTooltip: ({ children }: any) => <>{children}</>,
    SearchBar: () => null,
    UniversalFilter: () => null,
    CustomColumnVisibilityControl: () => null,
  };
});

// Like the real add icon, this one draws itself and ignores any children.
vi.mock('@/assets/icons', () => ({
  AddCircleOutlined: () => <svg data-testid="add-icon" />,
  Publish: () => <svg data-testid="publish-icon" />,
}));

vi.mock('@/assets/styles/general/tool.styles', () => ({
  ToolWrapper: ({ children }: any) => <div>{children}</div>,
}));

vi.mock('../../general/ViewSwitch', () => ({ default: () => null }));

vi.mock('@meshery/schemas/permissions', () => ({
  Keys: { CatalogManagementCreateNewDesign: {}, CatalogManagementImportDesign: {} },
}));

import MesheryPatternsToolbar from './MesheryPatternsToolbar';

const renderToolbar = () =>
  render(
    <MesheryPatternsToolbar
      width={1200}
      isSearchExpanded={false}
      setIsSearchExpanded={vi.fn()}
      selectedPattern={{ show: false }}
      patterns={[]}
      viewType="grid"
      setViewType={vi.fn()}
      disableCreateImportDesignButton={false}
      disableUniversalFilter={false}
      pageTitle="Designs"
      router={{ push: vi.fn() }}
      handleUploadImport={vi.fn()}
      setSearch={vi.fn()}
      filter={{}}
      selectedFilters={{}}
      setSelectedFilters={vi.fn()}
      handleApplyFilter={vi.fn()}
      columns={[]}
      columnVisibility={{}}
      setColumnVisibility={vi.fn()}
    />,
  );

describe('MesheryPatternsToolbar', () => {
  it('draws the add icon on the Create Design button', () => {
    renderToolbar();
    const createButton = screen.getByTestId('meshery-patterns-create-design-btn');

    expect(within(createButton).getByTestId('add-icon')).toBeInTheDocument();
    expect(within(createButton).queryByTestId('publish-icon')).not.toBeInTheDocument();
  });

  it('draws the publish icon on the Import Design button, not the add icon', () => {
    renderToolbar();
    const importButton = screen.getByTestId('meshery-patterns-import-design-btn');

    expect(within(importButton).getByTestId('publish-icon')).toBeInTheDocument();
    expect(within(importButton).queryByTestId('add-icon')).not.toBeInTheDocument();
  });
});
