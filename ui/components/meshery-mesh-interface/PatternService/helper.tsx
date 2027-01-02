import React from 'react';
import _ from 'lodash';
import { useTheme } from '@/theme';
import { CredentialRjsfSchemasV1Beta1, CredentialRjsfUiSchemasV1Beta1 } from '@meshery/schemas';

/**
 * Returns a value safe to use as React child or tooltip/label text.
 * Prevents React error #130 (Objects are not valid as a React child).
 * Use for schema title/description, rawErrors, or any value that might be an object.
 */
export function safeDisplayValue(value) {
  if (value == null) return '';
  if (typeof value === 'string' || typeof value === 'number' || typeof value === 'boolean')
    return value;
  if (React.isValidElement(value)) return value;
  return String(value);
}

/**
 * Returns a string safe for title/label/tooltip (never an object).
 */
export function safeStringTitle(value) {
  if (value == null) return '';
  if (typeof value === 'string') return value;
  if (typeof value === 'number' || typeof value === 'boolean') return String(value);
  return String(value);
}

function deleteTitleFromJSONSchema(jsonSchema) {
  return { ...jsonSchema, title: '' };
}

function deleteDescriptionFromJSONSchema(jsonSchema) {
  return { ...jsonSchema, description: '' };
}

/**
 * remove top-level title, top-level description and
 * handle non-RJSF compliant fields
 *
 * @param {Object.<String, Object>} jsonSchema
 * @returns
 */
export function getRefinedJsonSchema(jsonSchema, hideTitle = true, handleError) {
  let refinedSchema;
  try {
    refinedSchema = hideTitle ? deleteTitleFromJSONSchema(jsonSchema) : jsonSchema;
    refinedSchema = deleteDescriptionFromJSONSchema(refinedSchema);
    refinedSchema.properties =
      refinedSchema?.properties && sortProperties(refinedSchema.properties); // temporarily commented
    recursivelyParseJsonAndCheckForNonRJSFCompliantFields(refinedSchema);
  } catch (e) {
    console.trace(e);
    handleError(e, 'schema parsing problem');
  }
  return refinedSchema;
}

/**
 * Check if the exsxceptional type fields are present in the schema
 * returns false if any of the exceptional-fields are not present else
 * returns the type of the exceptional-field
 *
 * @see https://kubernetes.io/docs/tasks/extend-kubernetes/custom-resources/custom-resource-definitions/#specifying-a-structural-schema
 */
function getXKubenetesToRJSFCompatibleFieldType(schema) {
  // todo: add more
  const xKubernetesIntOrString = 'x-kubernetes-int-or-string';
  const xKubernetesPreserveUnknownFields = 'x-kubernetes-preserve-unknown-fields';

  const exceptionalFieldToTypeMap = {
    [xKubernetesIntOrString]: 'string', // string can hold integers too
    [xKubernetesPreserveUnknownFields]: schema?.type || 'object',
  };

  let returnedType;

  Object.keys(exceptionalFieldToTypeMap).some((field) => {
    if (
      Object.prototype.hasOwnProperty.call(schema, field) &&
      !Object.prototype.hasOwnProperty.call(schema, 'type')
    ) {
      returnedType = exceptionalFieldToTypeMap[field];
      delete schema[field];
      return true;
    }
  });

  // handle other x-kubernetes
  if (!returnedType) {
    const keys = Object.keys(schema);
    const isXKubernetesFieldPresent = keys.find((key) => {
      if (key.startsWith('x-kubernetes')) {
        return true;
      }
      return false;
    });

    if (isXKubernetesFieldPresent) {
      delete schema[isXKubernetesFieldPresent];
    }
  }

  return returnedType || false;
}

// Order of properties in the form
const sortOrder = ['string', 'integer', 'number', 'boolean', 'array', 'object'];
// Reversed keys to handle oneof, anyof and allof fields
export const userPromptKeys = ['allOf', 'anyOf', 'oneOf'];

/**
 * Sorts the properties of the jsonSchema in the order of the sortOrder.
 * @param {*} properties
 * @returns
 */
