import React from 'react';
import { render, screen } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

// Real-DOM check for the Duplicates switch. Unlike MesheryTreeView.test.tsx, this
// file does NOT mock @sistent/sistent: FormControlLabel and Switch are the real
// components, so the accessible name below comes from the actual label/input
// association they render, not from a mock. Only repo-local collaborators are
// stubbed, because they are unrelated to the switch.
const handleUpdateSelectedRoute = vi.fn();

vi.mock('../../constants/navigator', () => ({
  MODELS: 'Models',
  COMPONENTS: 'Components',
  RELATIONSHIPS: 'Relationships',
  REGISTRANTS: 'Registrants',
  CONNECTIONS: 'Connections',
}));
vi.mock('@/utils/custom-search', () => ({ default: () => <div data-testid="search-bar" /> }));
vi.mock('@/utils/debounce', () => ({ default: (fn: any) => fn }));
vi.mock('@/utils/dimension', () => ({ useWindowDimensions: () => ({ width: 1920 }) }));
vi.mock('./helper', () => ({ getFilteredDataForDetailsComponent: () => ({ type: '', data: {} }) }));
vi.mock('@/components/meshery-mesh-interface/PatternService/CustomTextTooltip', () => ({
  CustomTextTooltip: ({ children }: any) => <div>{children}</div>,
}));
vi.mock('@/assets/icons/CollapseAll', () => ({ default: () => <svg /> }));
vi.mock('@/assets/icons/ExpandAll', () => ({ default: () => <svg /> }));
vi.mock('@/theme', () => ({ useTheme: () => ({ palette: { primary: { main: 'primary' } } }) }));
vi.mock('./MeshModel.style', () => ({
  JustifyAndAlignCenter: ({ children }: any) => <div>{children}</div>,
  MesheryTreeViewWrapper: ({ children }: any) => <div>{children}</div>,
}));
vi.mock('./hooks', () => ({
  useRegistryRouter: () => ({ handleUpdateSelectedRoute, selectedItemUUID: '' }),
}));
vi.mock('./MesheryTreeViewModel', () => ({ default: () => <div /> }));
vi.mock('./MesheryTreeViewRegistrants', () => ({ default: () => <div /> }));
vi.mock('./ComponentTree', () => ({ default: () => <div /> }));
vi.mock('./RelationshipTree', () => ({ default: () => <div /> }));
vi.mock('./ConnectionDefinitionTree', () => ({ default: () => <div /> }));

import MesheryTreeView from './MesheryTreeView';

const props = {
  data: [{ id: 'm1' }],
  view: 'Models',
  setSearchText: vi.fn(),
  searchText: null,
  setPage: vi.fn(),
  checked: false,
  setChecked: vi.fn(),
  setShowDetailsData: vi.fn(),
  showDetailsData: { type: '', data: {} },
  setResourcesDetail: vi.fn(),
  setModelsFilters: vi.fn(),
  lastItemRef: {
    Models: { current: null },
    Components: { current: null },
    Relationships: { current: null },
    Registrants: { current: null },
  } as any,
  isFetching: { Models: false, Components: false, Relationships: false, Registrants: false },
  isLoading: { Models: false, Components: false, Relationships: false, Registrants: false },
};

describe('MesheryTreeView Duplicates switch with real sistent components', () => {
  beforeEach(() => handleUpdateSelectedRoute.mockReset());

  // The real sistent Switch does not consume `inputProps`; passing it forwards an
  // unknown prop to a DOM element and React warns. The visible label already names
  // the switch, so the prop was dead code, not an accessible-name fix.
  it('renders the switch without a React unknown-prop warning', () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => {});
    render(<MesheryTreeView {...(props as any)} />);

    const messages = error.mock.calls.map((call) => String(call[0]) + ' ' + String(call[1] ?? ''));
    expect(messages.filter((m) => m.includes('inputProps'))).toEqual([]);
    error.mockRestore();
  });

  it('is announced as "Duplicates" by the real FormControlLabel and Switch', () => {
    render(<MesheryTreeView {...(props as any)} />);

    const toggle = screen.getByRole('switch', { name: 'Duplicates' });
    expect(toggle).toBeInTheDocument();
    expect(toggle).not.toHaveAttribute('aria-label');
  });
});
