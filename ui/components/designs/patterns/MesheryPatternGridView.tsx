import { Grid2, Pagination } from '@sistent/sistent';
import React, { useEffect, useRef, useState } from 'react';
import MesheryPatternCard from './MesheryPatternCard';
import DesignConfigurator from '../configurator/MeshModel';
import { FILE_OPS } from '../../../utils/Enum';
import { EVENT_TYPES } from '../../../lib/event-types';
import {
  GridNoContainerStyles,
  GridNoPapperStyles,
  GridNoTextStyles,
  GridPaginationStyles,
} from './Grid.styles';
import ExportDesignModal from '../export/ExportDesignModal';
import { PublishDesignModal } from '../PublishDesignModal';
import downloadContent from '@/utils/fileDownloader';
import { useNotification } from '@/utils/hooks/useNotification';
import { useGuardedDesignSave } from '@/utils/hooks/useGuardedDesignSave';
import { updateProgress } from '@/store/slices/mesheryUi';
import type {
  DownloadModalState,
  MesheryPattern,
  MesheryPatternGridProps,
  PatternCardGridItemProps,
} from '../../../types/patterns';

const INITIAL_GRID_SIZE = { xl: 6, md: 6, xs: 12 };

function PatternCardGridItem({
  pattern,
  handleDeploy,
  handleVerify,
  handleDryRun,
  handlePublishModal,
  handleUnpublishModal,
  handleUnDeploy,
  handleClone,
  handleSubmit,
  handleDownload,
  setSelectedPatterns,
  user,
  handleInfoModal,
  handleEvaluate,
  hideVisibility = false,
  isReadOnly = false,
}: PatternCardGridItemProps) {
  const [gridProps, setGridProps] = useState<{ xl: number; md: number; xs: number }>(
    INITIAL_GRID_SIZE,
  );
  // The unsaved edit, or null while the card shows the stored design. Both
  // editors display it and Save submits it, so they cannot disagree.
  const [draft, setDraft] = useState<string | null>(null);
  // The newest successful save of a draft: how many edits it included, and the
  // file the server stored for it.
  const [saved, setSaved] = useState<{ edit: number; storedFile: string } | null>(null);
  const editCount = useRef(0);
  const lastSaveId = useRef(0);
  const recordedSaveId = useRef(0);
  const { guardedSave } = useGuardedDesignSave(pattern, draft !== null);
  const designFile = draft ?? pattern.patternFile ?? '';

  // Follow the stored design again only once the list shows the file that save
  // stored. An older save, a failed save or someone else's change leaves the
  // draft alone, and so does an edit typed after the save.
  useEffect(() => {
    if (!saved || pattern.patternFile !== saved.storedFile) return;
    if (editCount.current === saved.edit) setDraft(null);
    setSaved(null);
  }, [pattern.patternFile, saved]);

  const handleEdit = (value: string) => {
    editCount.current += 1;
    setDraft(value);
  };

  const handleUpdate = async () => {
    const saveId = ++lastSaveId.current;
    const edit = editCount.current;
    const savedDesign = await guardedSave((expectedUpdatedAt) =>
      handleSubmit({
        data: designFile,
        id: pattern.id,
        type: FILE_OPS.UPDATE,
        name: pattern.name,
        catalogData: pattern.catalogData,
        expectedUpdatedAt,
      }),
    );
    const storedFile = savedDesign?.patternFile;
    if (draft !== null && storedFile && saveId > recordedSaveId.current) {
      recordedSaveId.current = saveId;
      setSaved({ edit, storedFile });
    }
  };

  return (
    <Grid2 size={gridProps}>
      <MesheryPatternCard
        data-testid="meshery-pattern-card-item"
        id={pattern.id ?? ''}
        user={user}
        name={pattern.name}
        updatedAt={pattern.updatedAt}
        createdAt={pattern.createdAt}
        patternFile={pattern.patternFile ?? ''}
        requestFullSize={() => setGridProps({ xl: 12, md: 12, xs: 12 })}
        requestSizeRestore={() => setGridProps(INITIAL_GRID_SIZE)}
        handleDeploy={handleDeploy}
        handleVerify={handleVerify}
        handleDryRun={handleDryRun}
        handlePublishModal={handlePublishModal}
        handleUnDeploy={handleUnDeploy}
        handleUnpublishModal={handleUnpublishModal}
        handleClone={handleClone}
        handleInfoModal={handleInfoModal}
        handleEvaluate={handleEvaluate}
        handleDownload={handleDownload}
        deleteHandler={() =>
          handleSubmit({
            data: designFile,
            id: pattern.id,
            type: FILE_OPS.DELETE,
            name: pattern.name,
            catalogData: pattern.catalogData,
          })
        }
        updateHandler={handleUpdate}
        setSelectedPatterns={() => setSelectedPatterns({ pattern: pattern, show: true })}
        draft={draft}
        setYaml={handleEdit}
        description={pattern.description}
        visibility={pattern.visibility}
        pattern={pattern}
        hideVisibility={hideVisibility}
        isReadOnly={isReadOnly}
      />
    </Grid2>
  );
}

/**
 * MesheryPatternGrid is the React component for rendering the designs grid.
 */
