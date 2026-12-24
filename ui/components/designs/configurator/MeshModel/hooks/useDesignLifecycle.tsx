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

function isValidDesignYaml(yamlData: string): boolean {
  try {
    return isPlainObject(jsYaml.load(yamlData));
  } catch {
    return false;
  }
}

const INITIAL_DESIGN_JSON = {
  name: 'Untitled Design',
  components: [],
  schemaVersion: 'designs.meshery.io/v1beta1',
};

export default function useDesignLifecycle() {
  const loadRequestRef = useRef(0);
  const [designId, setDesignId] = useState();
  const [designJson, setDesignJson] = useState(INITIAL_DESIGN_JSON);
  const [savedDesignJson, setSavedDesignJson] = useState(INITIAL_DESIGN_JSON);
  const [designYaml, setDesignyaml] = useState(() => jsYaml.dump(INITIAL_DESIGN_JSON));
  const [savedDesignYaml, setSavedDesignYaml] = useState(() => jsYaml.dump(INITIAL_DESIGN_JSON));
  const activeDesignIdRef = useRef(designId);
  activeDesignIdRef.current = designId;
  const editRevisionRef = useRef(0);
  const { notify } = useNotification();
  const [updatePatternFile] = useUpdatePatternFileMutation();
  const [deletePatternFile] = useDeletePatternFileMutation();
  const [fetchDesign] = useLazyGetDesignQuery();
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

  async function designSave(): Promise<boolean> {
    if (!isValidDesignYaml(designYaml)) {
      notify({
        message: `cannot save: design YAML is invalid`,
        event_type: EVENT_TYPES.ERROR,
      });
      return false;
    }
    const submittedDesign = designJson;
    const submittedYaml = jsYaml.dump(submittedDesign);
    const submittedId = designId;
    const submittedRevision = editRevisionRef.current;
    try {
      const data = await updatePatternFile({
        updateBody: {
          id: submittedDesign.id,
          name: submittedDesign.name,
          design_file: submittedDesign,
        },
      }).unwrap();
      if (activeDesignIdRef.current === submittedId) {
        setDesignId(data[0].id);
        setSavedDesignJson(submittedDesign);
        setSavedDesignYaml(submittedYaml);
        if (editRevisionRef.current === submittedRevision) {
          setDesignyaml(submittedYaml);
        }
      }
      notify({
        message: `"${submittedDesign.name}" saved`,
        event_type: EVENT_TYPES.SUCCESS,
      });
      return true;
    } catch (err) {
      notify({
        message: `failed to save design file`,
        event_type: EVENT_TYPES.ERROR,
        details: err.toString(),
      });
      return false;
    }
  }

  async function designUpdate(): Promise<boolean> {
    if (!isValidDesignYaml(designYaml)) {
      notify({
        message: `cannot update: design YAML is invalid`,
        event_type: EVENT_TYPES.ERROR,
      });
      return false;
    }
    const submittedDesign = designJson;
    const submittedYaml = jsYaml.dump(submittedDesign);
    const submittedId = designId;
    const submittedRevision = editRevisionRef.current;
    loadRequestRef.current += 1;
    try {
      await updatePatternFile({
        updateBody: {
          name: submittedDesign.name,
          design_file: submittedDesign,
          id: submittedId,
        },
      }).unwrap();
      if (activeDesignIdRef.current === submittedId) {
        setSavedDesignJson(submittedDesign);
        setSavedDesignYaml(submittedYaml);
        if (editRevisionRef.current === submittedRevision) {
          setDesignyaml(submittedYaml);
        }
      }
      notify({
        message: `"${submittedDesign.name}" updated`,
        event_type: EVENT_TYPES.SUCCESS,
      });
      return true;
    } catch (err) {
      notify({
        message: `failed to update design file`,
        event_type: EVENT_TYPES.ERROR,
        details: err.toString(),
      });
      return false;
    }
  }

  async function designDelete() {
    const deleteRevision = editRevisionRef.current;
    loadRequestRef.current += 1;
    try {
      await deletePatternFile({ id: designId }).unwrap();
      notify({ message: `Design "${designJson.name}" Deleted`, event_type: EVENT_TYPES.SUCCESS });
      setDesignId(undefined);
      if (editRevisionRef.current === deleteRevision) {
        const initialYaml = jsYaml.dump(INITIAL_DESIGN_JSON);
        designFromEditor.current = undefined;
        setDesignJson(INITIAL_DESIGN_JSON);
        setSavedDesignJson(INITIAL_DESIGN_JSON);
        setDesignyaml(initialYaml);
        setSavedDesignYaml(initialYaml);
      }
    } catch (err) {
      return notify({
        message: `failed to delete design file`,
        event_type: EVENT_TYPES.ERROR,
        details: err.toString(),
      });
    }
  }

  const updateDesignName = (name) => {
    editRevisionRef.current += 1;
    loadRequestRef.current += 1;
    setDesignJson((prev) => ({ ...prev, name: name }));
  };
  const loadDesign = async (design_id) => {
    const requestToken = ++loadRequestRef.current;
    try {
      const data = await fetchDesign({ design_id }).unwrap();
      if (requestToken !== loadRequestRef.current) {
        notify({
          message: 'design load skipped: the editor changed while loading',
          event_type: EVENT_TYPES.WARNING,
        });
        return;
      }
      const loadedDesign = jsYaml.load(data.patternFile);
      const loadedYaml = jsYaml.dump(loadedDesign);
      designFromEditor.current = undefined;
      setDesignId(design_id);
      setDesignJson(loadedDesign);
      setSavedDesignJson(loadedDesign);
      setDesignyaml(loadedYaml);
      setSavedDesignYaml(loadedYaml);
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
    editRevisionRef.current += 1;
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
    savedDesignJson,
    hasUnsavedYamlChanges: designYaml !== savedDesignYaml,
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
