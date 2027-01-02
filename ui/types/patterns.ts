import type React from 'react';
import type { v1beta2, v1beta3 } from '@meshery/schemas';
import type { DesignCopy } from '../utils/hooks/useGuardedDesignSave';

/**
 * Owner profile shape shared by resource-owner hooks and pattern types.
 */
export type OwnerProfile = {
  id?: string;
  firstName?: string;
  lastName?: string;
  avatarUrl?: string;
};

/**
 * RJSF + UI schema bundle accepted by `PublishDesignModal`.
 */
export interface PublishDesignFormSchema {
  rjsfSchema?: object;
  uiSchema?: object;
}

/**
 * Structured Meshery Design (PatternFile) definition sourced from `@meshery/schemas`.
 */
export type MesheryPatternFile = v1beta2.Design;

/**
 * Canonical Catalog metadata definition sourced from `@meshery/schemas`.
 */
export type MesheryCatalogData = v1beta2.CatalogData;

/**
 * Flexible catalog metadata allowing partial schema objects or legacy properties.
 */
export type PatternCatalogData = Partial<MesheryCatalogData> & Record<string, unknown>;

/**
 * Key-value map rendered on the back of a design card when catalog metadata is supplied.
 */
export type PatternDescription = Record<string, React.ReactNode>;

/**
 * Owner/user profile attached to a Meshery pattern or passed from Redux UI state.
 */
export type MesheryPatternUser = OwnerProfile &
  Partial<v1beta3.User> & {
    user_id?: string | undefined;
    roleNames?: string[] | undefined;
  };

/**
 * Structured representation of a WASM Filter item.
 */
export interface MesheryFilterData {
  id?: string | undefined;
  name: string;
  filterFile?: string | undefined;
  filter_file?: string | undefined;
  filterResource?: string | undefined;
  filter_resource?: string | undefined;
  userId?: string | undefined;
  user_id?: string | undefined;
  visibility?: string | undefined;
  catalogData?: PatternCatalogData | undefined;
  catalog_data?: PatternCatalogData | undefined;
  description?: PatternDescription | string | null | undefined;
  desciption?: PatternDescription | string | null | undefined;
  updatedAt?: string | undefined;
  updated_at?: string | undefined;
  createdAt?: string | undefined;
  created_at?: string | undefined;
}

/**
 * Design/pattern item returned by Meshery's patterns endpoints and rendered in Pattern Grid.
 */
export interface MesheryPattern {
  id?: string | undefined;
  name: string;
  patternFile?: string | undefined;
  updatedAt?: string | undefined;
  createdAt?: string | undefined;
  userId?: string | undefined;
  user?: MesheryPatternUser | null | undefined;
  visibility?: string | undefined;
  description?: PatternDescription | string | null | undefined;
  catalogData?: PatternCatalogData | undefined;
  location?: Record<string, string> | undefined;
  type?: string | null | undefined;
}

/**
 * Payload accepted by `handleSubmit` across grid, table, YAML editor, and upload flows.
 */
export interface PatternSubmitPayload {
  data?: string | Uint8Array | undefined;
  id?: string | undefined;
  name?: string | undefined;
  type: string;
  metadata?: { name?: string | undefined } | undefined;
  catalogData?: PatternCatalogData | undefined;
  /** `updatedAt` of the copy an update started from; the server refuses the update if it changed. */
  expectedUpdatedAt?: string | undefined;
}

/**
 * Submits a payload. A successful update resolves to the design the server stored;
 * a failed one, and every other operation, resolves to undefined.
 */
export type PatternSubmitHandler = (
  payload: PatternSubmitPayload,
) => Promise<MesheryPattern | undefined | void> | void;

/**
 * State tracking whether a pattern is currently open in the inline configurator view.
 */
export interface SelectedPatternState {
  show: boolean;
  pattern: MesheryPattern | null;
}

/**
 * Modal state for publishing a design or filter to the Meshery Catalog.
 */
export interface PublishModalState {
  open: boolean;
  pattern?: MesheryPattern | Record<string, never> | null | undefined;
  filter?: MesheryFilterData | Record<string, never> | null | undefined;
  name: string;
}

/**
 * Modal state for exporting/downloading a design.
 */
export interface DownloadModalState {
  open: boolean;
  content: MesheryPattern | null;
}

/**
 * RJSF + UI schema bundle supplied to `PublishDesignModal`.
 */
export type PublishFormSchema = PublishDesignFormSchema;

/**
 * Handler signature for design lifecycle actions (deploy, undeploy, dry-run, validate).
 */
export type PatternLifecycleModalHandler = (
  event: React.MouseEvent,
  patternFile: string | undefined,
  name: string,
  patternId?: string,
) => void;

/**
 * Props for the individual `MesheryPatternCard` component.
 */