function MesheryPatternGrid({
  patterns = [],
  handlePublish,
  handleUnpublishModal,
  handleClone,
  handleSubmit,
  setSelectedPattern,
  selectedPattern,
  pages = 1,
  setPage,
  selectedPage = 0,
  canPublishPattern = false,
  publishModal,
  setPublishModal,
  publishSchema,
  user,
  handleInfoModal,
  handleEvaluateRelationship,
  openDeployModal,
  openValidationModal,
  openUndeployModal,
  openDryRunModal,
  hideVisibility = false,
  arePatternsReadOnly = false,
  'data-testid': testId = 'meshery-patterns-grid',
}: MesheryPatternGridProps) {
  const { notify } = useNotification();
  const handlePublishModal = (pattern: MesheryPattern) => {
    if (canPublishPattern) {
      setPublishModal({
        open: true,
        pattern: pattern,
        name: '',
      });
    }
  };
  const handlePublishModalClose = () => {
    setPublishModal({
      open: false,
      pattern: {},
      name: '',
    });
  };

  const [downloadModal, setDownloadModal] = useState<DownloadModalState>({
    open: false,
    content: null,
  });
  const handleDownload = async (
    e: React.MouseEvent,
    design: unknown,
    source_type?: string | null,
    params?: string,
  ) => {
    e.stopPropagation();
    updateProgress({ showProgress: true });
    const targetDesign = design as MesheryPattern | null;
    try {
      if (!targetDesign?.id) {
        throw new Error('Missing design id');
      }
      const id = targetDesign.id;
      const name = targetDesign.name ?? '';
      await downloadContent({ id, name, type: 'pattern', source_type, params });
      notify({ message: `"${name}" design downloaded`, event_type: EVENT_TYPES.INFO });
    } catch (e) {
      console.error(e);
      notify({
        message: `Error downloading "${targetDesign?.name ?? 'design'}" design`,
        event_type: EVENT_TYPES.ERROR,
        details: e instanceof Error ? e.message : String(e),
      });
    } finally {
      updateProgress({ showProgress: false });
    }
  };
  const handleDownloadDialogClose = () => {
    setDownloadModal((prevState) => ({
      ...prevState,
      open: false,
      content: null,
    }));
  };

  const handleDesignDownloadModal = (e: React.MouseEvent, pattern: MesheryPattern) => {
    e.stopPropagation();
    setDownloadModal((prevState) => ({
      ...prevState,
      open: true,
      content: pattern,
    }));
  };

  return (
    <div>
      {selectedPattern.show && <DesignConfigurator />}
      {!selectedPattern.show && (
        <Grid2 container spacing={3} size="grow" data-testid={testId}>
          {patterns.map((pattern, index) => (
            <PatternCardGridItem
              key={pattern.id ?? `${pattern.name}-${index}`}
              user={user}
              pattern={pattern}
              handleClone={() => handleClone(pattern.id ?? '', pattern.name)}
              handleDeploy={(e) => {
                openDeployModal(e, pattern.patternFile, pattern.name, pattern.id);
              }}
              handleUnDeploy={(e) => {
                openUndeployModal(e, pattern.patternFile, pattern.name, pattern.id);
              }}
              handleDryRun={(e) =>
                openDryRunModal(e, pattern.patternFile, pattern.name, pattern.id)
              }
              handleVerify={(e) =>
                openValidationModal(e, pattern.patternFile, pattern.name, pattern.id)
              }
              handlePublishModal={() => handlePublishModal(pattern)}
              handleUnpublishModal={(e) => handleUnpublishModal(e, pattern)()}
              handleInfoModal={() => handleInfoModal(pattern)}
              handleEvaluate={() => handleEvaluateRelationship(pattern)}
              handleSubmit={handleSubmit}
              handleDownload={(e) => handleDesignDownloadModal(e, pattern)}
              setSelectedPatterns={setSelectedPattern}
              hideVisibility={hideVisibility}
              isReadOnly={arePatternsReadOnly}
            />
          ))}
        </Grid2>
      )}

      {!selectedPattern.show && patterns.length === 0 && (
        <GridNoPapperStyles>
          <GridNoContainerStyles>
            <GridNoTextStyles align="center" color="textSecondary">
              No Designs Found
            </GridNoTextStyles>
          </GridNoContainerStyles>
        </GridNoPapperStyles>
      )}
      {patterns.length || selectedPage > 0 ? (
        <GridPaginationStyles>
          <Pagination
            count={pages}
            page={selectedPage + 1}
            onChange={(_, page) => setPage(page - 1)}
          />
        </GridPaginationStyles>
      ) : null}

      {canPublishPattern && publishModal.open && (
        <PublishDesignModal
          title={publishModal.pattern?.name || ''}
          handleClose={handlePublishModalClose}
          handleSubmit={handlePublish}
          publishFormSchema={publishSchema}
        />
      )}
      <ExportDesignModal
        downloadModal={downloadModal}
        handleDownloadDialogClose={handleDownloadDialogClose}
        handleDesignDownload={handleDownload}
      />
    </div>
  );
}

export default MesheryPatternGrid;
