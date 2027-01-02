import React from 'react';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { EVENT_TYPES } from '../../../lib/event-types';
import type {
  MesheryPattern,
  MesheryPatternGridProps,
  SelectedPatternState,
} from '../../../types/patterns';

const { notifyMock, downloadContentMock, updateProgressMock } = vi.hoisted(() => ({
  notifyMock: vi.fn(),
  downloadContentMock: vi.fn(),
  updateProgressMock: vi.fn(),
}));

vi.mock('@sistent/sistent', () => ({
  Grid2: ({ children, ...props }: React.HTMLAttributes<HTMLDivElement>) => (
    <div {...props}>{children}</div>
  ),
  Pagination: ({
    count,
    page,
    onChange,
  }: {
    count: number;
    page: number;
    onChange: (event: React.ChangeEvent<unknown>, value: number) => void;
  }) => (
    <nav data-testid="pagination" data-count={count} data-page={page}>
      <button
        type="button"
        onClick={(e) => onChange(e as unknown as React.ChangeEvent<unknown>, 2)}
      >
        Next Page
      </button>
    </nav>
  ),
}));

vi.mock('./MesheryPatternCard', () => ({
  default: ({
    id,
    name,
    handleDownload,
    handlePublishModal,
    setSelectedPatterns,
  }: {
    id: string;
    name: string;
    handleDownload: (event: React.MouseEvent) => void;
    handlePublishModal?: () => void;
    setSelectedPatterns: (event?: React.MouseEvent) => void;
  }) => (
    <article data-testid={`pattern-card-${id}`}>
      <span>{name}</span>
      <button type="button" onClick={handleDownload}>
        Download {name}
      </button>
      <button type="button" onClick={() => handlePublishModal?.()}>
        Publish {name}
      </button>
      <button type="button" onClick={(e) => setSelectedPatterns(e)}>
        Select {name}
      </button>
    </article>
  ),
}));

vi.mock('../configurator/MeshModel', () => ({
  default: () => <div data-testid="design-configurator" />,
}));

vi.mock('../PublishDesignModal', () => ({
  PublishDesignModal: ({ title, handleClose }: { title: string; handleClose: () => void }) => (
    <div data-testid="publish-design-modal">
      <span>{title}</span>
      <button type="button" onClick={handleClose}>
        Close Publish
      </button>
    </div>
  ),
}));

vi.mock('../export/ExportDesignModal', () => ({
  default: ({
    downloadModal,
    handleDesignDownload,
  }: {
    downloadModal: { open: boolean; content: MesheryPattern | null };
    handleDesignDownload: (e: React.MouseEvent, content: unknown) => void;
  }) =>
    downloadModal.open ? (
      <div data-testid="export-design-modal">
        <button type="button" onClick={(e) => handleDesignDownload(e, downloadModal.content)}>
          Confirm Export
        </button>
      </div>
    ) : null,
}));

vi.mock('./Grid.styles', () => ({
  GridNoContainerStyles: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  GridNoPapperStyles: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  GridNoTextStyles: ({ children }: { children: React.ReactNode }) => <p>{children}</p>,
  GridPaginationStyles: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
}));

vi.mock('@/utils/fileDownloader', () => ({
  default: downloadContentMock,
}));

vi.mock('@/utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify: notifyMock }),
}));

vi.mock('@/store/slices/mesheryUi', () => ({
  updateProgress: updateProgressMock,
}));

import MesheryPatternGrid from './MesheryPatternGridView';

const samplePattern: MesheryPattern = {
  id: 'pat-1',
  name: 'Istio Mesh',
  patternFile: '{"name":"Istio Mesh"}',
  visibility: 'private',
};

const createBaseProps = (
  overrides: Partial<MesheryPatternGridProps> = {},
): MesheryPatternGridProps => ({
  patterns: [samplePattern],
  handlePublish: vi.fn(),
  handleUnpublishModal: vi.fn(() => vi.fn(async () => {})),
  handleClone: vi.fn(),
  handleSubmit: vi.fn(),
  setSelectedPattern: vi.fn() as React.Dispatch<React.SetStateAction<SelectedPatternState>>,
  selectedPattern: { show: false, pattern: null },
  pages: 3,
  setPage: vi.fn(),
  selectedPage: 0,
  canPublishPattern: true,
  publishModal: { open: false, pattern: null, name: '' },
  setPublishModal: vi.fn(),
  publishSchema: {},
  user: { id: 'user-1' },
  handleInfoModal: vi.fn(),
  handleEvaluateRelationship: vi.fn(),
  openDeployModal: vi.fn(),
  openValidationModal: vi.fn(),
  openUndeployModal: vi.fn(),
  openDryRunModal: vi.fn(),
  designEdits: { edits: {}, updateEdit: vi.fn(), nextNumber: vi.fn(() => 1) },
  ...overrides,
});

