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
 * of the "falsy" objects except empty array, and will prune empty object
 * elements inside arrays. Tuples keep their item positions.
 * @param {*} obj object that needs to be cleaned
 * @param {*} [schema] optional schema describing the object
 */
export function recursiveCleanObjectExceptEmptyArray(obj, schema) {
  if (Array.isArray(obj)) {
    if (isPlainObject(schema) && schema.type === 'array' && Array.isArray(schema.items)) {
      for (let i = 0; i < obj.length; i++) {
        const item = obj[i];
        if (!item || typeof item !== 'object') continue;

        recursiveCleanObjectExceptEmptyArray(item, schema.items[i]);

        if (!Array.isArray(item) && Object.keys(item).length === 0) {
          delete obj[i];
        }
      }
      return;
    }

    const itemSchema =
      isPlainObject(schema) && schema.type === 'array' && !Array.isArray(schema.items)
        ? schema.items
        : undefined;
    for (let i = obj.length - 1; i >= 0; i--) {
      const item = obj[i];
      if (!item || typeof item !== 'object') continue;

      recursiveCleanObjectExceptEmptyArray(item, itemSchema);

      if (!Array.isArray(item) && Object.keys(item).length === 0) {
        obj.splice(i, 1);
      }
    }
    return;
  }

  for (const k in obj) {
    const value = obj[k];
    if (!value || typeof value !== 'object') continue;

    const childSchema = isPlainObject(schema) ? getPropertySchema(schema, k, value) : undefined;
    recursiveCleanObjectExceptEmptyArray(value, childSchema);

    if (!Array.isArray(value) && Object.keys(value).length === 0) delete obj[k];
  }
}

/**
 * createPatternFromConfig will take in the form data
 * and will create a valid pattern from it
 *
 * It will/may also perform some sanitization on the
 * given inputs
 * @param {*} config
 * @param {string} namespace
 * @param {boolean} [partialClean]
 * @param {*} [schema] optional schema describing the config
 */
export function createPatternFromConfig(config, namespace, partialClean = false, schema) {
  const pattern = {
    name: `pattern-${trueRandom().toString(36).substr(2, 5)}`,
    services: {},
  };
  const cleanedConfig = structuredClone(config);
  partialClean
    ? recursiveCleanObjectExceptEmptyArray(cleanedConfig, schema)
    : recursiveCleanObject(cleanedConfig);

  Object.keys(cleanedConfig).forEach((key) => {
    // Add it only if the settings are non empty or "true"
    if (cleanedConfig[key].settings) {
      // const name = PascalCaseToKebab(key);
      pattern.services[key] = cleanedConfig[key];

      pattern.services[key].namespace = namespace;
    }
  });

  Object.keys(pattern.services).forEach((key) => {
    // Delete the settings attribute/field if it is set to "true"
    if (pattern.services[key].settings === true) delete pattern.services[key].settings;
  });

  return pattern;
}

function isPlainObject(value) {
  return value !== null && typeof value === 'object' && !Array.isArray(value);
}

// Numeric schemas may be plain (`type: 'integer'`) or nullable (`type:
// ['integer', 'null']`). Enum-constrained items resolve their own empty value
// via CustomSelectWidget, so they are deliberately excluded.
function isNumericSchema(schema) {
  if (!isPlainObject(schema) || Array.isArray(schema.enum)) return false;
  const types = Array.isArray(schema.type) ? schema.type : [schema.type];
  const nonNullTypes = types.filter((type) => type !== 'null');
  return (
    nonNullTypes.length > 0 && nonNullTypes.every((type) => type === 'number' || type === 'integer')
  );
}

function isNullableSchema(schema) {
  return schema?.nullable === true || (Array.isArray(schema?.type) && schema.type.includes('null'));
}

function sameArrayValue(value, previousValue) {
  if (!Array.isArray(value) || !Array.isArray(previousValue)) return false;
  if (value.length !== previousValue.length) return false;
  return value.every((item, index) => Object.is(item, previousValue[index]));
}

