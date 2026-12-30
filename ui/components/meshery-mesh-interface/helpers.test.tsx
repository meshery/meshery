import { describe, expect, it, vi } from 'vitest';

vi.mock('../../lib/trueRandom', () => ({
  trueRandom: () => 0.1234567,
}));

vi.mock('./PatternService/helper', () => ({
  userPromptKeys: ['allOf', 'anyOf', 'oneOf'],
}));

import {
  buildUiSchema,
  createPatternFromConfig,
  getPatternAttributeName,
  recursiveCleanObject,
  recursiveCleanObjectExceptEmptyArray,
  sanitizeNumericArrayItems,
} from './helpers';

describe('getPatternAttributeName', () => {
  it('returns the internal pattern attribute name if present', () => {
    expect(getPatternAttributeName({ _internal: { patternAttributeName: 'foo' } })).toBe('foo');
  });

  it('returns NA when no internal data is provided', () => {
    expect(getPatternAttributeName({})).toBe('NA');
    expect(getPatternAttributeName(undefined as any)).toBe('NA');
  });
});

describe('recursiveCleanObject', () => {
  it('removes empty nested objects', () => {
    const obj: any = { a: { b: { c: {} } }, d: 'hello' };
    recursiveCleanObject(obj);
    expect(obj).toEqual({ d: 'hello' });
  });

  it('preserves non-empty descendants', () => {
    const obj: any = { a: { b: 'keep' }, c: {} };
    recursiveCleanObject(obj);
    expect(obj).toEqual({ a: { b: 'keep' } });
  });

  it('ignores primitive falsy values without recursing', () => {
    const obj: any = { a: 0, b: '', c: null, d: 'kept' };
    recursiveCleanObject(obj);
    expect(obj.d).toBe('kept');
  });
});

describe('recursiveCleanObjectExceptEmptyArray', () => {
  it('keeps empty arrays intact', () => {
    const obj: any = { tags: [], nested: { keep: 'me', empty: {} } };
    recursiveCleanObjectExceptEmptyArray(obj);
    expect(obj.tags).toEqual([]);
    expect(obj.nested.empty).toBeUndefined();
  });

  it('prunes empty objects inside arrays while keeping empty arrays', () => {
    const obj: any = {
      rules: [{}, { value: 'x', nested: {} }, { nested: {} }],
      tags: [],
      nested: { keep: 'me', empty: {} },
    };
    recursiveCleanObjectExceptEmptyArray(obj);
    expect(obj).toEqual({
      rules: [{ value: 'x' }],
      tags: [],
      nested: { keep: 'me' },
    });
  });
});

describe('createPatternFromConfig', () => {
  it('builds a pattern with services from non-empty configs', () => {
    const config = {
      Service1: { settings: { foo: 'bar' } },
      Service2: { settings: {} }, // empty settings will be cleaned
    };

    const pattern = createPatternFromConfig(config, 'default');

    expect(pattern.name).toMatch(/^pattern-/);
    expect(pattern.services.Service1).toEqual({ settings: { foo: 'bar' }, namespace: 'default' });
    // Service2 should be removed since settings was empty and got cleaned
    expect(pattern.services.Service2).toBeUndefined();
  });

  it('removes settings attribute when it is set to literal true', () => {
    const config = { ServiceA: { settings: true } };
    const pattern = createPatternFromConfig(config, 'ns');
    expect(pattern.services.ServiceA).toBeDefined();
    expect(pattern.services.ServiceA.settings).toBeUndefined();
  });

  it('supports partial cleaning that preserves empty arrays', () => {
    const config = { ServiceB: { settings: { tags: [] } } };
    const pattern = createPatternFromConfig(config, 'ns', true);
    expect(pattern.services.ServiceB.settings.tags).toEqual([]);
  });

  it('prunes empty objects inside arrays while preserving empty arrays in partial cleaning', () => {
    const config = {
      ServiceC: { settings: { ports: [], rules: [{}, { value: 'x' }] } },
    };
    const pattern = createPatternFromConfig(config, 'ns', true);
    expect(pattern.services.ServiceC.settings).toEqual({
      ports: [],
      rules: [{ value: 'x' }],
    });
  });

  it('preserves tuple positions and does not mutate input config during partial cleaning', () => {
    const schema = {
      type: 'object',
      properties: {
        ServiceT: {
          type: 'object',
          properties: {
            settings: {
              type: 'object',
              properties: {
                rules: {
                  type: 'array',
                  items: { type: 'object', properties: { value: { type: 'string' } } },
                },
                tuple: {
                  type: 'array',
                  items: [
                    { type: 'object', properties: { name: { type: 'string' } } },
                    { type: 'string' },
                  ],
                },
                tags: { type: 'array', items: { type: 'string' } },
              },
            },
          },
        },
      },
    };
    const config = {
      ServiceT: {
        settings: {
          rules: [{}, { value: 'x' }],
          tuple: [{}, 'keep'],
          tags: [],
        },
      },
    };
    const snapshot = structuredClone(config);

    const pattern = createPatternFromConfig(config, 'ns', true, schema);
    const settings = pattern.services.ServiceT.settings;

    expect(settings.rules).toEqual([{ value: 'x' }]);
    expect(settings.tuple).toHaveLength(2);
    expect(settings.tuple[0]).toBeUndefined();
    expect(settings.tuple[1]).toBe('keep');
    expect(JSON.stringify(settings.tuple)).toBe('[null,"keep"]');
    expect(settings.tags).toEqual([]);
    expect(config).toEqual(snapshot);
  });
});

