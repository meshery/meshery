import _ from 'lodash';

export const WILDCARD_V = 'All Versions';

import {
  fetchCategories,
  getComponentFromModelApi,
  getModelFromCategoryApi,
  getVersionedComponentFromModel,
} from '../../api/meshmodel';
import { compose } from 'lodash/fp';
import { useEffect, useState } from 'react';
import getMostRecentVersion, {
  versionSortComparatorFn,
  sortAndGroupVersionsInModel,
} from '../versionSort';

const handleError = (e) => {
  console.error('MeshModel error occurred', e);
};

function apiGroupKindKey(component) {
  const version = typeof component.version === 'string' ? component.version : '';
  const slash = version.lastIndexOf('/');
  const group = slash === -1 ? '' : version.slice(0, slash);
  return `${group}/${component.kind}`;
}

function componentToLatestApiVersion(components) {
  const componentToAPiVersionMap = {}; // this is for storing all the apiVersions of similar components in order to get the most recent at the end

  [...components].forEach((componentDef) => {
    const key = apiGroupKindKey(componentDef.component);
    componentToAPiVersionMap[key] = [
      ...(componentToAPiVersionMap[key] || []),
      componentDef.component.version,
    ];
  });

  Object.keys(componentToAPiVersionMap).forEach((key) => {
    componentToAPiVersionMap[key] = getMostRecentVersion(componentToAPiVersionMap[key]);
  });

  return componentToAPiVersionMap;
}

function removeDuplicateMeshModelComponents(componentDefs) {
  const componentClone = [...componentDefs];
  const cmpToApiVersion = componentToLatestApiVersion(componentClone);
  // component kind set keeps track of redudant components
  const componentKindUniqueSet = new Set();
  return componentClone
    .filter((componentDef) => {
      const kind = componentDef.component;
      // filter unique components
      // already found in the unique set, means that it is already filtered
      if (componentKindUniqueSet.has(kind)) {
        return false;
      }

      componentKindUniqueSet.add(kind);
      return true;
    })
    .map((componentDef) => ({
      // on all unique components, set the apiVersion to latest one
      ...componentDef,
      apiVersion:
        cmpToApiVersion[apiGroupKindKey(componentDef.component)] || componentDef.component.version, // fallback in case of mishap
    }));
}

function sortMeshModelComponents(componentDefs) {
  return [...componentDefs].sort((a, b) => a.component.kind.localeCompare(b.component.kind));
}

export const removeDuplicatesAndSortByAlphabet = _.flowRight(
  sortMeshModelComponents,
  removeDuplicateMeshModelComponents,
);

// processing includes sorting and deduplicating components
function getProcessedMeshModelResponseData(meshModelResponse) {
  return [...meshModelResponse]
    .map((meshmodel) => ({
      ...meshmodel,
      components: removeDuplicatesAndSortByAlphabet(meshmodel.components),
    }))
    .sort((modelA, modelB) => versionSortComparatorFn(modelA.version, modelB.version))
    .reverse(); // sort the versions in reverse order
}

function deduplicatedListOfComponentsFromAllVersions(componentDefs) {
  const uniqueComponents = [
    ...new Set(componentDefs.map((componentDef) => componentDef.component.kind)),
  ];
  return uniqueComponents.map((compKind) =>
    componentDefs.find((componentDef) => componentDef.component.kind === compKind),
  );
}

function groupComponentsByVersion(componentDefs) {
  const versions = [
    ...new Set(componentDefs?.map((componentDef) => componentDef.model.model.version) || []),
  ];

  if (versions.length > 1) {
    return [
      {
        version: WILDCARD_V,
        components: deduplicatedListOfComponentsFromAllVersions(componentDefs),
      },
      ...versions.map((version) => ({
        version: version,
        components: componentDefs.filter(
          (componentDef) => componentDef.model.model.version === version,
        ),
      })),
    ];
  }

  // don't attach the wildcards
  return versions.map((version) => ({
    version: version,
    components: componentDefs.filter(
      (componentDef) => componentDef.model.model.version === version,
    ),
  }));
}
const processGroups = compose(getProcessedMeshModelResponseData, groupComponentsByVersion);