const sortProperties = (properties) => {
  const sortedProperties = {};
  Object.keys(properties)
    .sort((a, b) => {
      // when we have properties[a or b], if we have allOf, oneOf, anyOf, we need to handle them
      let a_type = properties[a]?.type;
      let b_type = properties[b]?.type;
      // if we have oneOf, anyOf, allOf, we need to handle them
      userPromptKeys.forEach((key) => {
        if (properties[a]?.[key]) {
          a_type = properties[a]?.[key][0]?.type;
        }
        if (properties[b]?.[key]) {
          b_type = properties[b]?.[key][0]?.type;
        }
      });
      return (
        sortOrder.indexOf(a_type) - sortOrder.indexOf(b_type) // sort by type
      );
    })
    .forEach((key) => {
      sortedProperties[key] = properties[key];
      if (properties[key]?.properties) {
        // Handles the Objects in the schema
        sortedProperties[key].properties = sortProperties(properties[key].properties, sortOrder);
      }

      if (properties[key].items?.properties) {
        // Handles Arrays in the schema
        sortedProperties[key].items.properties = sortProperties(
          properties[key].items.properties,
          sortOrder,
        );
      }

      if (properties[key] || properties[key].items) {
        // Handles oneOf, anyOf, allOf
        const handleReserve =
          properties[key]?.oneOf ||
          properties[key]?.anyOf ||
          properties[key]?.allOf ||
          properties[key]?.items?.oneOf ||
          properties[key]?.items?.anyOf ||
          properties[key]?.items?.allOf;
        if (!handleReserve) return;
        handleReserve.forEach((item, index) => {
          if (item.properties) {
            // Handles the Objects in the schema
            handleReserve[index].properties = sortProperties(item.properties, sortOrder);
          }
          if (item.items?.properties) {
            // Handles Arrays in the schema
            handleReserve[index].items.properties = sortProperties(
              item.items.properties,
              sortOrder,
            );
          }
        });
      }
    });
  return sortedProperties;
};

/**
 * Provides us the hyperlink text.
 * @param {*} description
 * @param {*} linkText
 * @returns
 */

const getHyperLinkWithDescription = (description, linkColor) => {
  const markdownLinkRegex = /\[([^\]]+)]\((https?:\/\/[^\s]+)\)/g;
  const urlRegex = /(https?:\/\/[^\s]+)/g;

  let processedDescription = description?.replace(markdownLinkRegex, (match, text, url) => {
    return `<a href="${url}" style="color: ${linkColor};" target="_blank" rel="noreferrer">${text}</a>`;
  });

  if (!markdownLinkRegex.test(description)) {
    processedDescription = processedDescription?.replace(
      urlRegex,
      (url) =>
        `<a href="${url}" style="color: ${linkColor};" target="_blank" rel="noreferrer">${url}</a>`,
    );
  }

  return processedDescription;
};

export const HyperLinkDiv = ({ text }) => {
  const theme = useTheme();
  return (
    <div
      dangerouslySetInnerHTML={{
        __html: getHyperLinkWithDescription(text, theme.palette.primary.main),
      }}
    />
  );
};

// Backward-compatible alias for legacy callers that imported `getHyperLinkDiv`.
export const getHyperLinkDiv = (text) => <HyperLinkDiv text={text} />;
/**
 * Returns the supported credential types from the canonical schemas package.
 * @returns {string[]}
 */
export const getCredentialTypes = () => {
  return Object.keys(CredentialRjsfSchemasV1Beta1);
};

/**
 * Returns the canonical RJSF schema for the credentials from @meshery/schemas.
 * @param {string} [type]
 * @returns {object | undefined}
 */
export const getSchema = (type) => {
  if (!type) return undefined;
  return CredentialRjsfSchemasV1Beta1[type.toLowerCase()];
};

/**
 * Returns the canonical RJSF uiSchema for the credentials from @meshery/schemas.
 * @param {string} [type]
 * @returns {object | undefined}
 */
export const getUiSchema = (type) => {
  if (!type) return undefined;
  return CredentialRjsfUiSchemasV1Beta1[type.toLowerCase()];
};

const isRecord = (v: unknown): v is Record<string, unknown> =>
  Boolean(v) && typeof v === 'object' && !Array.isArray(v);

const isSecretField = (propSchema: unknown, propUi: unknown): boolean =>
  Boolean(
    (isRecord(propSchema) && propSchema.writeOnly) ||
    (isRecord(propUi) && propUi['ui:widget'] === 'password'),
  );

/**
 * Strips writeOnly / password fields from initialData so sensitive credentials
 * are not echoed back into form fields on edit.
 */
export const sanitizeInitialData = (
  data: Record<string, unknown>,
  schema: Record<string, unknown> | undefined,
  uiSchema: Record<string, unknown> | undefined,
): Record<string, unknown> => {
  if (!isRecord(data)) return data;
  const props = isRecord(schema?.properties) ? schema.properties : undefined;
  const result: Record<string, unknown> = {};
  for (const [k, v] of Object.entries(data)) {
    const propSchema = props?.[k];
    const propUi = uiSchema?.[k];
    if (isSecretField(propSchema, propUi)) continue;
    result[k] = isRecord(v)
      ? sanitizeInitialData(
          v,
          isRecord(propSchema) ? propSchema : undefined,
          isRecord(propUi) ? propUi : undefined,
        )
      : v;
  }
  return result;
};

/**
 * Removes empty password / writeOnly fields from submitted form secret data
 * so an empty password field on edit does not blank out the stored secret.
 */