describe('buildUiSchema', () => {
  it('returns ui:order with expected fields', () => {
    const schema = { type: 'object', properties: { name: { type: 'string' } } };
    const uiSchema = buildUiSchema(schema);
    expect(uiSchema['ui:order']).toEqual([
      'metadata',
      'name',
      'namespace',
      'label',
      'annotation',
      '*',
    ]);
  });

  it('marks number percent fields as range widgets', () => {
    const schema = {
      type: 'object',
      properties: { someValuePercent: { type: 'number' } },
    };
    const uiSchema = buildUiSchema(schema);
    expect(uiSchema.someValuePercent['ui:widget']).toBe('range');
  });

  it('marks color fields as color widgets', () => {
    const schema = {
      type: 'object',
      properties: { primaryColor: { type: 'string' } },
    };
    const uiSchema = buildUiSchema(schema);
    expect(uiSchema.primaryColor['ui:widget']).toBe('color');
  });

  it('handles array schemas by descending into items', () => {
    const schema = {
      type: 'array',
      items: {
        type: 'object',
        properties: { secondaryColor: { type: 'string' } },
      },
    };
    const uiSchema = buildUiSchema(schema);
    expect(uiSchema.items['ui:label']).toBe(false);
  });

  it('sets ui:emptyValue on plain string array items', () => {
    // A cleared item otherwise emits undefined, which ArrayField keeps as an
    // empty slot and the design serialises as `null`.
    const schema = {
      type: 'object',
      properties: { userGroups: { type: 'array', items: { type: 'string' } } },
    };
    const uiSchema = buildUiSchema(schema);
    expect(uiSchema.userGroups.items['ui:emptyValue']).toBe('');
  });

  it('leaves enum array items alone so select widgets keep their own empty value', () => {
    const schema = {
      type: 'object',
      properties: {
        modes: { type: 'array', items: { type: 'string', enum: ['a', 'b'] } },
      },
    };
    const uiSchema = buildUiSchema(schema);
    expect(uiSchema.modes.items).not.toHaveProperty('ui:emptyValue');
  });

  it('leaves an empty enum array item alone, like any other enum', () => {
    // An empty enum is still enum-constrained: the select widget resolves its
    // own empty value, so the scalar empty value must not be applied.
    const schema = {
      type: 'object',
      properties: { modes: { type: 'array', items: { type: 'string', enum: [] } } },
    };
    const uiSchema = buildUiSchema(schema);
    expect(uiSchema.modes.items).not.toHaveProperty('ui:emptyValue');
  });

  it('sets ui:emptyValue on nullable string array items', () => {
    // Nullability is spelled `nullable: true` beside `type: 'string'`, not as a
    // type array, so the plain string check still matches it.
    const schema = {
      type: 'object',
      properties: {
        groups: { type: 'array', items: { type: 'string', nullable: true } },
      },
    };
    const uiSchema = buildUiSchema(schema);
    expect(uiSchema.groups.items['ui:emptyValue']).toBe('');
  });

  it('sets ui:emptyValue on string array items that union formats via oneOf', () => {
    // A scalar union still declares `type: 'string'`, so it keeps the empty
    // string rather than serialising a cleared item as `null`.
    const schema = {
      type: 'object',
      properties: {
        peers: {
          type: 'array',
          items: {
            type: 'string',
            oneOf: [{ format: 'ipv4' }, { format: 'ipv6' }],
          },
        },
      },
    };
    const uiSchema = buildUiSchema(schema);
    expect(uiSchema.peers.items['ui:emptyValue']).toBe('');
  });

  it('leaves object unions that only declare oneOf alone', () => {
    const schema = {
      type: 'object',
      properties: {
        rules: {
          type: 'array',
          items: {
            oneOf: [{ required: ['value'] }, { required: ['valueFrom'] }],
            properties: { value: { type: 'string' } },
          },
        },
      },
    };
    const uiSchema = buildUiSchema(schema);
    expect(uiSchema.rules.items).not.toHaveProperty('ui:emptyValue');
  });

  it('leaves object array items alone', () => {
    const schema = {
      type: 'object',
      properties: {
        rules: {
          type: 'array',
          items: { type: 'object', properties: { host: { type: 'string' } } },
        },
      },
    };
    const uiSchema = buildUiSchema(schema);
    expect(uiSchema.rules.items).not.toHaveProperty('ui:emptyValue');
    // Descending still happens, and the nested string is unaffected.
    expect(uiSchema.rules.items.host).not.toHaveProperty('ui:emptyValue');
  });

  it('leaves tuple array items alone', () => {
    const schema = {
      type: 'object',
      properties: {
        pair: { type: 'array', items: [{ type: 'string' }, { type: 'string' }] },
      },
    };
    const uiSchema = buildUiSchema(schema);
    expect(uiSchema.pair.items).not.toHaveProperty('ui:emptyValue');
  });

  it('sets ui:emptyValue on plain number and integer array items', () => {
    // Numeric array items share the undefined -> null problem for empty slots.
    const schema = {
      type: 'object',
      properties: {
        ratios: { type: 'array', items: { type: 'number' } },
        ports: { type: 'array', items: { type: 'integer', nullable: true } },
        maybePorts: { type: 'array', items: { type: ['integer', 'null'] } },
      },
    };
    const uiSchema = buildUiSchema(schema);
    expect(uiSchema.ratios.items['ui:emptyValue']).toBe('');
    expect(uiSchema.ports.items['ui:emptyValue']).toBe('');
    expect(uiSchema.maybePorts.items['ui:emptyValue']).toBe('');
  });

  it('leaves numeric enum array items alone so select widgets keep their own empty value', () => {
    const schema = {
      type: 'object',
      properties: {
        levels: { type: 'array', items: { type: 'integer', enum: [1, 2, 3] } },
      },
    };
    const uiSchema = buildUiSchema(schema);
    expect(uiSchema.levels.items).not.toHaveProperty('ui:emptyValue');
  });

  it('leaves numeric tuple array items alone', () => {
    const schema = {
      type: 'object',
      properties: {
        pair: { type: 'array', items: [{ type: 'integer' }, { type: 'integer' }] },
      },
    };
    const uiSchema = buildUiSchema(schema);
    expect(uiSchema.pair.items).not.toHaveProperty('ui:emptyValue');
  });

  it('returns sane uiSchema when given an empty schema', () => {
    const uiSchema = buildUiSchema({});
    expect(uiSchema['ui:order']).toBeDefined();
  });

  it('sets ui:emptyValue on string fields that carry a non-empty default', () => {
    const schema = {
      type: 'object',
      properties: { namespace: { type: 'string', default: 'default' } },
    };
    const uiSchema = buildUiSchema(schema);
    expect(uiSchema.namespace['ui:emptyValue']).toBe('');
  });

  it('sets ui:emptyValue on numeric fields that carry a non-empty default', () => {
    // 7,326 numeric fields across the model catalog have defaults and hit the
    // same restore bug.
    const schema = {
      type: 'object',
      properties: {
        replicas: { type: 'integer', default: 4096 },
        ratio: { type: 'number', default: 0.5 },
      },
    };
    const uiSchema = buildUiSchema(schema);
    expect(uiSchema.replicas['ui:emptyValue']).toBe('');
    expect(uiSchema.ratio['ui:emptyValue']).toBe('');
  });

  it('leaves numeric fields without a default alone', () => {
    const schema = {
      type: 'object',
      properties: { count: { type: 'integer' } },
    };
    const uiSchema = buildUiSchema(schema);
    expect(uiSchema.count).not.toHaveProperty('ui:emptyValue');
  });

  it('leaves string fields without a default alone', () => {
    const schema = {
      type: 'object',
      properties: { plain: { type: 'string' } },
    };
    const uiSchema = buildUiSchema(schema);
    expect(uiSchema.plain).not.toHaveProperty('ui:emptyValue');
  });

  it('leaves string fields with an empty-string default alone', () => {
    // These already clear correctly; adding ui:emptyValue would turn an
    // omitted key into `field: ""` in the design.
    const schema = {
      type: 'object',
      properties: { provisioner: { type: 'string', default: '' } },
    };
    const uiSchema = buildUiSchema(schema);
    expect(uiSchema.provisioner).not.toHaveProperty('ui:emptyValue');
  });

  it('leaves enum fields alone so select widgets keep their own empty value', () => {
    const schema = {
      type: 'object',
      properties: { mode: { type: 'string', enum: ['a', 'b'], default: 'a' } },
    };
    const uiSchema = buildUiSchema(schema);
    expect(uiSchema.mode).not.toHaveProperty('ui:emptyValue');
  });

  it('translates x-rjsf-placeholder into ui:placeholder', () => {
    const schema = {
      type: 'object',
      properties: {
        name: { type: 'string', 'x-rjsf-placeholder': '<Name of the Component>' },
      },
    };
    const uiSchema = buildUiSchema(schema);
    expect(uiSchema.name['ui:placeholder']).toBe('<Name of the Component>');
  });
});

