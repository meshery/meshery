import { useMemo, useRef, useState } from 'react';
import * as jsYaml from 'js-yaml';
import { useNotification } from '../../../../../utils/hooks/useNotification';
import { EVENT_TYPES } from '../../../../../lib/event-types';
import {
  useUpdatePatternFileMutation,
  useDeletePatternFileMutation,
  useLazyGetDesignQuery,
} from '@/rtk-query/design';

function isPlainObject(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

function normalizeDesignId(id: string): string {
  return UUID_RE.test(id) ? id.toLowerCase() : id;
}

function isSameDesignId(a?: string, b?: string): boolean {
  if (!a || !b) return false;
  return normalizeDesignId(a) === normalizeDesignId(b);
}

function alignTopLevelId<T extends Record<string, any>>(doc: T, id?: string): Record<string, any> {
  if (!('id' in doc)) return doc;
  if (id) return doc.id === id ? doc : { ...doc, id };
  const { id: _id, ...rest } = doc;
  return rest;
}

function untitledDesign() {
  return { name: 'Untitled Design', components: [], schemaVersion: 'designs.meshery.io/v1beta1' };
}

export default function useDesignLifecycle() {
  // A successful load opens a new document, even when reopening the same ID.
  // openDesign.current.id is the sole owner of top-level document identity.
  const openDesign = useRef<{ revision: number; id?: string }>({ revision: 0 });
  const latestLoad = useRef<{ id: string } | null>(null);
  const mutationLock = useRef(false);
  const [isMutating, setIsMutating] = useState(false);
  const [designId, setDesignId] = useState<string>();
  const [designJson, setDesignJson] = useState<Record<string, any>>(untitledDesign);
  const [rawYaml, setRawYaml] = useState<string>();
  const designYaml = useMemo(() => rawYaml ?? jsYaml.dump(designJson), [rawYaml, designJson]);
  const { notify } = useNotification();
  const [updatePatternFile] = useUpdatePatternFileMutation();
  const [deletePatternFile] = useDeletePatternFileMutation();
  const [fetchDesign] = useLazyGetDesignQuery();

  function updateDocument(update) {
    openDesign.current.revision++;
    setRawYaml(undefined);
    setDesignJson(update);
  }

  function openDocument(id, document) {
    openDesign.current = { id, revision: 0 };
    setDesignId(id);
    setDesignJson(isPlainObject(document) ? alignTopLevelId(document, id) : document);
    setRawYaml(undefined);
  }

  // The ref closes the gap before React renders the disabled toolbar.
  async function mutate(operation: () => Promise<void>) {
    if (mutationLock.current) return;
    mutationLock.current = true;
    setIsMutating(true);
    try {
      await operation();
    } finally {
      mutationLock.current = false;
      setIsMutating(false);
    }
  }

  /**
   *
   * @param {Types.ComponentDefinition} componentDefinition
   */
  function onSettingsChange(componentDefinition, formReference) {
    const {
      component,
      schemaVersion,
      version,
      model: {
        name: modelName,
        registrant: modelRegistrant,
        version: modelVersion,
        category: modelCategory,
      },
    } = componentDefinition;

    /**
     * Handles actual design-json change in response to form-data change
     * @param {*} formData
     */
    return function handledesignJsonChange(formData) {
      const referKey = formReference.current.referKey;
      const { name, namespace, labels, annotations, ...configuration } = formData;
      const newInput = {
        id: referKey,
        schemaVersion,
        version,
        // LazyComponentForm loads the schema for componentDefinition.apiVersion (the
        // most recent apiVersion for its API group and kind); save that version so the design declares
        // the schema its configuration was built from.
        component: {
          ...component,
          version: componentDefinition.apiVersion || component?.version,
        },
        displayName: name,
        model: {
          name: modelName,
          version: modelVersion,
          category: modelCategory,
          registrant: modelRegistrant,
        },
        configuration: {
          metadata: {
            labels,
            annotations,
            namespace,
          },
          ...configuration,
        },
      };
      updateDocument((prev) => {
        let newestKey = false;
        const currentJson =
          prev.components?.map((val) => {
            if (val.id == referKey) {
              newestKey = true;
              return newInput;
            }
            return val;
          }) || [];
        if (!newestKey) {
          currentJson.push(newInput);
        }

        return { ...prev, components: [...currentJson] };
      });
    };
  }

  function onSubmit() {}

  function onDelete() {}

  function saveDesign(asCopy: boolean) {
    const opened = openDesign.current;
    const currentId = opened.id;
    const requestName = designJson.name;
    // Save Design as New File always requests a server-assigned ID so it never
    // overwrites the open record or another record named in YAML.
    const requestDoc = alignTopLevelId(designJson, asCopy ? undefined : currentId);
    const id = asCopy ? undefined : currentId;
    return mutate(async () => {
      try {
        const data = await updatePatternFile({
          updateBody: { id, name: requestName, design_file: requestDoc },
        }).unwrap();
        if (asCopy && openDesign.current === opened) {
          const savedId = data[0].id;
          opened.id = savedId;
          setDesignId(savedId);
          setDesignJson((draft) => alignTopLevelId(draft, savedId));
        }
        notify({
          message: `"${requestName}" ${asCopy ? 'saved' : 'updated'}`,
          event_type: EVENT_TYPES.SUCCESS,
        });
      } catch (err) {
        notify({
          message: `failed to ${asCopy ? 'save' : 'update'} design file`,
          event_type: EVENT_TYPES.ERROR,
          details: err.toString(),
        });
      }
    });
  }

  function designDelete() {
    const opened = openDesign.current;
    const targetId = opened.id;
    const targetName = designJson.name;
    const revision = opened.revision;
    return mutate(async () => {
      try {
        await deletePatternFile({ id: targetId }).unwrap();
        notify({ message: `Design "${targetName}" Deleted`, event_type: EVENT_TYPES.SUCCESS });
        if (isSameDesignId(latestLoad.current?.id, targetId)) latestLoad.current = null;
        if (opened === openDesign.current && opened.revision === revision) {
          openDocument(undefined, untitledDesign());
          return;
        }
        // Keep edits and same-ID reopens as drafts. Leave another design alone.
        if (!targetId || !isSameDesignId(openDesign.current.id, targetId)) return;
        delete openDesign.current.id;
        setDesignId(undefined);
        setDesignJson((draft) => alignTopLevelId(draft, undefined));
      } catch (err) {
        notify({
          message: 'failed to delete design file',
          event_type: EVENT_TYPES.ERROR,
          details: err.toString(),
        });
      }
    });
  }

  const updateDesignName = (name) => {
    updateDocument((prev) => ({ ...prev, name: name }));
  };

  const loadDesign = async (design_id) => {
    // Only a newer navigation or deletion of this target invalidates a load.
    const request = { id: design_id };
    latestLoad.current = request;
    try {
      const data = await fetchDesign({ design_id }).unwrap();
      if (latestLoad.current !== request) return;
      openDocument(design_id, jsYaml.load(data.patternFile));
    } catch (err) {
      if (latestLoad.current !== request) return;
      notify({
        message: `failed to load design file`,
        event_type: EVENT_TYPES.ERROR,
        details: err.toString(),
      });
    }
  };

  const updateDesignData = ({ yamlData }) => {
    openDesign.current.revision++;
    // Keep the editor's text as typed, even while it does not parse yet.
    setRawYaml(yamlData);
    // YAML is invalid for most of the time it is being typed. The code editor
    // marks parse errors inline at the line they occur, so they are not raised
    // as notifications here (#25360); the last valid design is kept instead.
    let designData;
    try {
      designData = jsYaml.load(yamlData);
    } catch {
      designData = undefined;
    }
    // A design is a mapping. `---`, `~` and `null` parse to null, and the page
    // reads designJson.name, so anything else also keeps the last valid design
    // (#25359).
    if (!isPlainObject(designData)) return;
    // The open document owns the top-level persisted ID, never raw YAML text.
    // Nested component and relationship IDs are preserved untouched.
    setDesignJson(alignTopLevelId(designData, openDesign.current.id));
  };
  return {
    designJson,
    onSettingsChange,
    onSubmit,
    onDelete,
    designYaml,
    isMutating,
    designSave: () => saveDesign(true),
    designUpdate: () => saveDesign(false),
    designId,
    designDelete,
    updateDesignName,
    loadDesign,
    updateDesignData,
  };
}
