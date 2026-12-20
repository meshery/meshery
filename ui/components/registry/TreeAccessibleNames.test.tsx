import React from 'react';
import { render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import ComponentTree from './ComponentTree';
import ConnectionDefinitionTree from './ConnectionDefinitionTree';
import RelationshipTree from './RelationshipTree';
import MesheryTreeViewRegistrants from './MesheryTreeViewRegistrants';
import MesheryTreeViewModel from './MesheryTreeViewModel';

// Behaviour under test: every registry resource tree is exposed to assistive
// technology as a `tree` whose accessible name says what it lists. The trees
// previously all announced the generic prop name "controlled". The oracle is
// the user-visible name of each tree in the registry navigator.
vi.mock('../shared/TreeView', () => ({
  TreeItem: () => null,
  SimpleTreeView: ({ children, 'aria-label': ariaLabel }: any) => (
    <ul role="tree" aria-label={ariaLabel}>
      {children}
    </ul>
  ),
}));

vi.mock('./StyledTreeItem', () => ({ default: () => null }));
vi.mock('./MesheryTreeViewItem', () => ({ default: () => null }));

const noop = vi.fn();
const ref = { current: null } as React.MutableRefObject<any>;
const common = {
  expanded: [],
  selected: [],
  handleToggle: noop,
  handleSelect: noop,
  data: [],
  setShowDetailsData: noop,
};

describe('registry trees expose meaningful accessible names', () => {
  it('names each tree for what it lists, never "controlled"', () => {
    render(
      <>
        <ComponentTree {...common} lastComponentRef={ref} isComponentFetching={false} />
        <ConnectionDefinitionTree
          {...common}
          lastConnectionRef={ref}
          isConnectionFetching={false}
        />
        <RelationshipTree {...common} view="Relationships" lastRegistrantRef={ref} />
        <MesheryTreeViewRegistrants
          {...common}
          lastRegistrantRef={ref}
          isRegistrantFetching={false}
          showDetailsData={{ type: '', data: {} }}
        />
        <MesheryTreeViewModel
          {...common}
          lastModelRef={ref}
          isModelFetching={false}
          showDetailsData={{ type: '', data: {} }}
        />
      </>,
    );

    for (const name of [
      'Components',
      'Connection definitions',
      'Relationships',
      'Registrants',
      'Models',
    ]) {
      expect(screen.getByRole('tree', { name })).toBeInTheDocument();
    }
    expect(screen.queryByRole('tree', { name: 'controlled' })).not.toBeInTheDocument();
  });
});