export interface MesheryPatternCardProps {
  id: string;
  name: string;
  updatedAt?: string | undefined;
  createdAt?: string | undefined;
  patternFile: string;
  /** Unsaved editor content; null or omitted shows `patternFile`. */
  draft?: string | null | undefined;
  handleVerify: (event: React.MouseEvent) => void;
  handleDryRun: (event: React.MouseEvent) => void;
  handleUnpublishModal: (event: React.MouseEvent) => Promise<void> | void;
  handleDeploy: (event: React.MouseEvent) => void;
  handleUnDeploy: (event: React.MouseEvent) => void;
  handleDownload: (event: React.MouseEvent) => void;
  updateHandler: () => void;
  deleteHandler: () => void;
  handleClone: (event: React.MouseEvent) => void;
  setSelectedPatterns: (event?: React.MouseEvent) => void;
  setYaml: (value: string) => void;
  description?: PatternDescription | string | null | undefined;
  visibility?: string | undefined;
  user?: MesheryPatternUser | undefined;
  pattern: MesheryPattern;
  handleInfoModal: (event: React.MouseEvent) => void;
  handleEvaluate: (event: React.MouseEvent) => void;
  handlePublishModal?: (() => void) | undefined;
  requestFullSize?: (() => void) | undefined;
  requestSizeRestore?: (() => void) | undefined;
  hideVisibility?: boolean | undefined;
  isReadOnly?: boolean | undefined;
  'data-testid'?: string | undefined;
}

/** An unsaved edit made in a design card. */
export interface DesignEdit {
  text: string;
  /** Changes with every edit. */
  number: number;
  /** The design copy the edit started from, which saves move forward. */
  copy: DesignCopy;
  /** The newest successful save, until the list shows the file it stored. */
  saved?: { number: number; storedFile: string; saveId: number } | undefined;
}

export interface DesignEdits {
  edits: Record<string, DesignEdit>;
  updateEdit: (
    id: string,
    update: (current: DesignEdit | undefined) => DesignEdit | undefined,
  ) => void;
  nextNumber: () => number;
}

/**
 * Props for the grid item wrapper around `MesheryPatternCard`.
 */
export interface PatternCardGridItemProps {
  designEdits: DesignEdits;
  pattern: MesheryPattern;
  handleDeploy: (event: React.MouseEvent) => void;
  handleVerify: (event: React.MouseEvent) => void;
  handleDryRun: (event: React.MouseEvent) => void;
  handlePublishModal: () => void;
  handleUnpublishModal: (event: React.MouseEvent) => Promise<void> | void;
  handleUnDeploy: (event: React.MouseEvent) => void;
  handleClone: (event: React.MouseEvent) => void;
  handleSubmit: PatternSubmitHandler;
  handleDownload: (event: React.MouseEvent) => void;
  setSelectedPatterns: React.Dispatch<React.SetStateAction<SelectedPatternState>>;
  user?: MesheryPatternUser | undefined;
  handleInfoModal: (event: React.MouseEvent) => void;
  handleEvaluate: (event: React.MouseEvent) => void;
  hideVisibility?: boolean | undefined;
  isReadOnly?: boolean | undefined;
}

/**
 * Props for `MesheryPatternGrid` (`MesheryPatternGridView`).
 */
export interface MesheryPatternGridProps {
  designEdits: DesignEdits;
  patterns?: MesheryPattern[] | undefined;
  handlePublish: (formData: unknown) => void;
  handleUnpublishModal: (event: React.MouseEvent, pattern: MesheryPattern) => () => Promise<void>;
  handleClone: (patternId: string, name: string) => void;
  handleSubmit: PatternSubmitHandler;
  setSelectedPattern: React.Dispatch<React.SetStateAction<SelectedPatternState>>;
  selectedPattern: SelectedPatternState;
  pages?: number | undefined;
  setPage: (page: number) => void;
  selectedPage?: number | undefined;
  canPublishPattern?: boolean | undefined;
  publishModal: PublishModalState;
  setPublishModal: React.Dispatch<React.SetStateAction<PublishModalState>>;
  publishSchema: PublishFormSchema;
  user?: MesheryPatternUser | undefined;
  handleInfoModal: (pattern: MesheryPattern) => void;
  handleEvaluateRelationship: (pattern: MesheryPattern) => void;
  openDeployModal: PatternLifecycleModalHandler;
  openValidationModal: PatternLifecycleModalHandler;
  openUndeployModal: PatternLifecycleModalHandler;
  openDryRunModal: PatternLifecycleModalHandler;
  hideVisibility?: boolean | undefined;
  arePatternsReadOnly?: boolean | undefined;
  selectedK8sContexts?: string[] | undefined;
  supportedTypes?: string | undefined;
  patternErrors?: unknown[] | undefined;
  fetch?: (() => void) | undefined;
  'data-testid'?: string | undefined;
}

/**
 * JSON Schema shape accepted by `PatternService` and RJSF wrappers.
 */
export interface PatternJsonSchema {
  title?: string | undefined;
  description?: string | undefined;
  type?: string | undefined;
  properties?: Record<string, unknown> | unknown[] | string | null | undefined;
  required?: string[] | undefined;
  [key: string]: unknown;
}

/**
 * Props for the `PatternService` component.
 */
export interface PatternServiceProps {
  formData?: Record<string, unknown> | undefined;
  jsonSchema?: PatternJsonSchema | null | undefined;
  onChange?: ((formData: Record<string, unknown>) => void) | undefined;
  onSubmit?: (() => void) | undefined;
  onDelete?: (() => void) | undefined;
  type: 'trait' | 'workload';
  RJSFWrapperComponent?: React.ElementType | undefined;
  RJSFFormChildComponent?: React.ElementType | undefined;
}
