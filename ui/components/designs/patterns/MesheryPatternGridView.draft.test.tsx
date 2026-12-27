import React, { useEffect, useState } from 'react';
import { fireEvent, render, screen, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { MesheryPattern, MesheryPatternGridProps } from '../../../types/patterns';

vi.mock('@sistent/sistent', () => {
  const Box = ({ children }: any) => <div>{children}</div>;
  const Icon = () => <svg />;
  return {
    Avatar: Icon,
    AccountTreeIcon: Icon,
    CustomTooltip: Box,
    DeleteIcon: Icon,
    Dialog: ({ children }: any) => <div role="dialog">{children}</div>,
    DialogActions: Box,
    DialogContent: Box,
    Divider: () => <hr />,
    FullScreenExitIcon: Icon,
    FullScreenIcon: Icon,
    Grid2: Box,
    IconButton: ({ children, onClick, 'aria-label': label, 'data-testid': testId }: any) => (
      <button type="button" aria-label={label} data-testid={testId} onClick={onClick}>
        {children}
      </button>
    ),
    InfoOutlinedIcon: Icon,
    Link: Box,
    Pagination: () => null,
    SaveIcon: Icon,
    Tooltip: Box,
    Typography: Box,
    VisibilityChipMenu: () => null,
    crimson: { 40: '#F91313' },
    useHasPermission: () => true,
    useTheme: () => ({ palette: { icon: {}, text: {}, background: { constant: {} } } }),
  };
});

// Like the real editor: it keeps what is typed and only takes a new `value`
// when that prop changes or when it mounts.
vi.mock('../../general/CodeMirror', () => ({
  UnControlled: ({ value, onChange }: any) => {
    const [text, setText] = useState(value || '');
    useEffect(() => setText(value || ''), [value]);
    return (
      <textarea
        value={text}
        onChange={(e) => {
          setText(e.target.value);
          onChange(null, null, e.target.value);
        }}
      />
    );
  },
}));

vi.mock('../../general/FlipCard', () => ({
  default: ({ children }: any) => <div>{children}</div>,
}));
vi.mock('../../general/YamlDialog.styles', () => ({
  YamlDialogTitleText: ({ children }: any) => <h6>{children}</h6>,
  StyledDialog: ({ children }: any) => <div>{children}</div>,
}));
vi.mock('./Cards.styles', () => {
  const Box = ({ children }: any) => <div>{children}</div>;
  return {
    BottomContainer: Box,
    CardBackGrid: ({ children }: any) => <div data-testid="card-back">{children}</div>,
    CardHeaderRight: Box,
    CatalogCardButtons: Box,
    GridBtnText: Box,
    GridCloneBtnText: Box,
    StyledCodeMirrorWrapper: Box,
    UpdateDeleteButtons: Box,
  };
});
vi.mock('./Grid.styles', () => {
  const Box = ({ children }: any) => <div>{children}</div>;
  return {
    GridNoContainerStyles: Box,
    GridNoPapperStyles: Box,
    GridNoTextStyles: Box,
    GridPaginationStyles: Box,
  };
});
vi.mock('./ActionButton', () => ({ default: () => null }));
vi.mock('./design-permissions', () => ({ canEditDesign: () => true }));
vi.mock('@/assets/icons', () => {
  const Icon = () => <svg />;
  return {
    Delete: Icon,
    DoneAll: Icon,
    Edit: Icon,
    GetApp: Icon,
    Lock: Icon,
    Public: Icon,
    Save: Icon,
  };
});
vi.mock('@/assets/icons/DryRunIcon', () => ({ default: () => null }));
vi.mock('@/assets/icons/CheckIcon', () => ({ default: () => null }));
vi.mock('@/assets/icons/Pattern', () => ({ default: () => null }));
vi.mock('../../../public/static/img/UndeployIcon', () => ({ default: () => null }));
vi.mock('../../../public/static/img/CloneIcon', () => ({ default: () => null }));
vi.mock('@/utils/TooltipButton', () => ({ default: () => null }));
vi.mock('@/utils/hooks/useResourceOwner', () => ({
  useResourceOwner: () => ({ owner: {}, hasCloudProfile: false }),
}));
vi.mock('@/utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify: vi.fn() }),
}));
vi.mock('@/utils/fileDownloader', () => ({ default: vi.fn() }));
vi.mock('@/store/slices/mesheryUi', () => ({ updateProgress: vi.fn() }));
vi.mock('next/router', () => ({ useRouter: () => ({ push: vi.fn() }) }));
vi.mock('react-moment', () => ({ default: () => null }));
vi.mock('css/icons.styles', () => ({ iconMedium: {}, iconLarge: {} }));
vi.mock('../../shared/Modal/Information/InfoModal', () => ({ VIEW_VISIBILITY: {} }));
vi.mock('../configurator/MeshModel', () => ({ default: () => null }));
vi.mock('../PublishDesignModal', () => ({ PublishDesignModal: () => null }));
vi.mock('../export/ExportDesignModal', () => ({ default: () => null }));

