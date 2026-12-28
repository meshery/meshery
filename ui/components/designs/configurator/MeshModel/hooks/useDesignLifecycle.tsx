import { useEffect, useRef, useState } from 'react';
import * as jsYaml from 'js-yaml';
import { useNotification } from '../../../../../utils/hooks/useNotification';
import { EVENT_TYPES } from '../../../../../lib/event-types';
import { formatApiError } from '@/utils/helpers/meshkitError';
import { useGuardedDesignSave } from '@/utils/hooks/useGuardedDesignSave';
import {
  useUpdatePatternFileMutation,
  useDeletePatternFileMutation,
  useLazyGetDesignQuery,
} from '@/rtk-query/design';

function isPlainObject(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

export default function useDesignLifecycle() {
  const [designId, setDesignId] = useState();
  const [designJson, setDesignJson] = useState({
    name: 'Untitled Design',
    components: [],
    schemaVersion: 'designs.meshery.io/v1beta1',
  });
  const [designYaml, setDesignyaml] = useState('');
  const { notify } = useNotification();
  const [updatePatternFile] = useUpdatePatternFileMutation();
  const [deletePatternFile] = useDeletePatternFileMutation();
  const [fetchDesign] = useLazyGetDesignQuery();
  const { guardedSave, startFrom } = useGuardedDesignSave();
  // The design most recently parsed from the code editor's own text.
  const designFromEditor = useRef(undefined);
  useEffect(
    function updateDesignYamlFromJson() {
      // A design parsed from the editor is already shown as the user typed it.
      // Regenerating it with dump() drops comments and rewrites values (`key:`
      // becomes `key: null`), so the editor would replace its whole document and
      // move the cursor (#15199).
      if (designJson === designFromEditor.current) return;
      setDesignyaml(jsYaml.dump(designJson));
    },
    [designJson],
  );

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
      setDesignJson((prev) => {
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
    updatePatternFile({
      updateBody: {
        id: designJson.id,
        name: designJson.name,
        design_file: designJson,
      },
    })
      .unwrap()
      .then((data) => {
        setDesignId(data[0].id);
        startFrom(data[0].updatedAt);
        notify({
          message: `"${designJson.name}" saved`,
          event_type: EVENT_TYPES.SUCCESS,
        });
      })
      .catch((err) => {
        notify({
          message: `failed to save design file`,
          event_type: EVENT_TYPES.ERROR,
          details: err.toString(),
        });
      });
  }

  async function designUpdate() {
    try {
      await guardedSave(async (expectedUpdatedAt) => {
        const savedDesigns = await updatePatternFile({
          updateBody: {
            name: designJson.name,
            design_file: designJson,
            id: designId,
            expectedUpdatedAt,
          },
        }).unwrap();
        return savedDesigns?.[0];
      });
      notify({
        message: `"${designJson.name}" updated`,
        event_type: EVENT_TYPES.SUCCESS,
      });
    } catch (err) {
      notify({
        message: `failed to update design file: ${formatApiError(err).message}`,
        event_type: EVENT_TYPES.ERROR,
      });
    }
  }

  async function designDelete() {
    try {
      await deletePatternFile({ id: designId }).unwrap();
      notify({ message: `Design "${designJson.name}" Deleted`, event_type: EVENT_TYPES.SUCCESS });
      setDesignId(undefined);
      startFrom(undefined);
      setDesignJson({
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
    setDesignJson((prev) => ({ ...prev, name: name }));
  };

  const loadDesign = async (design_id) => {
    try {
      const data = await fetchDesign({ design_id }).unwrap();
      setDesignId(design_id);
      startFrom(data.updatedAt);
      setDesignJson(jsYaml.load(data.patternFile));
    } catch (err) {
      notify({
        message: `failed to load design file`,
        event_type: EVENT_TYPES.ERROR,
        details: err.toString(),
      });
    }
  };

  const updateDesignData = ({ yamlData }) => {
    // Keep the editor's text as typed, even while it does not parse yet.
    setDesignyaml(yamlData);
    // YAML is invalid for most of the time it is being typed. The code editor
    // marks parse errors inline at the line they occur, so they are not raised
    // as notifications here (#25360); the last valid design is kept instead.
    let designData;
    try {
      designData = jsYaml.load(yamlData);
    } catch {
      return;
    }
    // A design is a mapping. `---`, `~` and `null` parse to null, and the page
    // reads designJson.name, so anything else also keeps the last valid design
    // (#25359).
    if (!isPlainObject(designData)) return;
    designFromEditor.current = designData;
    setDesignJson(designData);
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
