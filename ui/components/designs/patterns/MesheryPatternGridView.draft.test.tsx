import React, { useEffect, useState } from 'react';
import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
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
  default: ({ children, onShow }: any) => (
    <div>
      <button type="button" onClick={onShow}>
        Flip
      </button>
      {children}
    </div>
  ),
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
import { useDesignEdits } from './useDesignEdits';

// Holds the edits the way the designs page does, above the list of cards.
const Page = (props: Omit<MesheryPatternGridProps, 'designEdits'>) => (
  <MesheryPatternGrid {...props} designEdits={useDesignEdits()} />
);

const file = (version: string, image: string) => `version: ${version}\nimage: ${image}\n`;

type SavedDesign = { patternFile?: string; updatedAt?: string };

const setup = () => {
  // Resolves to the design the server stored; undefined means the save failed.
  const handleSubmit = vi.fn<(payload: unknown) => Promise<SavedDesign | undefined>>(
    async () => undefined,
  );
  const grid = (patternFile: string, updatedAt?: string) => {
    const pattern: MesheryPattern = { id: 'd-1', name: 'web', patternFile, updatedAt };
    const props = {
      patterns: [pattern],
      handleSubmit,
      selectedPattern: { show: false, pattern: null },
      publishModal: { open: false, name: '' },
    } as unknown as MesheryPatternGridProps;
    return <Page {...props} patterns={shown ? [pattern] : []} />;
  };
  let shown = true;
  let last: [string, string | undefined] = [file('0.0.1', 'nginx:1.27'), 't1'];
  const view = render(grid(file('0.0.1', 'nginx:1.27'), 't1'));
  return {
    handleSubmit,
    refresh: (patternFile: string, updatedAt?: string) => {
      last = [patternFile, updatedAt];
      view.rerender(grid(patternFile, updatedAt));
    },
    // What a search or a page change does to a card.
    hide: () => {
      shown = false;
      view.rerender(grid(...last));
    },
    show: () => {
      shown = true;
      view.rerender(grid(...last));
    },
  };
};

const enterFullscreen = () =>
  fireEvent.click(screen.getByRole('button', { name: 'Enter Fullscreen' }));
const dialog = () => within(screen.getByRole('dialog'));
const exitFullscreen = () =>
  fireEvent.click(dialog().getByRole('button', { name: 'Exit Fullscreen' }));
const editor = () => dialog().getByRole('textbox');
const type = (value: string) => fireEvent.change(editor(), { target: { value } });
const save = async () => {
  await act(async () => {
    fireEvent.click(dialog().getByRole('button', { name: 'Update Design' }));
  });
};
const cardEditor = () => within(screen.getByTestId('card-back')).getByRole('textbox');
const flip = () => {
  fireEvent.click(screen.getByRole('button', { name: 'Flip' }));
  act(() => {
    vi.advanceTimersByTime(500);
  });
};
const pendingSave = () => {
  let finish: (saved?: SavedDesign) => void = () => {};
  const result = new Promise<SavedDesign | undefined>((resolve) => {
    finish = resolve;
  });
  return {
    result,
    finish: (patternFile?: string) =>
      act(async () => finish(patternFile ? { patternFile } : undefined)),
  };
};