function deepEqual(left, right) {
  if (Object.is(left, right)) return true;
  if (Array.isArray(left) && Array.isArray(right)) {
    return (
      left.length === right.length && left.every((item, index) => deepEqual(item, right[index]))
    );
  }
  if (isPlainObject(left) && isPlainObject(right)) {
    const leftKeys = Object.keys(left);
    if (leftKeys.length !== Object.keys(right).length) return false;
    return leftKeys.every(
      (key) => Object.prototype.hasOwnProperty.call(right, key) && deepEqual(left[key], right[key]),
    );
  }
  return false;
}

const IGNORED_VALUE = Symbol('ignoredValue');

function isNumericArraySchema(schema) {
  return (
    isPlainObject(schema) &&
    schema.type === 'array' &&
    !Array.isArray(schema.items) &&
    isNumericSchema(schema.items)
  );
}

function stripNumericArrays(value, schema) {
  if (isNumericArraySchema(schema)) return IGNORED_VALUE;
  if (Array.isArray(value)) {
    const itemSchema =
      isPlainObject(schema) && schema.type === 'array' && !Array.isArray(schema.items)
        ? schema.items
        : undefined;
    return value.map((item) => stripNumericArrays(item, itemSchema));
  }
  if (isPlainObject(value)) {
    const stripped = {};
    for (const [key, childValue] of Object.entries(value)) {
      const childSchema = isPlainObject(schema) ? getPropertySchema(schema, key, value) : undefined;
      const child = stripNumericArrays(childValue, childSchema);
      if (child !== IGNORED_VALUE) stripped[key] = child;
    }
    return stripped;
  }
  return value;
}

function projectNumericArrays(value, schema) {
  if (isNumericArraySchema(schema)) return { numericArray: value };
  if (!isPlainObject(schema)) return value;
  if (schema.type === 'array') {
    if (Array.isArray(schema.items)) return IGNORED_VALUE;
    if (!Array.isArray(value)) return value;
    const projectedItems = value.map((item) => projectNumericArrays(item, schema.items));
    if (projectedItems.every((item) => item === IGNORED_VALUE)) return IGNORED_VALUE;
    return { array: projectedItems };
  }
  if (isPlainObject(value)) {
    const projected = {};
    for (const [key, childValue] of Object.entries(value)) {
      const childSchema = getPropertySchema(schema, key, value);
      const child = projectNumericArrays(childValue, childSchema);
      if (child !== IGNORED_VALUE) projected[key] = child;
    }
    if (Object.keys(projected).length === 0) return IGNORED_VALUE;
    return projected;
  }
  return IGNORED_VALUE;
}

function uniqueCandidates(previousItems, used) {
  const candidates = [];
  previousItems.forEach((candidate, index) => {
    if (used[index]) return;
    if (candidates.some((candidateIndex) => deepEqual(previousItems[candidateIndex], candidate))) {
      return;
    }
    candidates.push(index);
  });
  return candidates;
}

function countMatchingNumericArrays(value, previousValue, schema) {
  if (isNumericArraySchema(schema)) {
    return sameArrayValue(value, previousValue) ? 1 : 0;
  }
  if (!isPlainObject(schema)) return 0;
  if (schema.type === 'array') {
    if (Array.isArray(schema.items) || !Array.isArray(value) || !Array.isArray(previousValue)) {
      return 0;
    }
    const length = Math.min(value.length, previousValue.length);
    let score = 0;
    for (let index = 0; index < length; index += 1) {
      score += countMatchingNumericArrays(value[index], previousValue[index], schema.items);
    }
    return score;
  }
  if (!isPlainObject(value) || !isPlainObject(previousValue)) return 0;
  let score = 0;
  for (const [key, childValue] of Object.entries(value)) {
    if (!Object.prototype.hasOwnProperty.call(previousValue, key)) continue;
    const childSchema = getPropertySchema(schema, key, value);
    if (!childSchema) continue;
    score += countMatchingNumericArrays(childValue, previousValue[key], childSchema);
  }
  return score;
}

