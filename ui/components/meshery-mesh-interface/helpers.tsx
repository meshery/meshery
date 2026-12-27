// @ts-check
// ********************************** TYPE DEFINTIONS **********************************

import { trueRandom } from '../../lib/trueRandom';
import { userPromptKeys } from './PatternService/helper';

/**
 * getPatternAttributeName will take a json schema and will return a pattern
 * attribute name if it does exists, then it returns "NA"
 * @param {*} jsonSchema json schema of the pattern
 * @returns {string} pattern attribute name
 */
export function getPatternAttributeName(jsonSchema) {
  return jsonSchema?._internal?.patternAttributeName || 'NA';
}

/**
 * recursiveCleanObject will take an object and will remove all
 * of the "falsy" objects
 * @param {*} obj object that needs to be cleaned
 */
export function recursiveCleanObject(obj) {
  for (const k in obj) {
    if (!obj[k] || typeof obj[k] !== 'object') continue;

    recursiveCleanObject(obj[k]);

    if (Object.keys(obj[k]).length === 0) delete obj[k];
  }
  return obj;
}

/**
 * recursiveCleanObjectExceptEmptyArray will take an object and will remove all
 * of the "falsy" objects except empty array
 * @param {*} obj object that needs to be cleaned
 */
export function recursiveCleanObjectExceptEmptyArray(obj) {
  for (const k in obj) {
    if (!obj[k] || typeof obj[k] !== 'object' || Array.isArray(obj[k])) continue;

    recursiveCleanObjectExceptEmptyArray(obj[k]);

    if (Object.keys(obj[k]).length === 0) delete obj[k];
  }
}

/**
 * createPatternFromConfig will take in the form data
 * and will create a valid pattern from it
 *
 * It will/may also perform some sanitization on the
 * given inputs
 * @param {*} config
 */
export function createPatternFromConfig(config, namespace, partialClean = false) {
  const pattern = {
    name: `pattern-${trueRandom().toString(36).substr(2, 5)}`,
    services: {},
  };
  partialClean ? recursiveCleanObjectExceptEmptyArray(config) : recursiveCleanObject(config);

  Object.keys(config).forEach((key) => {
    // Add it only if the settings are non empty or "true"
    if (config[key].settings) {
      // const name = PascalCaseToKebab(key);
      pattern.services[key] = config[key];

      pattern.services[key].namespace = namespace;
    }
  });

  Object.keys(pattern.services).forEach((key) => {
    // Delete the settings attribute/field if it is set to "true"
    if (pattern.services[key].settings === true) delete pattern.services[key].settings;
  });

  return pattern;
}

/**
 * The rjsf json schema builder for the ui
 * inplace builds the obj recursively according
 * to the schema provided
 *
 * @param {Record<string, any>} schema The RJSF schema
 * @param {*} uiSchema uiSchema
 * @returns
 */