describe('MesheryPatternGridView', () => {
  beforeEach(() => {
    notifyMock.mockReset();
    downloadContentMock.mockReset();
    updateProgressMock.mockReset();
  });

  it('renders pattern cards and pagination when patterns are provided', async () => {
    const user = userEvent.setup();
    const setPage = vi.fn();
    const setSelectedPattern = vi.fn();
    render(<MesheryPatternGrid {...createBaseProps({ setPage, setSelectedPattern })} />);

    expect(screen.getByTestId('pattern-card-pat-1')).toHaveTextContent('Istio Mesh');
    expect(screen.getByTestId('pagination')).toHaveAttribute('data-page', '1');

    await user.click(screen.getByRole('button', { name: 'Next Page' }));
    expect(setPage).toHaveBeenCalledWith(1);

    await user.click(screen.getByRole('button', { name: 'Select Istio Mesh' }));
    expect(setSelectedPattern).toHaveBeenCalledWith({ pattern: samplePattern, show: true });
  });

  it('renders empty state when patterns list is empty', () => {
    render(<MesheryPatternGrid {...createBaseProps({ patterns: [] })} />);

    expect(screen.getByText('No Designs Found')).toBeInTheDocument();
    expect(screen.queryByTestId('pagination')).not.toBeInTheDocument();
  });

  it('renders DesignConfigurator when selectedPattern.show is true', () => {
    render(
      <MesheryPatternGrid
        {...createBaseProps({
          selectedPattern: { show: true, pattern: samplePattern },
        })}
      />,
    );

    expect(screen.getByTestId('design-configurator')).toBeInTheDocument();
    expect(screen.queryByTestId('meshery-patterns-grid')).not.toBeInTheDocument();
  });

  it('does not call downloadContent and notifies with error when exporting a design without an id', async () => {
    const user = userEvent.setup();
    const patternWithoutId: MesheryPattern = {
      name: 'Unnamed Mesh',
      patternFile: '{"name":"Unnamed Mesh"}',
      visibility: 'private',
    };
    render(<MesheryPatternGrid {...createBaseProps({ patterns: [patternWithoutId] })} />);

    await user.click(screen.getByRole('button', { name: 'Download Unnamed Mesh' }));
    expect(screen.getByTestId('export-design-modal')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Confirm Export' }));
    expect(downloadContentMock).not.toHaveBeenCalled();
    expect(notifyMock).toHaveBeenCalledWith(
      expect.objectContaining({
        message: 'Error downloading "Unnamed Mesh" design',
        event_type: EVENT_TYPES.ERROR,
        details: 'Missing design id',
      }),
    );
  });

  it('triggers ExportDesignModal download and notifies on success', async () => {
    const user = userEvent.setup();
    downloadContentMock.mockResolvedValueOnce(undefined);
    render(<MesheryPatternGrid {...createBaseProps()} />);

    await user.click(screen.getByRole('button', { name: 'Download Istio Mesh' }));
    expect(screen.getByTestId('export-design-modal')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Confirm Export' }));
    expect(downloadContentMock).toHaveBeenCalledWith({
      id: 'pat-1',
      name: 'Istio Mesh',
      type: 'pattern',
      source_type: undefined,
      params: undefined,
    });
    expect(notifyMock).toHaveBeenCalledWith(
      expect.objectContaining({ message: '"Istio Mesh" design downloaded' }),
    );
  });

  it('opens and closes PublishDesignModal when canPublishPattern is enabled', async () => {
    const user = userEvent.setup();
    const setPublishModal = vi.fn();
    render(
      <MesheryPatternGrid
        {...createBaseProps({
          publishModal: { open: true, pattern: samplePattern, name: '' },
          setPublishModal,
        })}
      />,
    );

    expect(screen.getByTestId('publish-design-modal')).toHaveTextContent('Istio Mesh');
    await user.click(screen.getByRole('button', { name: 'Close Publish' }));
    expect(setPublishModal).toHaveBeenCalledWith({ open: false, pattern: {}, name: '' });
  });
});
