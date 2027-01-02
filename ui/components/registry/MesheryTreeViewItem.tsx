import React from 'react';
import { MODELS } from '../../constants/navigator';
import { normalizeStaticImagePath } from '@/utils/fallback';
import StyledTreeItem from './StyledTreeItem';

import { StyledTreeItemDiv, StyledTreeItemNameDiv } from './MeshModel.style';
import VersionedModelComponentTree from './VersionedModelComponentTree';
import VersionedModelRelationshipTree from './VersionedModelRelationshipTree';

type MesheryTreeViewItemProps = {
  modelDef: any;
  registrantID?: string;
  setShowDetailsData: (_data: { type: string; data: any }) => void;
  showDetailsData: { type: string; data: any };
  handleToggle?: (_event: unknown, _nodeIds: string[]) => void;
  handleSelect?: (_event: unknown, _nodeIds: string[]) => void;
  selected?: string[];
  expanded?: string[];
};

const MesheryTreeViewItem = ({
  modelDef,
  registrantID,
  setShowDetailsData,
  showDetailsData,
  handleToggle,
  handleSelect,
  selected,
  expanded,
}: MesheryTreeViewItemProps) => {
  const imgSrc = normalizeStaticImagePath(modelDef?.metadata?.svgColor);
  return (
    <StyledTreeItem
      key={modelDef.id}
      itemId={`${registrantID ? `${registrantID}.1.` : ''}${modelDef.id}`}
      data-id={`${registrantID ? `${registrantID}.1.` : ''}${modelDef.id}`}
      top
      labelText={
        <StyledTreeItemDiv>
          {/* Decorative: the model's name is right beside it. */}
          {imgSrc ? <img src={imgSrc} alt="" style={{ height: '24px', width: '24px' }} /> : null}
          <StyledTreeItemNameDiv>
            {modelDef.displayName ? modelDef.displayName : modelDef.name}
          </StyledTreeItemNameDiv>
        </StyledTreeItemDiv>
      }
      onClick={() => {
        setShowDetailsData({
          type: MODELS,
          data: modelDef,
        });
      }}
    >
      {modelDef.versionBasedData &&
        modelDef.versionBasedData.map((versionedModelDef) => (
          <StyledTreeItem
            key={versionedModelDef.id}
            itemId={`${registrantID ? `${registrantID}.1.` : ''}${modelDef.id}.${
              versionedModelDef.id
            }`}
            data-id={`${registrantID ? `${registrantID}.1.` : ''}${modelDef.id}.${
              versionedModelDef.id
            }`}
            labelText={
              versionedModelDef?.model?.version?.[0] == 'v'
                ? versionedModelDef?.model?.version
                : `v${versionedModelDef?.model?.version}`
            }
            check={true}
            onClick={(e) => {
              e.stopPropagation();
              setShowDetailsData({
                type: MODELS,
                data: versionedModelDef,
              });
            }}
          >
            <VersionedModelComponentTree
              registrantID={registrantID}
              modelDef={modelDef}
              versionedModelDef={versionedModelDef}
              setShowDetailsData={setShowDetailsData}
              showDetailsData={showDetailsData}
            />
            <VersionedModelRelationshipTree
              registrantID={registrantID}
              modelDef={modelDef}
              versionedModelDef={versionedModelDef}
              setShowDetailsData={setShowDetailsData}
              showDetailsData={showDetailsData}
              handleToggle={handleToggle}
              handleSelect={handleSelect}
              selected={selected}
              expanded={expanded}
            />
          </StyledTreeItem>
        ))}
    </StyledTreeItem>
  );
};

export default MesheryTreeViewItem;
