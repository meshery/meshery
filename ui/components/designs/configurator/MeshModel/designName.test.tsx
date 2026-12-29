import React from 'react';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';

// A design whose YAML carries no name arrives as null (or undefined). Handing that
// straight to the TextField's `value` makes React treat the input as uncontrolled:
// it warns that the value must not be null, and on the first keystroke it switches
// the input from uncontrolled to controlled while the label still sits where it was
// (#22611). The field has to be controlled from the first render.
const state = vi.hoisted(() => ({ name: null as string | null | undefined }));

vi.mock('./hooks/useDesignLifecycle', () => ({
  default: () => {
    const [name, setName] = React.useState<string | null | undefined>(state.name);
    return {
      designJson: { name },
      designYaml: '',
      designId: null,
      onSettingsChange: () => () => {},
      designSave: vi.fn(),
      designUpdate: vi.fn(),
      designDelete: vi.fn(),
      updateDesignName: setName,
      loadDesign: vi.fn(),
      updateDesignData: vi.fn(),
    };
  },
}));

vi.mock('../../../../utils/hooks/useMeshModelComponents', () => ({
  useMeshModelComponents: () => ({
    models: {},
    meshmodelComponents: {},
    getModelFromCategory: vi.fn(),
    getComponentsFromModel: vi.fn(),
    categories: [],
  }),
}));

vi.mock('next/router', () => ({
  useRouter: () => ({ query: {}, back: vi.fn(), push: vi.fn() }),
}));

vi.mock('@/assets/icons', () => ({
  Delete: () => null,
  Save: () => null,
  ArrowBack: () => null,
  SaveAs: () => null,
}));

vi.mock('../CodeEditor', () => ({ default: () => <div data-testid="code-editor" /> }));

vi.mock('./styledComponents/AppBar', () => ({
  default: ({ children }: { children?: React.ReactNode }) => <div>{children}</div>,
}));

vi.mock('./LazyComponentForm', () => ({ default: () => <div /> }));

vi.mock('@meshery/schemas/permissions', () => ({
  Keys: {
    CatalogManagementCreateNewDesign: 'CatalogManagementCreateNewDesign',
    CatalogManagementEditDesign: 'CatalogManagementEditDesign',
    CatalogManagementDeleteADesign: 'CatalogManagementDeleteADesign',
  },
}));

// The toolbar reads the icon colour off the theme; the container renders without a
// provider here, so answer with the one key it uses instead of pulling a whole theme.
vi.mock('@sistent/sistent', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@sistent/sistent')>();
  return { ...actual, useTheme: () => ({ palette: { icon: { default: '#000000' } } }) };
});

import DesignConfigurator from './index';

const UNCONTROLLED_VALUE = /should not be null|changing an uncontrolled input to be controlled/;

function designNameInput() {
  return screen.getByRole('textbox', { name: /design name/i }) as HTMLInputElement;
}

// React reports an input it had to treat as uncontrolled on console.error; nothing
// else in this render is expected to report those two messages.
function collectControlledInputComplaints() {
  const complaints: string[] = [];
  const spy = vi.spyOn(console, 'error').mockImplementation((...args: unknown[]) => {
    const message = args.map(String).join(' ');
    if (UNCONTROLLED_VALUE.test(message)) {
      complaints.push(message);
    }
  });
  return { complaints, restore: () => spy.mockRestore() };
}

describe('Design Name field', () => {
  it.each([
    ['null', null],
    ['undefined', undefined],
  ])('is a controlled empty field when the design name is %s', async (_label, name) => {
    state.name = name;
    const { complaints, restore } = collectControlledInputComplaints();

    try {
      render(<DesignConfigurator />);

      const input = designNameInput();
      expect(input.value).toBe('');

      await userEvent.type(input, 'n');
      expect(input.value).toBe('n');

      input.blur();
      expect(screen.getByText('Design Name').className).toContain('shrink');
    } finally {
      restore();
    }

    expect(complaints).toEqual([]);
  });

  it('keeps showing a name that did arrive', () => {
    state.name = 'my-design';
    render(<DesignConfigurator />);

    expect(designNameInput().value).toBe('my-design');
  });
});
