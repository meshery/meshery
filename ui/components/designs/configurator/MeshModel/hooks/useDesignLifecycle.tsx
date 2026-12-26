import { useEffect, useRef, useState } from 'react';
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

export default function useDesignLifecycle() {
  // A design can be reopened with the same ID while a previous delete is pending.
  const editingSession = useRef(0);
  const documentRevision = useRef(0);
  const pendingSaveSession = useRef();
  const persistedDesignId = useRef();
  const [designId, setDesignId] = useState();
  const [editorState, setEditorState] = useState({
    document: {
      name: 'Untitled Design',
      components: [],
      schemaVersion: 'designs.meshery.io/v1beta1',
    },
    editorOwnsYaml: false,
    detachedIds: new Set<string>(),
  });
  const designJson = editorState.document;
  const [designYaml, setDesignyaml] = useState('');
  const { notify } = useNotification();
  const [updatePatternFile] = useUpdatePatternFileMutation();
  const [deletePatternFile] = useDeletePatternFileMutation();
  const [fetchDesign] = useLazyGetDesignQuery();
  useEffect(
    function updateDesignYamlFromJson() {
      // Metadata cleanup must not replace raw text the user is editing, including
      // incomplete YAML. Form changes and new loads still regenerate the document.
      if (editorState.editorOwnsYaml) return;
      setDesignyaml(jsYaml.dump(editorState.document));
    },
    [editorState],
  );

  function updateDocument(update) {
    documentRevision.current += 1;
    setEditorState((previous) => ({
      ...previous,
      document: update(previous.document),
      editorOwnsYaml: false,
    }));
  }

  function replaceDocument(document) {
    setEditorState({
      document,
      editorOwnsYaml: false,
      detachedIds: new Set<string>(),
    });
  }

  function withoutDesignId(document) {
    const { id: _id, ...detachedDocument } = document;
    return detachedDocument;
  }

  function setPersistedDesignId(id) {
    persistedDesignId.current = id;
    setDesignId(id);
  }

  function detachDeletedDesign(deletedDesignId) {
    const wasBound = persistedDesignId.current === deletedDesignId;
    if (wasBound) setPersistedDesignId(undefined);
    setEditorState((previous) => {
      const hasDeletedId = previous.document.id === deletedDesignId;
      if (!wasBound && !hasDeletedId) return previous;
      return {
        ...previous,
        document: hasDeletedId ? withoutDesignId(previous.document) : previous.document,
        detachedIds: new Set([...previous.detachedIds, deletedDesignId]),
      };
    });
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

  function designSave() {
    const savedSession = ++editingSession.current;
    pendingSaveSession.current = savedSession;
    updatePatternFile({
      updateBody: {
        id: designJson.id,
        name: designJson.name,
        design_file: designJson,
      },
    })
      .unwrap()
      .then((data) => {
        if (pendingSaveSession.current === savedSession) pendingSaveSession.current = undefined;
        if (editingSession.current !== savedSession) return;

        editingSession.current += 1;
        setPersistedDesignId(data[0].id);
        notify({
          message: `"${designJson.name}" saved`,
          event_type: EVENT_TYPES.SUCCESS,
        });
      })
      .catch((err) => {
        if (pendingSaveSession.current === savedSession) pendingSaveSession.current = undefined;
        if (editingSession.current === savedSession) editingSession.current += 1;
        notify({
          message: `failed to save design file`,
          event_type: EVENT_TYPES.ERROR,
          details: err.toString(),
        });
      });
  }

  async function designUpdate() {
    try {
      await updatePatternFile({
        updateBody: {
          name: designJson.name,
          design_file: designJson,
          id: designId,
        },
      }).unwrap();
      notify({
        message: `"${designJson.name}" updated`,
        event_type: EVENT_TYPES.SUCCESS,
      });
    } catch (err) {
      notify({
        message: `failed to update design file`,
        event_type: EVENT_TYPES.ERROR,
        details: err.toString(),
      });
    }
  }

  async function designDelete() {
    const deletedDesignId = persistedDesignId.current;
    const deletedDesignName = designJson.name;
    const deletedSession = editingSession.current;
    const deletedDocumentRevision = documentRevision.current;
    try {
      await deletePatternFile({ id: deletedDesignId }).unwrap();
      notify({ message: `Design "${deletedDesignName}" Deleted`, event_type: EVENT_TYPES.SUCCESS });
      if (
        editingSession.current !== deletedSession ||
        documentRevision.current !== deletedDocumentRevision ||
        pendingSaveSession.current === deletedSession
      ) {
        detachDeletedDesign(deletedDesignId);
        return;
      }

      editingSession.current += 1;
      setPersistedDesignId(undefined);
      replaceDocument({
        name: 'Untitled Design',
        components: [],
        schemaVersion: 'designs.meshery.io/v1beta1',
      });
    } catch (err) {
      return notify({
        message: `failed to delete design file`,
        event_type: EVENT_TYPES.ERROR,
        details: err.toString(),
      });
    }
  }

  const updateDesignName = (name) => {
    updateDocument((prev) => ({ ...prev, name: name }));
  };

  const loadDesign = async (design_id) => {
    const loadedSession = ++editingSession.current;
    try {
      const data = await fetchDesign({ design_id }).unwrap();
      const loadedDesign = jsYaml.load(data.patternFile);
      if (editingSession.current !== loadedSession) return;

      editingSession.current += 1;
      setPersistedDesignId(design_id);
      replaceDocument(loadedDesign);
    } catch (err) {
      notify({
        message: `failed to load design file`,
        event_type: EVENT_TYPES.ERROR,
        details: err.toString(),
      });
    }
  };

  const updateDesignData = ({ yamlData }) => {
    documentRevision.current += 1;
    // Keep the editor's text as typed, even while it does not parse yet.
    setDesignyaml(yamlData);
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
    setEditorState((previous) => {
      if (!isPlainObject(designData))
        return previous.editorOwnsYaml ? previous : { ...previous, editorOwnsYaml: true };
      // Raw YAML may still show a detached ID. Never reattach that deleted
      // record to the structured draft merely because the user continues typing.
      const document = previous.detachedIds.has(designData.id)
        ? withoutDesignId(designData)
        : designData;
      return { ...previous, document, editorOwnsYaml: true };
    });
  };
  return {
    designJson,
    onSettingsChange,
    onSubmit,
    onDelete,
    designYaml,
    designSave,
    designUpdate,
    designId,
    designDelete,
    updateDesignName,
    loadDesign,
    updateDesignData,
  };
}