function hasIdentity(value: unknown) {
  return typeof value === 'string' && value.trim() !== '';
}

function registrantIdentity(model) {
  const registrant = model?.registrant;
  if (hasIdentity(model?.registrantId)) return model.registrantId;
  if (hasIdentity(registrant?.id)) return registrant.id;
  if (hasIdentity(registrant?.kind) && hasIdentity(registrant?.hostname)) {
    return [registrant.kind, registrant.hostname];
  }
}

export function versionScope({ model, component }) {
  return JSON.stringify([
    model?.id,
    model?.name,
    model?.model?.version,
    registrantIdentity(model),
    apiGroupKindKey(component),
  ]);
}

export function getProcessedComponentsData(componentDefs) {
  // All Versions drops all but the first definition per kind. Index the original
  // response so that choice can still be compared within its own model version.
  const versions = new Map<string, Set<string>>();
  for (const definition of componentDefs ?? []) {
    const version = definition.component.version;
    if (typeof version !== 'string' || !version.trim()) continue;
    const { model, component } = definition;
    if (
      !(hasIdentity(model.id) || hasIdentity(model.name)) ||
      !hasIdentity(model.model.version) ||
      !registrantIdentity(model) ||
      !hasIdentity(component.kind)
    ) {
      continue;
    }
    const key = versionScope(definition);
    const values = versions.get(key) ?? new Set<string>();
    values.add(version);
    versions.set(key, values);
  }
  const alternatives = new Map(
    Array.from(versions, ([key, values]) => [key, Object.freeze([...values])]),
  );
  return processGroups(componentDefs).map((group) => ({
    ...group,
    versionsFor: (definition) => alternatives.get(versionScope(definition)) ?? [],
  }));
}

function convertToArray(item) {
  if (Array.isArray(item)) return item;

  return [item];
}

export function useMeshModelComponents({ groupVersions = true } = {}) {
  const [meshmodelComponents, setMeshModelComponents] = useState({});
  const [categories, setCategories] = useState([]);
  const [models, setModels] = useState({});

  useEffect(() => {
    fetchCategories()
      .then((categoryJson) => {
        setCategories(
          categoryJson.categories.sort((catA, catB) => catA.name.localeCompare(catB.name)),
        );
      })
      .catch(handleError);
  }, []);

  async function getModelFromCategory(category) {
    // already fetched the models from catgory and stored
    if (models[category]) {
      return;
    }

    getModelFromCategoryApi(category)
      .then((response) => {
        setModels((previous) => ({
          ...previous,
          [category]: groupVersions
            ? sortAndGroupVersionsInModel(response.models)
            : response.models,
        }));
      })
      .catch(handleError);
  }

  async function getComponentsFromModel(modelName, version) {
    if (!version) {
      if (!meshmodelComponents[modelName]) {
        const modelData = await getComponentFromModelApi(modelName);

        setMeshModelComponents(
          Object.assign(
            { ...meshmodelComponents },
            {
              [modelName]: getProcessedComponentsData(modelData.components),
            },
          ),
        );
      }
      return;
    }

    if (
      !meshmodelComponents[modelName] ||
      !convertToArray(meshmodelComponents[modelName])?.find(
        (model) => model.model.version === version,
      )
    ) {
      const modelData = await getVersionedComponentFromModel(modelName, version);
      setMeshModelComponents(
        Object.assign(
          { ...meshmodelComponents },
          {
            [modelName]: getProcessedComponentsData(modelData.components),
          },
        ),
      );
    }
  }

  return {
    models,
    meshmodelComponents,
    getModelFromCategory,
    getComponentsFromModel,
    categories,
  };
}