function alignPreviousItems(value, previousItems, itemSchema) {
  const aligned = value.map(() => []);
  if (!Array.isArray(previousItems) || previousItems.length === 0) return aligned;
  const used = previousItems.map(() => false);
  const resolved = value.map(() => false);

  // Exact-match pass. A greedy match is unsafe when several new rows are
  // identical to the same previous row (or one new row matches several
  // previous rows): we cannot tell which row is the edited one, so keep every
  // exact candidate and let per-array comparison preserve untouched arrays.
  const exactCandidates = value.map((item) => {
    return previousItems.reduce((indices, candidate, candidateIndex) => {
      if (deepEqual(item, candidate)) indices.push(candidateIndex);
      return indices;
    }, []);
  });
  const claimCounts = previousItems.map(() => 0);
  exactCandidates.forEach((indices) => {
    indices.forEach((candidateIndex) => {
      claimCounts[candidateIndex] += 1;
    });
  });

  value.forEach((item, index) => {
    const candidates = exactCandidates[index];
    if (candidates.length === 0) return;
    if (candidates.length === 1 && claimCounts[candidates[0]] === 1) {
      const matchIndex = candidates[0];
      if (index < previousItems.length) {
        used[matchIndex] = true;
      }
      resolved[index] = true;
      aligned[index] = [previousItems[matchIndex]];
      return;
    }
    resolved[index] = true;
    aligned[index] = candidates.map((candidateIndex) => previousItems[candidateIndex]);
  });

  const unusedCandidates = uniqueCandidates(previousItems, used);
  value.forEach((item, index) => {
    if (resolved[index] || index >= previousItems.length) return;
    const changedCandidates = [];
    const unchangedCandidates = [];
    unusedCandidates.forEach((candidateIndex) => {
      const candidate = previousItems[candidateIndex];
      if (
        deepEqual(stripNumericArrays(item, itemSchema), stripNumericArrays(candidate, itemSchema))
      ) {
        changedCandidates.push(candidateIndex);
      }
      if (
        deepEqual(
          projectNumericArrays(item, itemSchema),
          projectNumericArrays(candidate, itemSchema),
        )
      ) {
        unchangedCandidates.push(candidateIndex);
      }
    });
    const matchedCandidates = new Set([...changedCandidates, ...unchangedCandidates]);
    if (matchedCandidates.size > 0) {
      unusedCandidates.forEach((candidateIndex) => {
        if (countMatchingNumericArrays(item, previousItems[candidateIndex], itemSchema) > 0) {
          matchedCandidates.add(candidateIndex);
        }
      });
    }
    if (matchedCandidates.size > 0) {
      aligned[index] = Array.from(matchedCandidates).map(
        (candidateIndex) => previousItems[candidateIndex],
      );
    }
  });

  const claimed = new Set();
  aligned.forEach((candidates, rowIndex) => {
    if (rowIndex >= previousItems.length) return;
    candidates.forEach((candidate) => {
      const candidateIndex = previousItems.indexOf(candidate);
      if (candidateIndex !== -1) claimed.add(candidateIndex);
    });
  });
  used.forEach((isUsed, index) => {
    if (isUsed) claimed.add(index);
  });

  const unresolvedRows = [];
  value.forEach((_, index) => {
    if (aligned[index].length > 0) return;
    unresolvedRows.push(index);
  });

  const availableCandidates = new Set(
    previousItems.map((_, index) => index).filter((index) => !claimed.has(index)),
  );
  const assignedRows = new Set();
  const reservedCandidates = new Set();

  unresolvedRows.forEach((rowIndex) => {
    if (rowIndex >= previousItems.length) return;
    if (assignedRows.has(rowIndex)) return;
    const candidateIndex = rowIndex;
    const sameIndexScore = countMatchingNumericArrays(
      value[rowIndex],
      previousItems[candidateIndex],
      itemSchema,
    );
    if (sameIndexScore <= 0) {
      return;
    }
    let bestAlternativeScore = 0;
    availableCandidates.forEach((availableIndex) => {
      if (availableIndex === candidateIndex) return;
      const score = countMatchingNumericArrays(
        value[rowIndex],
        previousItems[availableIndex],
        itemSchema,
      );
      if (score > bestAlternativeScore) bestAlternativeScore = score;
    });
    if (bestAlternativeScore > sameIndexScore) {
      return;
    }
    if (bestAlternativeScore === sameIndexScore) {
      // Keep every tied candidate for per-array comparison and prevent the
      // scored fallback from assigning the same-index row.
      const tiedCandidates = Array.from(availableCandidates).filter(
        (availableIndex) =>
          countMatchingNumericArrays(value[rowIndex], previousItems[availableIndex], itemSchema) ===
          sameIndexScore,
      );
      if (tiedCandidates.length > 0) {
        tiedCandidates.forEach((candidateIndex) => reservedCandidates.add(candidateIndex));
        assignedRows.add(rowIndex);
        aligned[rowIndex] = tiedCandidates.map((availableIndex) => previousItems[availableIndex]);
        return;
      }
    }
    if (availableCandidates.has(candidateIndex)) {
      assignedRows.add(rowIndex);
      availableCandidates.delete(candidateIndex);
      aligned[rowIndex] = [previousItems[candidateIndex]];
      return;
    }
    if (used[candidateIndex]) return;
    const donorIndexes = [];
    aligned.forEach((candidates, alignedRowIndex) => {
      if (
        alignedRowIndex !== rowIndex &&
        alignedRowIndex < previousItems.length &&
        !resolved[alignedRowIndex] &&
        candidates.includes(previousItems[candidateIndex])
      ) {
        donorIndexes.push(alignedRowIndex);
      }
    });
    if (donorIndexes.length === 0) return;
    donorIndexes.forEach((donorIndex) => {
      aligned[donorIndex] = aligned[donorIndex].filter(
        (candidate) => candidate !== previousItems[candidateIndex],
      );
      if (aligned[donorIndex].length === 0 && !unresolvedRows.includes(donorIndex)) {
        unresolvedRows.push(donorIndex);
      }
    });
    assignedRows.add(rowIndex);
    aligned[rowIndex] = [previousItems[candidateIndex]];
  });

  const assignScoredFallback = (rows) => {
    const scoredPairs = [];
    rows.forEach((rowIndex) => {
      availableCandidates.forEach((candidateIndex) => {
        if (reservedCandidates.has(candidateIndex)) return;
        const score = countMatchingNumericArrays(
          value[rowIndex],
          previousItems[candidateIndex],
          itemSchema,
        );
        if (score > 0) {
          scoredPairs.push({
            rowIndex,
            candidateIndex,
            score,
            distance: Math.abs(rowIndex - candidateIndex),
          });
        }
      });
    });

    scoredPairs.sort((left, right) => {
      if (right.score !== left.score) return right.score - left.score;
      if (left.distance !== right.distance) return left.distance - right.distance;
      if (left.rowIndex !== right.rowIndex) return left.rowIndex - right.rowIndex;
      return left.candidateIndex - right.candidateIndex;
    });

    scoredPairs.forEach(({ rowIndex, candidateIndex }) => {
      if (assignedRows.has(rowIndex) || !availableCandidates.has(candidateIndex)) return;
      assignedRows.add(rowIndex);
      availableCandidates.delete(candidateIndex);
      aligned[rowIndex] = [previousItems[candidateIndex]];
    });
  };

  assignScoredFallback(unresolvedRows.filter((rowIndex) => rowIndex < previousItems.length));
  assignScoredFallback(unresolvedRows.filter((rowIndex) => !assignedRows.has(rowIndex)));

  return aligned;
}