export const cleanEmptyPasswordFields = (
  data: Record<string, unknown>,
  schema: Record<string, unknown> | undefined,
  uiSchema: Record<string, unknown> | undefined,
): Record<string, unknown> => {
  if (!isRecord(data)) return data;
  const props = isRecord(schema?.properties) ? schema.properties : undefined;
  const result: Record<string, unknown> = {};
  for (const [k, v] of Object.entries(data)) {
    const propSchema = props?.[k];
    const propUi = uiSchema?.[k];
    if (isSecretField(propSchema, propUi) && (v === '' || v == null)) continue;
    if (isRecord(v)) {
      const nested = cleanEmptyPasswordFields(
        v,
        isRecord(propSchema) ? propSchema : undefined,
        isRecord(propUi) ? propUi : undefined,
      );
      if (Object.keys(nested).length > 0) result[k] = nested;
    } else if (v !== undefined) {
      result[k] = v;
    }
  }
  return result;
};

/**
 * Derives an edit-safe RJSF JSON Schema by recursively removing writeOnly /
 * password fields from `required` when editing an existing credential, while
 * keeping non-secret fields required and leaving creation schemas untouched.
 */
export const buildCredentialFormSchema = (
  schema: Record<string, unknown> | undefined,
  uiSchema: Record<string, unknown> | undefined,
  isEdit: boolean,
): Record<string, unknown> | undefined => {
  if (!schema || !isEdit || !isRecord(schema)) return schema;
  const props = isRecord(schema.properties) ? schema.properties : undefined;
  const clone: Record<string, unknown> = { ...schema };

  if (Array.isArray(schema.required) && props) {
    const remaining = schema.required.filter(
      (key) => typeof key === 'string' && !isSecretField(props[key], uiSchema?.[key]),
    );
    if (remaining.length > 0) {
      clone.required = remaining;
    } else {
      delete clone.required;
    }
  }

  if (props) {
    const nextProps: Record<string, unknown> = {};
    for (const [k, propSchema] of Object.entries(props)) {
      const propUi = uiSchema?.[k];
      nextProps[k] = isRecord(propSchema)
        ? buildCredentialFormSchema(propSchema, isRecord(propUi) ? propUi : undefined, true)
        : propSchema;
    }
    clone.properties = nextProps;
  }

  return clone;
};

/**
 * Calculates the grid for the object field template.
 * @param {*} element
 * @returns
 */
export const calculateGrid = (element) => {
  let type = element?.type;
  const __additional_property = element?.__additional_property;
  const schema = element?.content?.props?.schema;
  if (!type && schema) {
    // handle anyOf, oneOf, allOf
    userPromptKeys.forEach((key) => {
      if (schema[key]?.[0]?.type) {
        type = schema[key][0].type;
      }
    });
  }
  const grid = {
    xs: 12,
    md: 12,
    lg: 12,
  };

  if (type === 'object' || type === 'array' || __additional_property) {
    grid.lg = 12;
  }

  // if fields have custom annotations to grid them differently
  const gridArea = schema?.['x-rjsf-grid-area'];
  if (
    typeof gridArea === 'number' &&
    Number.isInteger(gridArea) &&
    gridArea >= 1 &&
    gridArea <= 12
  ) {
    grid.lg = gridArea;
  }

  return grid;
};

/**
 * An inline object mutating function that could detect and handle the
 * exceptional kubernetes field that are not valid RJSF constructs
 *
 * @param {Object} jsonSchema
 * @returns
 */
function recursivelyParseJsonAndCheckForNonRJSFCompliantFields(jsonSchema) {
  if (!jsonSchema || _.isEmpty(jsonSchema)) {
    return;
  }

  // 1. Handling the special kubernetes types
  const rjsfFieldType = getXKubenetesToRJSFCompatibleFieldType(jsonSchema);
  if (rjsfFieldType) {
    jsonSchema.type = rjsfFieldType; // Mutating original object by adding a valid type field
  }

  // handle allOf
  if (Object.prototype.hasOwnProperty.call(jsonSchema, 'allOf')) {
    jsonSchema.allOf.forEach((item) => {
      recursivelyParseJsonAndCheckForNonRJSFCompliantFields(item);
    });
  }

  // handle oneOf
  if (Object.prototype.hasOwnProperty.call(jsonSchema, 'oneOf')) {
    jsonSchema.oneOf.forEach((item) => {
      recursivelyParseJsonAndCheckForNonRJSFCompliantFields(item);
    });
  }

  // handle anyof
  if (Object.prototype.hasOwnProperty.call(jsonSchema, 'anyOf')) {
    jsonSchema.anyOf.forEach((item) => {
      recursivelyParseJsonAndCheckForNonRJSFCompliantFields(item);
    });
  }

  if (jsonSchema.type === 'object' && jsonSchema.additionalProperties) {
    recursivelyParseJsonAndCheckForNonRJSFCompliantFields(jsonSchema.additionalProperties);
  }

  if (jsonSchema.type === 'object') {
    const properties = jsonSchema.properties;

    properties &&
      Object.keys(properties).forEach((key) => {
        recursivelyParseJsonAndCheckForNonRJSFCompliantFields(properties[key]);
      });
  }

  if (jsonSchema.type === 'array') {
    const items = jsonSchema.items;
    items && recursivelyParseJsonAndCheckForNonRJSFCompliantFields(items);
  }

  return jsonSchema;
}
