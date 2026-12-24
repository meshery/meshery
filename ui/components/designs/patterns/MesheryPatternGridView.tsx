import { Grid2, Pagination } from '@sistent/sistent';
import React, { useState } from 'react';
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
import { updateProgress } from '@/store/slices/mesheryUi';
const INITIAL_GRID_SIZE = { xl: 6, md: 6, xs: 12 };

function PatternCardGridItem({
  pattern,
  handleDeploy,
  handleVerify,
  handleDryRun,
  handlePublishModal,
  handleUnpublishModal,
  handleUnDeploy,
  handleDirectDeploy,
  handleDirectUnDeploy,
  handleDirectDryRun,
  handleDirectVerify,
  handleClone,
  handleSubmit,
  handleDownload,
  setSelectedPatterns,
  user,
  handleInfoModal,
  handleEvaluate,
  hideVisibility = false,
  isReadOnly = false,
}) {
  const [gridProps, setGridProps] = useState(INITIAL_GRID_SIZE);
  const [yaml, setYaml] = useState(pattern.patternFile);

  return (
    <Grid2 size={gridProps}>
      <MesheryPatternCard
        data-testid="meshery-pattern-card-item"
        id={pattern.id}
        user={user}
        name={pattern.name}
        updatedAt={pattern.updatedAt}
        createdAt={pattern.createdAt}
        patternFile={pattern.patternFile}
        requestFullSize={() => setGridProps({ xl: 12, md: 12, xs: 12 })}
        requestSizeRestore={() => setGridProps(INITIAL_GRID_SIZE)}
        handleDeploy={handleDeploy}
        handleVerify={handleVerify}
        handleDryRun={handleDryRun}
        handlePublishModal={handlePublishModal}
        handleUnDeploy={handleUnDeploy}
        handleDirectDeploy={handleDirectDeploy}
        handleDirectUnDeploy={handleDirectUnDeploy}
        handleDirectDryRun={handleDirectDryRun}
        handleDirectVerify={handleDirectVerify}
        handleUnpublishModal={handleUnpublishModal}
        handleClone={handleClone}
        handleInfoModal={handleInfoModal}
        handleEvaluate={handleEvaluate}
        handleDownload={handleDownload}
        deleteHandler={() =>
          handleSubmit({
            data: yaml,
            id: pattern.id,
            type: FILE_OPS.DELETE,
            name: pattern.name,
            catalogData: pattern.catalogData,
          })
        }
        updateHandler={() =>
          handleSubmit({
            data: yaml,
            id: pattern.id,
            type: FILE_OPS.UPDATE,
            name: pattern.name,
            catalogData: pattern.catalogData,
          })
        }
        setSelectedPatterns={() => setSelectedPatterns({ pattern: pattern, show: true })}
        setYaml={setYaml}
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
 * MesheryPatternGrid is the react component for rendering grid
 * @param {{
 *  patterns:Array<{
 *  id:string,
 *  createdAt: string,
 *  updatedAt: string,
 *  patternFile: string,
 * }>,
 *  handleVerify: (e: Event, patternFile: any, patternId: string) => void,
 *  handlePublish: (catalogData : any) => void,
 *  handleUnpublishModal: (ev: Event, pattern: any) => (() => Promise<void>),
 *  handleDeploy: (patternFile: any) => void,
 *  handleUnDeploy: (patternFile: any) => void,
 *  handleSubmit: (data: any, id: string, name: string, type: string) => void,
 *  setSelectedPattern : ({show: boolean, pattern:any}) => void,
 *  selectedPattern: {show : boolean, pattern : any},
 *  pages?: number,
 *  selectedPage?: number,
 *  setPage: (page: number) => void
 *  patternErrors: Map
 *  canPublishPattern: boolean,
 *  publishModal: {
 *   open: boolean,
 *   filter: any,
 *   name: string
 *  },
 *  setPublishModal: (publishModal: { open: boolean, filter: any, name: string }) => void
 * }} props props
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
  selectedPage,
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
  directDeploy,
  directUndeploy,
  directDryRun,
  directValidate,
  hideVisibility = false,
  arePatternsReadOnly = false,
  'data-testid': testId = 'meshery-patterns-grid',
}) {
  const { notify } = useNotification();
  const handlePublishModal = (pattern) => {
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

  const [downloadModal, setDownloadModal] = useState({
    open: false,
    content: null,
  });
  const handleDownload = async (e, design, source_type, params) => {
    e.stopPropagation();
    updateProgress({ showProgress: true });
    try {
      let id = design.id;
      let name = design.name;
      await downloadContent({ id, name, type: 'pattern', source_type, params });
      notify({ message: `"${name}" design downloaded`, event_type: EVENT_TYPES.INFO });
    } catch (e) {
      console.error(e);
      notify({
        message: `Error downloading "${design?.name ?? 'design'}" design`,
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

  const handleDesignDownloadModal = (e, pattern) => {
    e.stopPropagation();
    setDownloadModal((prevState) => ({
      ...prevState,
      open: true,
      content: pattern,
    }));
  };

  return (
    <div>
      {selectedPattern.show && (
        <DesignConfigurator
          pattern={selectedPattern.pattern}
          show={setSelectedPattern}
          onSubmit={handleSubmit}
        />
      )}
      {!selectedPattern.show && (
        <Grid2 container spacing={3} size="grow" data-testid={testId}>
          {patterns.map((pattern) => (
            <PatternCardGridItem
              key={pattern.id}
              user={user}
              pattern={pattern}
              handleClone={() => handleClone(pattern.id, pattern.name)}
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
              handleDirectDeploy={
                directDeploy
                  ? (e) => directDeploy(e, pattern.patternFile, pattern.name, pattern.id)
                  : undefined
              }
              handleDirectUnDeploy={
                directUndeploy
                  ? (e) => directUndeploy(e, pattern.patternFile, pattern.name, pattern.id)
                  : undefined
              }
              handleDirectDryRun={
                directDryRun ? (e) => directDryRun(e, pattern.patternFile, pattern.name) : undefined
              }
              handleDirectVerify={
                directValidate
                  ? (e) => directValidate(e, pattern.patternFile, pattern.name)
                  : undefined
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
      {patterns.length ? (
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