function propertyMatchesValue(propertySchema, value) {
  if (!isPlainObject(propertySchema)) return true;
  if (
    Object.prototype.hasOwnProperty.call(propertySchema, 'const') &&
    !Object.is(propertySchema.const, value)
  ) {
    return false;
  }
  if (
    Array.isArray(propertySchema.enum) &&
    !propertySchema.enum.some((enumValue) => Object.is(enumValue, value))
  ) {
    return false;
  }
  return true;
}

function branchMatchesValue(branch, value) {
  if (!isPlainObject(branch) || !isPlainObject(value)) return false;
  if (branch.type !== undefined) {
    const types = Array.isArray(branch.type) ? branch.type : [branch.type];
    if (!types.includes('object')) return false;
  }
  if (
    Array.isArray(branch.required) &&
    branch.required.some((key) => !Object.prototype.hasOwnProperty.call(value, key))
  ) {
    return false;
  }
  if (isPlainObject(branch.properties)) {
    for (const [key, propertySchema] of Object.entries(branch.properties)) {
      if (!Object.prototype.hasOwnProperty.call(value, key)) continue;
      if (!propertyMatchesValue(propertySchema, value[key])) return false;
    }
  }
  return true;
}

function getPropertySchema(schema, key, value) {
  if (!isPlainObject(schema)) return undefined;
  if (
    isPlainObject(schema.properties) &&
    Object.prototype.hasOwnProperty.call(schema.properties, key)
  ) {
    return schema.properties[key];
  }
  // Schemas arrive dereferenced (the generated model catalog has no JSON
  // Pointer `$ref`s and Kubernetes discovery resolves them before registration),
  // so `$ref` is not resolved here. Map-valued `additionalProperties` schemas are
  // not traversed either.
  if (Array.isArray(schema.allOf)) {
    for (const branch of schema.allOf) {
      const propertySchema = getPropertySchema(branch, key, value);
      if (propertySchema) return propertySchema;
    }
  }
  for (const combinator of ['oneOf', 'anyOf']) {
    const branches = schema[combinator];
    if (!Array.isArray(branches)) continue;
    const matchingBranches = branches.filter((branch) => branchMatchesValue(branch, value));
    // Ambiguous or unmatched unions leave the value untouched rather than
    // guessing a branch that may describe a different type.
    if (matchingBranches.length !== 1) return undefined;
    return getPropertySchema(matchingBranches[0], key, value);
  }
  return undefined;
}

