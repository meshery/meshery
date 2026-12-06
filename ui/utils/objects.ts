import _ from 'lodash';

export function isEmptyAtAllDepths(input) {
  // Numeric and boolean leaves carry data, including zero and false.
  if (_.isNumber(input) || _.isBoolean(input)) {
    return false;
  }
  if (_.isArray(input)) {
    // If the input is an array, check if all items are empty at all depths
    return input.every(isEmptyAtAllDepths);
  } else if (_.isObject(input)) {
    // If the input is an object, check if all properties are empty at all depths
    return _.every(input, isEmptyAtAllDepths);
  } else {
    // If the input is not an array or object, check if it's empty
    return _.isEmpty(input);
  }
}

/**
 * Finds the first nested object in a tree-like structure that satisfies a given condition.
 *
 * @param {Object} object - The root object to start the search.
 * @param {Function} condition - A function that takes an object as an argument and returns a boolean indicating if the condition is met.
 * @returns {Object|null} - The first object that satisfies the condition, or null if no matching object is found.
 */
export const findNestedObject = (object, condition) => {
  const stack = [object];
  while (stack.length) {
    const currentObject = stack.pop();
    if (condition(currentObject)) {
      return currentObject;
    }
    if (_.isObject(currentObject) || _.isArray(currentObject)) {
      if (_.isObject(currentObject) || _.isArray(currentObject)) {
        const values = _.values(currentObject).filter((value) => value !== currentObject.models);
        stack.push(...values);
      }
    }
  }
  return null;
};
/**
 * Accept object and removes empty properties from object.
 **/
export const filterEmptyFields = (data) => {
  if (!data) {
    return {};
  }

  return Object.keys(data).reduce((acc, key) => {
    if (data[key] !== undefined && data[key] !== '') {
      acc[key] = data[key];
    }
    return acc;
  }, {});
};

/**
 * Checks whether a backend `deletedAt` field represents a soft-deleted record.
 * Handles `null`/`undefined`, SQL/GORM nullable time objects (`{ Time, Valid }`),
 * ISO timestamp strings, and Go's zero-time string (an unset `time.Time`).
 */
export const isSoftDeleted = (deletedAt) => {
  if (deletedAt == null) {
    return false;
  }
  if (typeof deletedAt === 'object' && 'Valid' in deletedAt) {
    return Boolean(deletedAt.Valid);
  }
  if (typeof deletedAt === 'string') {
    // Go serializes an unset time.Time as 0001-01-01T00:00:00Z, not null.
    return deletedAt !== '' && !deletedAt.startsWith('0001-01-01');
  }
  return Boolean(deletedAt);
};