import MesheryPatternGrid from './MesheryPatternGridView';

const file = (version: string, image: string) => `version: ${version}\nimage: ${image}\n`;

const setup = () => {
  const handleSubmit = vi.fn();
  const grid = (patternFile: string) => {
    const pattern: MesheryPattern = { id: 'd-1', name: 'web', patternFile };
    const props = {
      patterns: [pattern],
      handleSubmit,
      selectedPattern: { show: false, pattern: null },
      publishModal: { open: false, name: '' },
    } as unknown as MesheryPatternGridProps;
    return <MesheryPatternGrid {...props} />;
  };
  const view = render(grid(file('0.0.1', 'nginx:1.27')));
  return { handleSubmit, refresh: (patternFile: string) => view.rerender(grid(patternFile)) };
};

const enterFullscreen = () =>
  fireEvent.click(screen.getByRole('button', { name: 'Enter Fullscreen' }));
const dialog = () => within(screen.getByRole('dialog'));
const exitFullscreen = () =>
  fireEvent.click(dialog().getByRole('button', { name: 'Exit Fullscreen' }));
const editor = () => dialog().getByRole('textbox');
const type = (value: string) => fireEvent.change(editor(), { target: { value } });
const save = () => fireEvent.click(dialog().getByRole('button', { name: 'Update Design' }));

describe('MesheryPatternGrid unsaved edits', () => {
  it('shows the unsaved edit after fullscreen is closed and opened again', () => {
    const { handleSubmit } = setup();
    const edited = file('0.0.1', 'nginx:1.28');

    enterFullscreen();
    type(edited);
    exitFullscreen();
    enterFullscreen();

    expect(editor()).toHaveValue(edited);
    save();
    expect(handleSubmit).toHaveBeenLastCalledWith(expect.objectContaining({ data: edited }));
  });

  it('carries an edit made on the card into fullscreen', () => {
    setup();
    const edited = file('0.0.1', 'nginx:1.28');

    fireEvent.change(within(screen.getByTestId('card-back')).getByRole('textbox'), {
      target: { value: edited },
    });
    enterFullscreen();

    expect(editor()).toHaveValue(edited);
  });

  it('keeps an edit typed after saving when the list refreshes', () => {
    const { handleSubmit, refresh } = setup();
    const second = file('0.0.1', 'nginx:1.29');

    enterFullscreen();
    type(file('0.0.1', 'nginx:1.28'));
    save();
    type(second);
    refresh(file('0.0.2', 'nginx:1.28'));

    expect(editor()).toHaveValue(second);
    save();
    expect(handleSubmit).toHaveBeenLastCalledWith(expect.objectContaining({ data: second }));
  });

  it('takes the refreshed design once the edit is saved', () => {
    const { handleSubmit, refresh } = setup();
    const saved = file('0.0.2', 'nginx:1.28');

    enterFullscreen();
    type(file('0.0.1', 'nginx:1.28'));
    save();
    refresh(saved);

    expect(editor()).toHaveValue(saved);
    save();
    expect(handleSubmit).toHaveBeenLastCalledWith(expect.objectContaining({ data: saved }));
  });

  it('saves the refreshed design when nothing was edited', () => {
    const { handleSubmit, refresh } = setup();
    const refreshed = file('0.0.2', 'nginx:1.28');

    refresh(refreshed);
    enterFullscreen();
    expect(editor()).toHaveValue(refreshed);
    save();

    expect(handleSubmit).toHaveBeenLastCalledWith(expect.objectContaining({ data: refreshed }));
  });
});