function sanitizeValueWithSchema(value, schema, previousValues) {
  if (!isPlainObject(schema)) return value;

  if (schema.type === 'array') {
    // Tuple items are out of scope; leave their behaviour unchanged.
    if (Array.isArray(schema.items)) return value;

    const items = schema.items;
    if (isNumericSchema(items)) {
      if (!Array.isArray(value)) return value;
      // Only clean arrays whose value changed since the previous settings, so
      // pre-existing items in untouched arrays are not silently dropped. When
      // several previous rows are candidates, an array matching any of them is
      // untouched.
      if (previousValues.some((previousValue) => sameArrayValue(value, previousValue))) {
        return value;
      }
      const nullable = isNullableSchema(items);
      const cleaned = value.filter(
        (item) => item !== '' && item !== undefined && (nullable || item !== null),
      );
      return cleaned.length === value.length ? value : cleaned;
    }

    if (!Array.isArray(value) || !isPlainObject(items)) return value;
    const previousItems = previousValues
      .filter((previousValue) => Array.isArray(previousValue))
      .flat();
    const previousItemCandidates = alignPreviousItems(value, previousItems, items);
    let changed = false;
    const cleaned = value.map((item, index) => {
      const nextItem = sanitizeValueWithSchema(item, items, previousItemCandidates[index]);
      if (nextItem !== item) changed = true;
      return nextItem;
    });
    return changed ? cleaned : value;
  }

  if (!isPlainObject(value)) return value;

  let changed = false;
  const cleaned = {};
  for (const [key, childValue] of Object.entries(value)) {
    const childSchema = getPropertySchema(schema, key, value);
    const previousChildValues = previousValues
      .filter(
        (previousValue) =>
          isPlainObject(previousValue) && Object.prototype.hasOwnProperty.call(previousValue, key),
      )
      .map((previousValue) => previousValue[key]);
    const nextChild = childSchema
      ? sanitizeValueWithSchema(childValue, childSchema, previousChildValues)
      : childValue;
    if (nextChild !== childValue) changed = true;
    cleaned[key] = nextChild;
  }
  return changed ? cleaned : value;
}

/**
 * Removes emptied slots from changed numeric (number/integer item) arrays.
 * Cleared numeric inputs keep `''` in form state so they stay editable, but
 * serialising that sentinel would produce an invalid array item. Arrays whose
 * value is unchanged from `previousValue` are preserved, including pre-existing
 * null/'' items. Other array shapes (strings, enums, objects, tuples) are left
 * untouched.
 *
 * @param {*} value Form data to sanitize
 * @param {Record<string, any>} schema RJSF schema describing the form data
 * @param {*} [previousValue] Previous form data used to detect unchanged arrays
 * @returns {*} Sanitized form data
 */
export function sanitizeNumericArrayItems(value, schema, previousValue) {
  return sanitizeValueWithSchema(value, schema, previousValue === undefined ? [] : [previousValue]);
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
    // left alone.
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

    // Numeric array items share the undefined -> null problem for empty slots.
    // Emitting '' keeps the cleared input mounted and editable; PatternServiceFormCore
    // omits emptied numeric slots from the emitted settings (see sanitizeNumericArrayItems).
    if (isNumericSchema(schema.items)) {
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