function jsonSchemaBuilder(schema, uiSchema) {
  if (!schema) return;

  userPromptKeys.forEach((key) => {
    if (Object.prototype.hasOwnProperty.call(schema, key)) {
      schema[key]?.forEach((item) => {
        jsonSchemaBuilder(item, uiSchema);
      });
    }
  });

  if (schema.type === 'object' || Object.prototype.hasOwnProperty.call(schema, 'properties')) {
    // to handle objects as well as oneof, anyof and allof fields
    for (let key in schema.properties) {
      uiSchema[key] = {};

      // handle percentage for range widget
      if (
        (schema.properties?.[key]['type'] === 'number' ||
          schema.properties?.[key].type === 'integer') &&
        key.toLowerCase().includes('percent')
      ) {
        uiSchema[key]['ui:widget'] = 'range';
      }

      if (
        schema.properties?.[key]['type'] === 'string' &&
        (key.toLowerCase().includes('primarycolor') || key.toLowerCase().includes('secondarycolor'))
      ) {
        uiSchema[key]['ui:widget'] = 'color';
      }

      jsonSchemaBuilder(schema.properties?.[key], uiSchema[key]);
    }
    return;
  }

  if (schema.type === 'array') {
    uiSchema['items'] = {
      'ui:label': false,
    };

    // Clearing a scalar array item emits `undefined`, and ArrayField keeps that
    // empty slot: serialising the design then writes `null`, which is not a
    // valid `string` item. An empty string is, so emit '' instead.
    //
    // Only plain string items are handled here. Enum items (including an empty
    // `enum: []`) resolve their own empty value (see CustomSelectWidget), object
    // items have no scalar empty value, and a tuple schema (`items` is an array)
    // has no single item type to describe here, so all three are deliberately
    // left alone. Number and integer items share the empty-slot problem but are
    // not covered yet (tracked in #26131).
    //
    // This matches the shapes the schema generator emits. Across the generated
    // component schemas, an array's `items` never uses a type array
    // (`type: ['string', 'null']`) and never an empty enum; nullability is
    // spelled `nullable: true` alongside `type: 'string'`, and scalar unions
    // (e.g. `oneOf` of formats) still carry `type: 'string'`, so both are
    // covered here. Items whose only shape is `oneOf`/`anyOf` without `type`
    // also carry `properties` (object unions) and have no scalar empty value.
    //
    // A string item constrained by `const` is left alone as well: `''` would
    // not satisfy the const, so its cleared slot must keep the empty sentinel
    // instead of becoming an invalid value.
    if (
      schema.items?.type === 'string' &&
      schema.items.const === undefined &&
      !Array.isArray(schema.items.enum)
    ) {
      uiSchema['items']['ui:emptyValue'] = '';
    }

    jsonSchemaBuilder(schema.items, uiSchema['items']);
    return;
  }

  // A field carrying a schema `default` cannot be cleared: on empty input RJSF
  // unsets the key and then re-applies the default, so the old value comes back
  // before the user can type a replacement. Emitting '' instead of undefined
  // keeps the cleared value. Only fields that actually have a non-empty default
  // need this; the rest already clear correctly, and changing them would turn an
  // omitted key into `field: ""` in the design. Select widgets resolve their own
  // empty value (see CustomSelectWidget), so leave enums alone.
  //
  // Numbers need this too, but `ui:emptyValue` alone is not enough: RJSF's stock
  // NumberField maps '' to undefined via `asNumber`, which unsets the key so the
  // schema default is re-applied. CustomNumberField keeps '' in form state so the
  // cleared value reaches the saved settings (see RJSFCustomComponents).
  if (
    (schema.type === 'string' || schema.type === 'number' || schema.type === 'integer') &&
    schema.default !== undefined &&
    schema.default !== '' &&
    !schema.enum
  ) {
    uiSchema['ui:emptyValue'] = '';
  }

  // Schema-level hint for the empty input, translated to the RJSF ui option.
  // Follows the `x-rjsf-grid-area` convention: an annotation on the schema that
  // the form layer reads, rather than a value the user would have to delete.
  if (schema['x-rjsf-placeholder']) {
    uiSchema['ui:placeholder'] = schema['x-rjsf-placeholder'];
  }

  if (uiSchema['ui:widget']) {
    // if widget is already assigned, don't go over
    return;
  }

  if (schema.type === 'number' || schema.type === 'integer') {
    schema['maximum'] = 99999;
    schema['minimum'] = 0;
  }
}

/**
 * Builds ui schema and sets the required rjsf ui
 * properties
 *
 * @param {Record.<string, any>} schema RJSF json Schema
 * @returns
 */
export function buildUiSchema(schema) {
  const uiSchemaObj = {};
  // 1. Build ui schema
  jsonSchemaBuilder(schema, uiSchemaObj);

  // 2. Set the ordering of the components
  uiSchemaObj['ui:order'] = ['metadata', 'name', 'namespace', 'label', 'annotation', '*'];

  //3. Return the final uiSchema Object
  return uiSchemaObj;
}