describe('MesheryPatternGrid unsaved edits', () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  it('shows the unsaved edit after fullscreen is closed and opened again', async () => {
    const { handleSubmit } = setup();
    const edited = file('0.0.1', 'nginx:1.28');

    enterFullscreen();
    type(edited);
    exitFullscreen();
    enterFullscreen();

    expect(editor()).toHaveValue(edited);
    await save();
    expect(handleSubmit).toHaveBeenLastCalledWith(expect.objectContaining({ data: edited }));
  });

  it('carries an edit made on the card into fullscreen and back to a flipped card', async () => {
    vi.useFakeTimers();
    const { handleSubmit } = setup();
    const edited = file('0.0.1', 'nginx:1.28');

    flip();
    expect(cardEditor()).toHaveValue(file('0.0.1', 'nginx:1.27'));
    fireEvent.change(cardEditor(), { target: { value: edited } });
    enterFullscreen();
    expect(editor()).toHaveValue(edited);
    exitFullscreen();

    flip();
    flip();
    expect(cardEditor()).toHaveValue(edited);
    enterFullscreen();
    await save();
    expect(handleSubmit).toHaveBeenLastCalledWith(expect.objectContaining({ data: edited }));
  });

  it('keeps an edit typed after saving when the list refreshes', async () => {
    const { handleSubmit, refresh } = setup();
    const stored = file('0.0.2', 'nginx:1.28');
    const second = file('0.0.1', 'nginx:1.29');
    handleSubmit.mockResolvedValueOnce({ patternFile: stored });

    enterFullscreen();
    type(file('0.0.1', 'nginx:1.28'));
    await save();
    type(second);
    refresh(stored);

    expect(editor()).toHaveValue(second);
    await save();
    expect(handleSubmit).toHaveBeenLastCalledWith(expect.objectContaining({ data: second }));
  });

  it('takes the refreshed design once the edit is saved', async () => {
    const { handleSubmit, refresh } = setup();
    const stored = file('0.0.2', 'nginx:1.28');
    handleSubmit.mockResolvedValueOnce({ patternFile: stored });

    enterFullscreen();
    type(file('0.0.1', 'nginx:1.28'));
    await save();
    refresh(stored);

    expect(editor()).toHaveValue(stored);
    await save();
    expect(handleSubmit).toHaveBeenLastCalledWith(expect.objectContaining({ data: stored }));
  });

  it('keeps the second of two saves when the first one reaches the list', async () => {
    const { handleSubmit, refresh } = setup();
    const first = pendingSave();
    const second = pendingSave();
    handleSubmit.mockReturnValueOnce(first.result).mockReturnValueOnce(second.result);
    const edited = file('0.0.1', 'nginx:1.29');
    const storedFirst = file('0.0.2', 'nginx:1.28');
    const storedSecond = file('0.0.2', 'nginx:1.29');

    enterFullscreen();
    type(file('0.0.1', 'nginx:1.28'));
    await save();
    type(edited);
    await save();

    await first.finish(storedFirst);
    refresh(storedFirst);
    expect(editor()).toHaveValue(edited);

    await second.finish(storedSecond);
    expect(editor()).toHaveValue(edited);
    refresh(storedSecond);
    expect(editor()).toHaveValue(storedSecond);
  });

  it('follows the stored design when the list refreshes before the save answers', async () => {
    const { handleSubmit, refresh } = setup();
    const pending = pendingSave();
    handleSubmit.mockReturnValueOnce(pending.result);
    const stored = file('0.0.2', 'nginx:1.28');

    enterFullscreen();
    type(file('0.0.1', 'nginx:1.28'));
    await save();
    refresh(stored);
    await pending.finish(stored);

    expect(editor()).toHaveValue(stored);
  });

  it('keeps the edit when its save fails and another change reaches the list', async () => {
    const { handleSubmit, refresh } = setup();
    const edited = file('0.0.1', 'nginx:1.28');

    enterFullscreen();
    type(edited);
    await save();
    refresh(file('0.0.2', 'nginx:1.20'));

    expect(editor()).toHaveValue(edited);
    await save();
    expect(handleSubmit).toHaveBeenLastCalledWith(expect.objectContaining({ data: edited }));
  });

  it('records an earlier save when a later one fails', async () => {
    const { handleSubmit, refresh } = setup();
    const first = pendingSave();
    const second = pendingSave();
    handleSubmit.mockReturnValueOnce(first.result).mockReturnValueOnce(second.result);
    const stored = file('0.0.2', 'nginx:1.28');
    const later = file('0.0.3', 'nginx:1.30');

    enterFullscreen();
    type(file('0.0.1', 'nginx:1.28'));
    await save();
    await save();
    await first.finish(stored);
    await second.finish();
    refresh(stored);
    refresh(later);

    expect(editor()).toHaveValue(later);
  });

  it('keeps an undo made while a second save is pending', async () => {
    const { handleSubmit, refresh } = setup();
    const second = pendingSave();
    const edited = file('0.0.1', 'nginx:1.28');
    const storedFirst = file('0.0.2', 'nginx:1.28');
    handleSubmit
      .mockResolvedValueOnce({ patternFile: storedFirst })
      .mockReturnValueOnce(second.result);

    enterFullscreen();
    type(edited);
    await save();
    type(file('0.0.1', 'nginx:1.29'));
    await save();
    type(edited);
    refresh(storedFirst);
    await second.finish(file('0.0.2', 'nginx:1.29'));
    refresh(file('0.0.2', 'nginx:1.29'));

    expect(editor()).toHaveValue(edited);
  });

  it('sends the time of the copy the edit started from, not of a later refresh', async () => {
    const { handleSubmit, refresh } = setup();
    const edited = file('0.0.1', 'nginx:1.28');

    enterFullscreen();
    type(edited);
    refresh(file('0.0.2', 'nginx:1.20'), 't2');
    await save();

    expect(handleSubmit).toHaveBeenLastCalledWith(
      expect.objectContaining({ data: edited, expectedUpdatedAt: 't1' }),
    );
    expect(editor()).toHaveValue(edited);
  });

  it('saves twice in a row from the same card', async () => {
    const { handleSubmit } = setup();
    handleSubmit.mockResolvedValueOnce({ patternFile: 'stored', updatedAt: 't2' });

    enterFullscreen();
    type(file('0.0.1', 'nginx:1.28'));
    await save();
    type(file('0.0.1', 'nginx:1.29'));
    await save();

    expect(handleSubmit).toHaveBeenLastCalledWith(
      expect.objectContaining({ expectedUpdatedAt: 't2' }),
    );
  });

  it('saves the refreshed design when nothing was edited', async () => {
    const { handleSubmit, refresh } = setup();
    const refreshed = file('0.0.2', 'nginx:1.28');

    refresh(refreshed);
    enterFullscreen();
    expect(editor()).toHaveValue(refreshed);
    await save();

    expect(handleSubmit).toHaveBeenLastCalledWith(expect.objectContaining({ data: refreshed }));
  });

  it('sends the time of its own save when typed before the list shows that save', async () => {
    const { handleSubmit } = setup();
    handleSubmit.mockResolvedValueOnce({ patternFile: 'stored', updatedAt: 't2' });

    enterFullscreen();
    await save();
    type(file('0.0.1', 'nginx:1.29'));
    await save();

    expect(handleSubmit).toHaveBeenLastCalledWith(
      expect.objectContaining({ expectedUpdatedAt: 't2' }),
    );
  });

  it('keeps the edit when the card leaves the list and comes back', async () => {
    const { handleSubmit, hide, show } = setup();
    const edited = file('0.0.1', 'nginx:1.28');

    enterFullscreen();
    type(edited);
    exitFullscreen();
    hide();
    show();
    enterFullscreen();

    expect(editor()).toHaveValue(edited);
    await save();
    expect(handleSubmit).toHaveBeenLastCalledWith(
      expect.objectContaining({ data: edited, expectedUpdatedAt: 't1' }),
    );
  });

  it('keeps the time the edit started from when the design changed while off the list', async () => {
    const { handleSubmit, refresh, hide, show } = setup();
    const edited = file('0.0.1', 'nginx:1.28');

    enterFullscreen();
    type(edited);
    exitFullscreen();
    hide();
    refresh(file('0.0.2', 'nginx:1.20'), 't2');
    show();
    enterFullscreen();

    expect(editor()).toHaveValue(edited);
    await save();
    expect(handleSubmit).toHaveBeenLastCalledWith(
      expect.objectContaining({ data: edited, expectedUpdatedAt: 't1' }),
    );
  });

  it.each(['before', 'after'])(
    'takes the stored design when the save answers %s the card is back',
    async (when) => {
      const { handleSubmit, refresh, hide, show } = setup();
      const pending = pendingSave();
      handleSubmit.mockReturnValueOnce(pending.result);
      const stored = file('0.0.2', 'nginx:1.28');

      enterFullscreen();
      type(file('0.0.1', 'nginx:1.28'));
      await save();
      exitFullscreen();
      hide();
      if (when === 'before') await pending.finish(stored);
      show();
      if (when === 'after') await pending.finish(stored);
      refresh(stored, 't2');
      refresh(file('0.0.3', 'nginx:1.30'), 't3');
      enterFullscreen();

      expect(editor()).toHaveValue(file('0.0.3', 'nginx:1.30'));
    },
  );

  it('waits for a save still running when the card comes back', async () => {
    const { handleSubmit, hide, show } = setup();
    let finish: (saved: SavedDesign) => void = () => {};
    handleSubmit.mockReturnValueOnce(new Promise<SavedDesign>((resolve) => (finish = resolve)));
    const second = file('0.0.1', 'nginx:1.29');

    enterFullscreen();
    type(file('0.0.1', 'nginx:1.28'));
    await save();
    exitFullscreen();
    hide();
    show();
    enterFullscreen();
    type(second);
    await save();

    expect(handleSubmit).toHaveBeenCalledTimes(1);
    await act(async () => finish({ patternFile: 'stored', updatedAt: 't2' }));
    expect(handleSubmit).toHaveBeenLastCalledWith(
      expect.objectContaining({ data: second, expectedUpdatedAt: 't2' }),
    );
  });

  it('saves with the new time after a save that answered while the card was back', async () => {
    const { handleSubmit, hide, show } = setup();
    let finish: (saved: SavedDesign) => void = () => {};
    handleSubmit.mockReturnValueOnce(new Promise<SavedDesign>((resolve) => (finish = resolve)));
    const second = file('0.0.1', 'nginx:1.29');

    enterFullscreen();
    type(file('0.0.1', 'nginx:1.28'));
    await save();
    type(second);
    exitFullscreen();
    hide();
    show();
    await act(async () => finish({ patternFile: 'stored', updatedAt: 't2' }));
    enterFullscreen();

    expect(editor()).toHaveValue(second);
    await save();
    expect(handleSubmit).toHaveBeenLastCalledWith(
      expect.objectContaining({ data: second, expectedUpdatedAt: 't2' }),
    );
  });
});