describe('sanitizeNumericArrayItems', () => {
  it('drops emptied numeric slots while keeping other values and numbers intact', () => {
    const schema = {
      type: 'object',
      properties: {
        ports: { type: 'array', items: { type: 'integer' } },
        ratios: { type: 'array', items: { type: 'number' } },
        tags: { type: 'array', items: { type: 'string' } },
      },
    };
    const value = {
      ports: ['', 8080, 0],
      ratios: [undefined, 0.5],
      tags: [''],
    };

    expect(sanitizeNumericArrayItems(value, schema)).toEqual({
      ports: [8080, 0],
      ratios: [0.5],
      tags: [''],
    });
  });

  it('drops null from non-nullable numeric arrays but keeps it when nullable', () => {
    const schema = {
      type: 'object',
      properties: {
        ports: { type: 'array', items: { type: 'integer' } },
        maybePorts: { type: 'array', items: { type: 'integer', nullable: true } },
      },
    };
    const value = {
      ports: ['', null, 8080],
      maybePorts: ['', null, 8080],
    };

    expect(sanitizeNumericArrayItems(value, schema)).toEqual({
      ports: [8080],
      maybePorts: [null, 8080],
    });
  });

  it('sanitizes nested numeric arrays through combinators and object array items', () => {
    const schema = {
      allOf: [
        {
          type: 'object',
          properties: {
            spec: {
              allOf: [
                {
                  type: 'object',
                  properties: {
                    ports: { type: 'array', items: { type: 'integer' } },
                    containers: {
                      type: 'array',
                      items: {
                        type: 'object',
                        properties: {
                          exitCodes: { type: 'array', items: { type: 'integer' } },
                        },
                      },
                    },
                  },
                },
              ],
            },
          },
        },
      ],
    };
    const value = {
      spec: {
        ports: ['', 80],
        containers: [{ exitCodes: ['', 1] }],
      },
    };

    expect(sanitizeNumericArrayItems(value, schema)).toEqual({
      spec: {
        ports: [80],
        containers: [{ exitCodes: [1] }],
      },
    });
    expect(value).toEqual({
      spec: {
        ports: ['', 80],
        containers: [{ exitCodes: ['', 1] }],
      },
    });
  });

  it('leaves numeric enums, tuples, and object unions untouched', () => {
    const schema = {
      type: 'object',
      properties: {
        levels: { type: 'array', items: { type: 'integer', enum: [1, 2, 3] } },
        pair: { type: 'array', items: [{ type: 'integer' }, { type: 'integer' }] },
        rules: {
          type: 'array',
          items: {
            oneOf: [{ required: ['value'] }, { required: ['valueFrom'] }],
            properties: { value: { type: 'string' } },
          },
        },
      },
    };
    const value = {
      levels: ['', 1],
      pair: ['', 2],
      rules: [{ value: '' }],
    };
    const snapshot = structuredClone(value);

    expect(sanitizeNumericArrayItems(value, schema)).toEqual({
      levels: ['', 1],
      pair: ['', 2],
      rules: [{ value: '' }],
    });
    expect(value).toEqual(snapshot);
  });

  it('leaves $ref schemas unresolved (schemas arrive dereferenced)', () => {
    const schema = {
      type: 'object',
      properties: {
        ports: { $ref: '#/$defs/ports' },
      },
      $defs: {
        ports: { type: 'array', items: { type: 'integer' } },
      },
    };
    const value = { ports: ['', 8080] };
    const snapshot = structuredClone(value);

    expect(sanitizeNumericArrayItems(value, schema)).toEqual({ ports: ['', 8080] });
    expect(value).toEqual(snapshot);
  });

  it('leaves numeric arrays inside additionalProperties map values untouched', () => {
    const schema = {
      type: 'object',
      properties: {
        attributes: {
          type: 'object',
          additionalProperties: {
            type: 'object',
            properties: {
              ints: { type: 'array', items: { type: 'integer' } },
            },
          },
        },
      },
    };
    const value = { attributes: { foo: { ints: ['', 1] } } };
    const snapshot = structuredClone(value);

    expect(sanitizeNumericArrayItems(value, schema)).toEqual({
      attributes: { foo: { ints: ['', 1] } },
    });
    expect(value).toEqual(snapshot);
  });

  it('leaves pre-existing numeric array entries untouched when the array value is unchanged', () => {
    const schema = {
      type: 'object',
      properties: {
        name: { type: 'string' },
        ports: { type: 'array', items: { type: 'integer' } },
      },
    };
    const previous = { name: 'old', ports: [null, '', 8080] };
    const value = { name: 'new', ports: [null, '', 8080] };
    const snapshot = structuredClone(value);

    expect(sanitizeNumericArrayItems(value, schema, previous)).toEqual({
      name: 'new',
      ports: [null, '', 8080],
    });
    expect(value).toEqual(snapshot);
  });

  it('sanitizes a numeric array when its value changed since the previous settings', () => {
    const schema = {
      type: 'object',
      properties: {
        ports: { type: 'array', items: { type: 'integer' } },
      },
    };
    const previous = { ports: ['', 8080] };
    const value = { ports: ['', 9090] };

    expect(sanitizeNumericArrayItems(value, schema, previous)).toEqual({ ports: [9090] });
  });

  it('preserves unchanged nested numeric arrays while sanitizing changed siblings', () => {
    const schema = {
      type: 'object',
      properties: {
        spec: {
          type: 'object',
          properties: {
            ports: { type: 'array', items: { type: 'integer' } },
            replicas: { type: 'array', items: { type: 'integer' } },
          },
        },
      },
    };
    const previous = { spec: { ports: [null, 80], replicas: ['', 1] } };
    const value = { spec: { ports: [null, 80], replicas: ['', 2] } };

    expect(sanitizeNumericArrayItems(value, schema, previous)).toEqual({
      spec: { ports: [null, 80], replicas: [2] },
    });
  });

  it('preserves unchanged nested numeric arrays after a sibling object-array item is removed', () => {
    const schema = {
      type: 'object',
      properties: {
        spec: {
          type: 'object',
          properties: {
            items: {
              type: 'array',
              items: {
                type: 'object',
                properties: {
                  name: { type: 'string' },
                  ports: { type: 'array', items: { type: 'integer' } },
                },
              },
            },
          },
        },
      },
    };
    const previous = {
      spec: {
        items: [
          { name: 'first', ports: [null, 80] },
          { name: 'second', ports: [null, 90] },
        ],
      },
    };
    const value = { spec: { items: [{ name: 'second', ports: [null, 90] }] } };
    const snapshot = structuredClone(value);

    expect(sanitizeNumericArrayItems(value, schema, previous)).toEqual({
      spec: { items: [{ name: 'second', ports: [null, 90] }] },
    });
    expect(value).toEqual(snapshot);
  });

  it('preserves unchanged nested numeric arrays when a surviving item is edited and a sibling removed', () => {
    const schema = {
      type: 'object',
      properties: {
        items: {
          type: 'array',
          items: {
            type: 'object',
            properties: {
              name: { type: 'string' },
              ports: { type: 'array', items: { type: 'integer' } },
            },
          },
        },
      },
    };
    const previous = {
      items: [
        { name: 'first', ports: [null, 80] },
        { name: 'second', ports: [null, 90] },
      ],
    };
    const value = { items: [{ name: 'renamed', ports: [null, 90] }] };
    const snapshot = structuredClone(value);

    expect(sanitizeNumericArrayItems(value, schema, previous)).toEqual({
      items: [{ name: 'renamed', ports: [null, 90] }],
    });
    expect(value).toEqual(snapshot);
  });

  it('preserves pre-existing numeric array entries when previous items cannot be aligned unambiguously', () => {
    const schema = {
      type: 'object',
      properties: {
        items: {
          type: 'array',
          items: {
            type: 'object',
            properties: {
              name: { type: 'string' },
              ports: { type: 'array', items: { type: 'integer' } },
            },
          },
        },
      },
    };
    const previous = {
      items: [
        { name: 'renamed', ports: [null, 80] },
        { name: 'second', ports: [null, 90] },
      ],
    };
    const value = { items: [{ name: 'renamed', ports: [null, 90] }] };
    const snapshot = structuredClone(value);

    expect(sanitizeNumericArrayItems(value, schema, previous)).toEqual({
      items: [{ name: 'renamed', ports: [null, 90] }],
    });
    expect(value).toEqual(snapshot);
  });

  it('preserves pre-existing numeric array entries when an unmatched item has conflicting candidates', () => {
    const schema = {
      type: 'object',
      properties: {
        items: {
          type: 'array',
          items: {
            type: 'object',
            properties: {
              name: { type: 'string' },
              ports: { type: 'array', items: { type: 'integer' } },
            },
          },
        },
      },
    };
    const previous = {
      items: [
        { name: 'a', ports: [null, 80] },
        { name: 'b', ports: [null, 90] },
      ],
    };
    const value = { items: [{ name: 'a', ports: [null, 90] }] };
    const snapshot = structuredClone(value);

    expect(sanitizeNumericArrayItems(value, schema, previous)).toEqual({
      items: [{ name: 'a', ports: [null, 90] }],
    });
    expect(value).toEqual(snapshot);
  });

  it('sanitizes a changed numeric array when multiple previous candidates match non-numeric fields but none match the numeric value', () => {
    const schema = {
      type: 'object',
      properties: {
        items: {
          type: 'array',
          items: {
            type: 'object',
            properties: {
              name: { type: 'string' },
              ports: { type: 'array', items: { type: 'integer' } },
            },
          },
        },
      },
    };
    const previous = {
      items: [
        { name: 'x', ports: [null, 1] },
        { name: 'x', ports: [null, 2] },
      ],
    };
    const value = { items: [{ name: 'x', ports: [''] }] };
    const snapshot = structuredClone(value);

    expect(sanitizeNumericArrayItems(value, schema, previous)).toEqual({
      items: [{ name: 'x', ports: [] }],
    });
    expect(value).toEqual(snapshot);
  });

  it('sanitizes a newly added object item when the previous array was empty', () => {
    const schema = {
      type: 'object',
      properties: {
        items: {
          type: 'array',
          items: {
            type: 'object',
            properties: {
              name: { type: 'string' },
              ports: { type: 'array', items: { type: 'integer' } },
            },
          },
        },
      },
    };
    const previous = { items: [] };
    const value = { items: [{ name: 'new', ports: [''] }] };
    const snapshot = structuredClone(value);

    expect(sanitizeNumericArrayItems(value, schema, previous)).toEqual({
      items: [{ name: 'new', ports: [] }],
    });
    expect(value).toEqual(snapshot);
  });

  it('still sanitizes a changed nested numeric array after a sibling object-array item is removed', () => {
    const schema = {
      type: 'object',
      properties: {
        spec: {
          type: 'object',
          properties: {
            items: {
              type: 'array',
              items: {
                type: 'object',
                properties: {
                  name: { type: 'string' },
                  ports: { type: 'array', items: { type: 'integer' } },
                },
              },
            },
          },
        },
      },
    };
    const previous = {
      spec: {
        items: [
          { name: 'first', ports: [null, 80] },
          { name: 'second', ports: [null, 90] },
        ],
      },
    };
    const value = { spec: { items: [{ name: 'second', ports: [null, 95] }] } };

    expect(sanitizeNumericArrayItems(value, schema, previous)).toEqual({
      spec: { items: [{ name: 'second', ports: [95] }] },
    });
  });

  it('sanitizes a new item appended after an existing one while preserving the existing item', () => {
    const schema = {
      type: 'object',
      properties: {
        items: {
          type: 'array',
          items: {
            type: 'object',
            properties: {
              name: { type: 'string' },
              ports: { type: 'array', items: { type: 'integer' } },
            },
          },
        },
      },
    };
    const previous = { items: [{ name: 'first', ports: [null, 80] }] };
    const value = {
      items: [
        { name: 'first', ports: [null, 80] },
        { name: 'second', ports: [''] },
      ],
    };
    const snapshot = structuredClone(value);

    expect(sanitizeNumericArrayItems(value, schema, previous)).toEqual({
      items: [
        { name: 'first', ports: [null, 80] },
        { name: 'second', ports: [] },
      ],
    });
    expect(value).toEqual(snapshot);
  });

  it('sanitizes an appended item that matches an unused previous candidate', () => {
    const schema = {
      type: 'object',
      properties: {
        items: {
          type: 'array',
          items: {
            type: 'object',
            properties: {
              name: { type: 'string' },
              ports: { type: 'array', items: { type: 'integer' } },
            },
          },
        },
      },
    };
    const previous = { items: [{ name: 'a', ports: [null, 80] }] };
    const value = {
      items: [
        { name: 'a', ports: [null, 90] },
        { name: 'b', ports: [null, 80] },
      ],
    };
    const snapshot = structuredClone(value);

    expect(sanitizeNumericArrayItems(value, schema, previous)).toEqual({
      items: [
        { name: 'a', ports: [90] },
        { name: 'b', ports: [80] },
      ],
    });
    expect(value).toEqual(snapshot);
  });

  it('preserves untouched items shifted past the previous length by a front insert', () => {
    const schema = {
      type: 'object',
      properties: {
        items: {
          type: 'array',
          items: {
            type: 'object',
            properties: {
              name: { type: 'string' },
              ports: { type: 'array', items: { type: 'integer' } },
            },
          },
        },
      },
    };
    const previous = {
      items: [
        { name: 'a', ports: [null, 80] },
        { name: 'b', ports: [null, 90] },
      ],
    };
    const value = {
      items: [
        { name: 'new', ports: [''] },
        { name: 'a', ports: [null, 80] },
        { name: 'b', ports: [null, 90] },
      ],
    };
    const snapshot = structuredClone(value);

    expect(sanitizeNumericArrayItems(value, schema, previous)).toEqual({
      items: [
        { name: 'new', ports: [] },
        { name: 'a', ports: [null, 80] },
        { name: 'b', ports: [null, 90] },
      ],
    });
    expect(value).toEqual(snapshot);
  });

  it('preserves a beyond-length exact match when the within-length item does not explain it', () => {
    const schema = {
      type: 'object',
      properties: {
        items: {
          type: 'array',
          items: {
            type: 'object',
            properties: {
              name: { type: 'string' },
              ports: { type: 'array', items: { type: 'integer' } },
            },
          },
        },
      },
    };
    const previous = { items: [{ name: 'a', ports: [null, 80] }] };
    const value = {
      items: [
        { name: 'new', ports: [''] },
        { name: 'a', ports: [null, 80] },
      ],
    };
    const snapshot = structuredClone(value);

    expect(sanitizeNumericArrayItems(value, schema, previous)).toEqual({
      items: [
        { name: 'new', ports: [] },
        { name: 'a', ports: [null, 80] },
      ],
    });
    expect(value).toEqual(snapshot);
  });

  it('keeps a within-length edited row aligned when a beyond-length row is an exact duplicate', () => {
    const schema = {
      type: 'object',
      properties: {
        items: {
          type: 'array',
          items: {
            type: 'object',
            properties: {
              name: { type: 'string' },
              ports: { type: 'array', items: { type: 'integer' } },
              codes: { type: 'array', items: { type: 'integer' } },
            },
          },
        },
      },
    };
    const previous = {
      items: [{ name: 'a', ports: [null, 80], codes: [null, 1] }],
    };
    const value = {
      items: [
        { name: 'a', ports: [null, 90], codes: [null, 1] },
        { name: 'a', ports: [null, 80], codes: [null, 1] },
      ],
    };
    const snapshot = structuredClone(value);

    expect(sanitizeNumericArrayItems(value, schema, previous)).toEqual({
      items: [
        { name: 'a', ports: [90], codes: [null, 1] },
        { name: 'a', ports: [null, 80], codes: [null, 1] },
      ],
    });
    expect(value).toEqual(snapshot);
  });

  it('preserves untouched numeric arrays when a displaced row is edited and another row took its positional slot', () => {
    const schema = {
      type: 'object',
      properties: {
        items: {
          type: 'array',
          items: {
            type: 'object',
            properties: {
              name: { type: 'string' },
              ports: { type: 'array', items: { type: 'integer' } },
              codes: { type: 'array', items: { type: 'integer' } },
            },
          },
        },
      },
    };
    const previous = {
      items: [
        { name: 'a', ports: [null, 80], codes: [null, 1] },
        { name: 'b', ports: [null, 90], codes: [null, 2] },
      ],
    };
    const value = {
      items: [
        { name: 'b', ports: [null, 90], codes: [null, 2] },
        { name: 'a-renamed', ports: [null, 99], codes: [null, 1] },
      ],
    };
    const snapshot = structuredClone(value);

    expect(sanitizeNumericArrayItems(value, schema, previous)).toEqual({
      items: [
        { name: 'b', ports: [null, 90], codes: [null, 2] },
        { name: 'a-renamed', ports: [99], codes: [null, 1] },
      ],
    });
    expect(value).toEqual(snapshot);
  });

  it('preserves untouched numeric arrays when a front-inserted row displaces an edited row', () => {
    const schema = {
      type: 'object',
      properties: {
        items: {
          type: 'array',
          items: {
            type: 'object',
            properties: {
              name: { type: 'string' },
              ports: { type: 'array', items: { type: 'integer' } },
              codes: { type: 'array', items: { type: 'integer' } },
            },
          },
        },
      },
    };
    const previous = { items: [{ name: 'a', ports: [null, 80], codes: [null, 1] }] };
    const value = {
      items: [
        { name: 'new', ports: [''], codes: [''] },
        { name: 'a-renamed', ports: [null, 99], codes: [null, 1] },
      ],
    };
    const snapshot = structuredClone(value);

    expect(sanitizeNumericArrayItems(value, schema, previous)).toEqual({
      items: [
        { name: 'new', ports: [], codes: [] },
        { name: 'a-renamed', ports: [99], codes: [null, 1] },
      ],
    });
    expect(value).toEqual(snapshot);
  });

  it('does not let an appended clone steal the previous candidate from an edited row', () => {
    const schema = {
      type: 'object',
      properties: {
        items: {
          type: 'array',
          items: {
            type: 'object',
            properties: {
              name: { type: 'string' },
              ports: { type: 'array', items: { type: 'integer' } },
              codes: { type: 'array', items: { type: 'integer' } },
              tags: { type: 'array', items: { type: 'integer' } },
            },
          },
        },
      },
    };
    const previous = {
      items: [{ name: 'a', ports: [null, 80], codes: [null, 1], tags: [null, 5] }],
    };
    const value = {
      items: [
        { name: 'a-renamed', ports: [null, 99], codes: [null, 2], tags: [null, 5] },
        { name: 'b', ports: [null, 80], codes: [null, 1], tags: [null, 5] },
      ],
    };
    const snapshot = structuredClone(value);

    expect(sanitizeNumericArrayItems(value, schema, previous)).toEqual({
      items: [
        { name: 'a-renamed', ports: [99], codes: [2], tags: [null, 5] },
        { name: 'b', ports: [80], codes: [1], tags: [5] },
      ],
    });
    expect(value).toEqual(snapshot);
  });

  it('does not let a same-phase clone steal the previous candidate from an edited row', () => {
    const schema = {
      type: 'object',
      properties: {
        items: {
          type: 'array',
          items: {
            type: 'object',
            properties: {
              name: { type: 'string' },
              ports: { type: 'array', items: { type: 'integer' } },
              codes: { type: 'array', items: { type: 'integer' } },
              tags: { type: 'array', items: { type: 'integer' } },
            },
          },
        },
      },
    };
    const previous = {
      items: [
        { name: 'a', ports: [null, 80], codes: [null, 1], tags: [null, 5] },
        { name: 'z', ports: [null, 70], codes: [null, 7], tags: [null, 7] },
      ],
    };
    const value = {
      items: [
        { name: 'a-renamed', ports: [null, 99], codes: [null, 2], tags: [null, 5] },
        { name: 'b', ports: [null, 80], codes: [null, 1], tags: [null, 5] },
      ],
    };
    const snapshot = structuredClone(value);

    expect(sanitizeNumericArrayItems(value, schema, previous)).toEqual({
      items: [
        { name: 'a-renamed', ports: [99], codes: [2], tags: [null, 5] },
        { name: 'b', ports: [80], codes: [1], tags: [5] },
      ],
    });
    expect(value).toEqual(snapshot);
  });

  it('keeps a within-length edited row aligned when a beyond-length row is an exact duplicate with changed name', () => {
    const schema = {
      type: 'object',
      properties: {
        items: {
          type: 'array',
          items: {
            type: 'object',
            properties: {
              name: { type: 'string' },
              ports: { type: 'array', items: { type: 'integer' } },
              codes: { type: 'array', items: { type: 'integer' } },
            },
          },
        },
      },
    };
    const previous = {
      items: [{ name: 'a', ports: [null, 80], codes: [null, 1] }],
    };
    const value = {
      items: [
        { name: 'a-renamed', ports: [null, 99], codes: [null, 1] },
        { name: 'a', ports: [null, 80], codes: [null, 1] },
      ],
    };
    const snapshot = structuredClone(value);

    expect(sanitizeNumericArrayItems(value, schema, previous)).toEqual({
      items: [
        { name: 'a-renamed', ports: [99], codes: [null, 1] },
        { name: 'a', ports: [null, 80], codes: [null, 1] },
      ],
    });
    expect(value).toEqual(snapshot);
  });

  it('preserves untouched numeric arrays when swapped edited rows share a numeric value', () => {
    const schema = {
      type: 'object',
      properties: {
        items: {
          type: 'array',
          items: {
            type: 'object',
            properties: {
              name: { type: 'string' },
              A: { type: 'array', items: { type: 'integer' } },
              B: { type: 'array', items: { type: 'integer' } },
              C: { type: 'array', items: { type: 'integer' } },
            },
          },
        },
      },
    };
    const previous = {
      items: [
        { name: 'a', A: [null, 1], B: [null, 10], C: [null, 100] },
        { name: 'b', A: [null, 1], B: [null, 20], C: [null, 200] },
      ],
    };
    const value = {
      items: [
        { name: 'b-renamed', A: [null, 1], B: [null, 20], C: [null, 999] },
        { name: 'a-renamed', A: [null, 1], B: [null, 10], C: [null, 888] },
      ],
    };
    const snapshot = structuredClone(value);

    expect(sanitizeNumericArrayItems(value, schema, previous)).toEqual({
      items: [
        { name: 'b-renamed', A: [null, 1], B: [null, 20], C: [999] },
        { name: 'a-renamed', A: [null, 1], B: [null, 10], C: [888] },
      ],
    });
    expect(value).toEqual(snapshot);
  });

  it('preserves shifted ports-only rows when previous rows share stripped projection', () => {
    const schema = {
      type: 'object',
      properties: {
        items: {
          type: 'array',
          items: {
            type: 'object',
            properties: {
              ports: { type: 'array', items: { type: 'integer' } },
            },
          },
        },
      },
    };
    const previous = { items: [{ ports: [null, 80] }, { ports: [null, 90] }] };
    const value = {
      items: [{ ports: [''] }, { ports: [null, 80] }, { ports: [null, 90] }],
    };
    const snapshot = structuredClone(value);

    expect(sanitizeNumericArrayItems(value, schema, previous)).toEqual({
      items: [{ ports: [] }, { ports: [null, 80] }, { ports: [null, 90] }],
    });
    expect(value).toEqual(snapshot);
  });

  it('sanitizes an item whose name and numeric array both changed', () => {
    const schema = {
      type: 'object',
      properties: {
        items: {
          type: 'array',
          items: {
            type: 'object',
            properties: {
              name: { type: 'string' },
              ports: { type: 'array', items: { type: 'integer' } },
            },
          },
        },
      },
    };
    const previous = { items: [{ name: 'first', ports: [null, 80] }] };
    const value = { items: [{ name: 'renamed', ports: [null, 95] }] };
    const snapshot = structuredClone(value);

    expect(sanitizeNumericArrayItems(value, schema, previous)).toEqual({
      items: [{ name: 'renamed', ports: [95] }],
    });
    expect(value).toEqual(snapshot);
  });

  it('sanitizes a cleared item when duplicate previous items share the same array value', () => {
    const schema = {
      type: 'object',
      properties: {
        items: {
          type: 'array',
          items: {
            type: 'object',
            properties: {
              name: { type: 'string' },
              ports: { type: 'array', items: { type: 'integer' } },
            },
          },
        },
      },
    };
    const previous = {
      items: [
        { name: 'x', ports: [null, 80] },
        { name: 'x', ports: [null, 80] },
      ],
    };
    const value = { items: [{ name: 'x', ports: [''] }] };
    const snapshot = structuredClone(value);

    expect(sanitizeNumericArrayItems(value, schema, previous)).toEqual({
      items: [{ name: 'x', ports: [] }],
    });
    expect(value).toEqual(snapshot);
  });

  it('isolates previous numeric arrays by schema path', () => {
    const schema = {
      type: 'object',
      properties: {
        ports: { type: 'array', items: { type: 'integer' } },
        extra: { type: 'array', items: { type: 'integer' } },
      },
    };
    const previous = { ports: [null, 80] };
    const value = { ports: [null, 80], extra: [null, 80] };
    const snapshot = structuredClone(value);

    expect(sanitizeNumericArrayItems(value, schema, previous)).toEqual({
      ports: [null, 80],
      extra: [80],
    });
    expect(value).toEqual(snapshot);
  });

  it('sanitizes a changed item whose array equals another previous item array at the same path', () => {
    const schema = {
      type: 'object',
      properties: {
        items: {
          type: 'array',
          items: {
            type: 'object',
            properties: {
              name: { type: 'string' },
              ports: { type: 'array', items: { type: 'integer' } },
            },
          },
        },
      },
    };
    const previous = {
      items: [
        { name: 'a', ports: [null, 80] },
        { name: 'b', ports: [null, 90] },
      ],
    };
    const value = {
      items: [
        { name: 'a', ports: [null, 80] },
        { name: 'b', ports: [null, 80] },
      ],
    };
    const snapshot = structuredClone(value);

    expect(sanitizeNumericArrayItems(value, schema, previous)).toEqual({
      items: [
        { name: 'a', ports: [null, 80] },
        { name: 'b', ports: [80] },
      ],
    });
    expect(value).toEqual(snapshot);
  });

  it('sanitizes the changed first item and preserves the untouched second item', () => {
    const schema = {
      type: 'object',
      properties: {
        items: {
          type: 'array',
          items: {
            type: 'object',
            properties: {
              name: { type: 'string' },
              ports: { type: 'array', items: { type: 'integer' } },
            },
          },
        },
      },
    };
    const previous = {
      items: [
        { name: 'a', ports: [null, 80] },
        { name: 'b', ports: [null, 90] },
      ],
    };
    const value = {
      items: [
        { name: 'a', ports: [null, 90] },
        { name: 'b', ports: [null, 90] },
      ],
    };
    const snapshot = structuredClone(value);

    expect(sanitizeNumericArrayItems(value, schema, previous)).toEqual({
      items: [
        { name: 'a', ports: [90] },
        { name: 'b', ports: [null, 90] },
      ],
    });
    expect(value).toEqual(snapshot);
  });

  it('sanitizes the changed second item and preserves the untouched first item', () => {
    const schema = {
      type: 'object',
      properties: {
        items: {
          type: 'array',
          items: {
            type: 'object',
            properties: {
              name: { type: 'string' },
              ports: { type: 'array', items: { type: 'integer' } },
            },
          },
        },
      },
    };
    const previous = {
      items: [
        { name: 'a', ports: [null, 80] },
        { name: 'b', ports: [null, 90] },
      ],
    };
    const value = {
      items: [
        { name: 'a', ports: [null, 80] },
        { name: 'b', ports: [null, 80] },
      ],
    };
    const snapshot = structuredClone(value);

    expect(sanitizeNumericArrayItems(value, schema, previous)).toEqual({
      items: [
        { name: 'a', ports: [null, 80] },
        { name: 'b', ports: [80] },
      ],
    });
    expect(value).toEqual(snapshot);
  });

  it('preserves untouched rows when an edited row exact-matches another row', () => {
    const schema = {
      type: 'object',
      properties: {
        items: {
          type: 'array',
          items: {
            type: 'object',
            properties: {
              name: { type: 'string' },
              ports: { type: 'array', items: { type: 'integer' } },
            },
          },
        },
      },
    };
    const previous = {
      items: [
        { name: 'a', ports: [null, 80] },
        { name: 'a', ports: [null, 90] },
      ],
    };
    const value = {
      items: [
        { name: 'a', ports: [null, 90] },
        { name: 'a', ports: [null, 90] },
      ],
    };
    const snapshot = structuredClone(value);

    expect(sanitizeNumericArrayItems(value, schema, previous)).toEqual({
      items: [
        { name: 'a', ports: [null, 90] },
        { name: 'a', ports: [null, 90] },
      ],
    });
    expect(value).toEqual(snapshot);
  });

  it('still sanitizes an edited row when its exact match is unambiguous', () => {
    const schema = {
      type: 'object',
      properties: {
        items: {
          type: 'array',
          items: {
            type: 'object',
            properties: {
              name: { type: 'string' },
              ports: { type: 'array', items: { type: 'integer' } },
            },
          },
        },
      },
    };
    const previous = {
      items: [
        { name: 'a', ports: [null, 80] },
        { name: 'a', ports: [null, 90] },
      ],
    };
    const value = {
      items: [
        { name: 'a', ports: [null, 70] },
        { name: 'a', ports: [null, 90] },
      ],
    };
    const snapshot = structuredClone(value);

    expect(sanitizeNumericArrayItems(value, schema, previous)).toEqual({
      items: [
        { name: 'a', ports: [70] },
        { name: 'a', ports: [null, 90] },
      ],
    });
    expect(value).toEqual(snapshot);
  });

  it('preserves untouched arrays on an existing row whose name and another array changed', () => {
    const schema = {
      type: 'object',
      properties: {
        items: {
          type: 'array',
          items: {
            type: 'object',
            properties: {
              name: { type: 'string' },
              ports: { type: 'array', items: { type: 'integer' } },
              codes: { type: 'array', items: { type: 'integer' } },
            },
          },
        },
      },
    };
    const previous = {
      items: [{ name: 'old', ports: [null, 80], codes: [1] }],
    };
    const value = {
      items: [{ name: 'new', ports: [null, 80], codes: [''] }],
    };
    const snapshot = structuredClone(value);

    expect(sanitizeNumericArrayItems(value, schema, previous)).toEqual({
      items: [{ name: 'new', ports: [null, 80], codes: [] }],
    });
    expect(value).toEqual(snapshot);
  });

  it('preserves untouched arrays while sanitizing a cleared array when previous rows are ambiguous', () => {
    const schema = {
      type: 'object',
      properties: {
        items: {
          type: 'array',
          items: {
            type: 'object',
            properties: {
              name: { type: 'string' },
              ports: { type: 'array', items: { type: 'integer' } },
              codes: { type: 'array', items: { type: 'integer' } },
            },
          },
        },
      },
    };
    const previous = {
      items: [
        { name: 'x', ports: [null, 1], codes: [1] },
        { name: 'x', ports: [null, 2], codes: [2] },
      ],
    };
    const value = {
      items: [{ name: 'x', ports: [null, 2], codes: [''] }],
    };
    const snapshot = structuredClone(value);

    expect(sanitizeNumericArrayItems(value, schema, previous)).toEqual({
      items: [{ name: 'x', ports: [null, 2], codes: [] }],
    });
    expect(value).toEqual(snapshot);
  });

  it('sanitizes newly cleared slots after an earlier clear was propagated', () => {
    const schema = {
      type: 'object',
      properties: {
        items: {
          type: 'array',
          items: {
            type: 'object',
            properties: {
              ports: { type: 'array', items: { type: 'integer' } },
            },
          },
        },
      },
    };
    const previous = { items: [{ ports: [] }, { ports: [90] }] };
    const value = { items: [{ ports: [''] }, { ports: [''] }] };
    const snapshot = structuredClone(value);

    expect(sanitizeNumericArrayItems(value, schema, previous)).toEqual({
      items: [{ ports: [] }, { ports: [] }],
    });
    expect(value).toEqual(snapshot);
  });

  it('sanitizes a new item repeating an existing previous array value at the same path', () => {
    const schema = {
      type: 'object',
      properties: {
        items: {
          type: 'array',
          items: {
            type: 'object',
            properties: {
              name: { type: 'string' },
              ports: { type: 'array', items: { type: 'integer' } },
            },
          },
        },
      },
    };
    const previous = { items: [{ name: 'first', ports: [null, 80] }] };
    const value = {
      items: [
        { name: 'first', ports: [null, 80] },
        { name: 'second', ports: [null, 80] },
      ],
    };
    const snapshot = structuredClone(value);

    expect(sanitizeNumericArrayItems(value, schema, previous)).toEqual({
      items: [
        { name: 'first', ports: [null, 80] },
        { name: 'second', ports: [80] },
      ],
    });
    expect(value).toEqual(snapshot);
  });

  it('preserves a matched untouched array when a surviving row is renamed to a removed row', () => {
    const schema = {
      type: 'object',
      properties: {
        items: {
          type: 'array',
          items: {
            type: 'object',
            properties: {
              name: { type: 'string' },
              ports: { type: 'array', items: { type: 'integer' } },
              codes: { type: 'array', items: { type: 'integer' } },
            },
          },
        },
      },
    };
    const previous = {
      items: [
        { name: 'old', ports: [null, 80], codes: [null, 1] },
        { name: 'removed', ports: [null, 90], codes: [null, 2] },
      ],
    };
    const value = {
      items: [{ name: 'removed', ports: [null, 80], codes: [''] }],
    };
    const snapshot = structuredClone(value);

    expect(sanitizeNumericArrayItems(value, schema, previous)).toEqual({
      items: [{ name: 'removed', ports: [null, 80], codes: [] }],
    });
    expect(value).toEqual(snapshot);
  });

  it('keeps tied previous candidates for a renamed row instead of assigning the same-index row', () => {
    const schema = {
      type: 'object',
      properties: {
        items: {
          type: 'array',
          items: {
            type: 'object',
            properties: {
              name: { type: 'string' },
              ports: { type: 'array', items: { type: 'integer' } },
              codes: { type: 'array', items: { type: 'integer' } },
            },
          },
        },
      },
    };
    const previous = {
      items: [
        { name: 't', ports: [null, 1], codes: [10] },
        { name: 'u', ports: [20], codes: [null, 1] },
      ],
    };
    const value = {
      items: [{ name: 'renamed', ports: [null, 1], codes: [null, 1] }],
    };
    const snapshot = structuredClone(value);

    expect(sanitizeNumericArrayItems(value, schema, previous)).toEqual({
      items: [{ name: 'renamed', ports: [null, 1], codes: [null, 1] }],
    });
    expect(value).toEqual(snapshot);
  });

  it('does not let scored fallback reassign tied candidates to a new row', () => {
    const schema = {
      type: 'object',
      properties: {
        items: {
          type: 'array',
          items: {
            type: 'object',
            properties: {
              name: { type: 'string' },
              ports: { type: 'array', items: { type: 'integer' } },
              codes: { type: 'array', items: { type: 'integer' } },
            },
          },
        },
      },
    };
    const previous = {
      items: [
        { name: 't', ports: [null, 1], codes: [10] },
        { name: 'u', ports: [null, 20], codes: [null, 1] },
      ],
    };
    const value = {
      items: [
        { name: 'renamed', ports: [null, 1], codes: [null, 1] },
        { name: 'other', ports: [99], codes: [88] },
        { name: 'new', ports: [null, 20], codes: [99] },
      ],
    };
    const snapshot = structuredClone(value);

    expect(sanitizeNumericArrayItems(value, schema, previous)).toEqual({
      items: [
        { name: 'renamed', ports: [null, 1], codes: [null, 1] },
        { name: 'other', ports: [99], codes: [88] },
        { name: 'new', ports: [20], codes: [99] },
      ],
    });
    expect(value).toEqual(snapshot);
  });

  it('lets a later in-range row claim its same-index candidate without stealing it from a tied row', () => {
    const schema = {
      type: 'object',
      properties: {
        items: {
          type: 'array',
          items: {
            type: 'object',
            properties: {
              name: { type: 'string' },
              ports: { type: 'array', items: { type: 'integer' } },
              codes: { type: 'array', items: { type: 'integer' } },
            },
          },
        },
      },
    };
    const previous = {
      items: [
        { name: 't', ports: [null, 1], codes: [10] },
        { name: 'u', ports: [20], codes: [null, 1] },
      ],
    };
    const value = {
      items: [
        { name: 'renamed', ports: [null, 1], codes: [null, 1] },
        { name: 'u2', ports: [20], codes: [99] },
      ],
    };
    const snapshot = structuredClone(value);

    expect(sanitizeNumericArrayItems(value, schema, previous)).toEqual({
      items: [
        { name: 'renamed', ports: [null, 1], codes: [null, 1] },
        { name: 'u2', ports: [20], codes: [99] },
      ],
    });
    expect(value).toEqual(snapshot);
  });

  it('selects the matching oneOf branch for the current object', () => {
    const schema = {
      type: 'object',
      oneOf: [
        {
          properties: {
            mode: { const: 'numeric' },
            values: { type: 'array', items: { type: 'integer' } },
          },
        },
        {
          properties: {
            mode: { const: 'text' },
            values: { type: 'array', items: { type: 'string' } },
          },
        },
      ],
    };
    const numericValue = { mode: 'numeric', values: ['', 1] };
    const textValue = { mode: 'text', values: ['', 'a'] };

    expect(sanitizeNumericArrayItems(numericValue, schema)).toEqual({
      mode: 'numeric',
      values: [1],
    });
    expect(sanitizeNumericArrayItems(textValue, schema)).toEqual({
      mode: 'text',
      values: ['', 'a'],
    });
  });

  it('selects the matching anyOf branch using an enum discriminator', () => {
    const schema = {
      type: 'object',
      anyOf: [
        {
          properties: {
            mode: { enum: ['numeric'] },
            values: { type: 'array', items: { type: 'number' } },
          },
        },
        {
          properties: {
            mode: { enum: ['text'] },
            values: { type: 'array', items: { type: 'string' } },
          },
        },
      ],
    };
    const numericValue = { mode: 'numeric', values: ['', 1.5] };
    const textValue = { mode: 'text', values: ['', 'a'] };

    expect(sanitizeNumericArrayItems(numericValue, schema)).toEqual({
      mode: 'numeric',
      values: [1.5],
    });
    expect(sanitizeNumericArrayItems(textValue, schema)).toEqual({
      mode: 'text',
      values: ['', 'a'],
    });
  });

  it('leaves arrays untouched when union branches are ambiguous or unmatched', () => {
    const ambiguousSchema = {
      type: 'object',
      oneOf: [
        { properties: { values: { type: 'array', items: { type: 'integer' } } } },
        { properties: { values: { type: 'array', items: { type: 'string' } } } },
      ],
    };
    const unmatchedSchema = {
      type: 'object',
      oneOf: [
        {
          properties: {
            mode: { const: 'numeric' },
            values: { type: 'array', items: { type: 'integer' } },
          },
        },
        {
          properties: {
            mode: { const: 'text' },
            values: { type: 'array', items: { type: 'string' } },
          },
        },
      ],
    };
    const ambiguousValue = { values: ['', 1] };
    const unmatchedValue = { mode: 'other', values: ['', 1] };
    const ambiguousSnapshot = structuredClone(ambiguousValue);
    const unmatchedSnapshot = structuredClone(unmatchedValue);

    expect(sanitizeNumericArrayItems(ambiguousValue, ambiguousSchema)).toEqual({ values: ['', 1] });
    expect(ambiguousValue).toEqual(ambiguousSnapshot);
    expect(sanitizeNumericArrayItems(unmatchedValue, unmatchedSchema)).toEqual({
      mode: 'other',
      values: ['', 1],
    });
    expect(unmatchedValue).toEqual(unmatchedSnapshot);
  });
});
