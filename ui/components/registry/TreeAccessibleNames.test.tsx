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

// Each case renders exactly one tree and asserts that tree's own name, so a
// name swapped between two components cannot pass. RTL unmounts between cases.
const cases: Array<[string, string, () => React.ReactElement]> = [
  [
    'ComponentTree',
    'Components',
    () => <ComponentTree {...common} lastComponentRef={ref} isComponentFetching={false} />,
  ],
  [
    'ConnectionDefinitionTree',
    'Connection definitions',
    () => (
      <ConnectionDefinitionTree {...common} lastConnectionRef={ref} isConnectionFetching={false} />
    ),
  ],
  [
    'RelationshipTree',
    'Relationships',
    () => <RelationshipTree {...common} view="Relationships" lastRegistrantRef={ref} />,
  ],
  [
    'MesheryTreeViewRegistrants',
    'Registrants',
    () => (
      <MesheryTreeViewRegistrants
        {...common}
        lastRegistrantRef={ref}
        isRegistrantFetching={false}
        showDetailsData={{ type: '', data: {} }}
      />
    ),
  ],
  [
    'MesheryTreeViewModel',
    'Models',
    () => (
      <MesheryTreeViewModel
        {...common}
        lastModelRef={ref}
        isModelFetching={false}
        showDetailsData={{ type: '', data: {} }}
      />
    ),
  ],
];

describe('registry trees expose meaningful accessible names', () => {
  it.each(cases)('%s is named "%s" and nothing else', (_component, name, renderTree) => {
    render(renderTree());

    const trees = screen.getAllByRole('tree');
    expect(trees).toHaveLength(1);
    expect(trees[0]).toHaveAccessibleName(name);
    expect(screen.queryByRole('tree', { name: 'controlled' })).not.toBeInTheDocument();
  });
});
