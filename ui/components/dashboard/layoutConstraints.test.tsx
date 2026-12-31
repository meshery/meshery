import { describe, expect, it } from 'vitest';
import { DEFAULT_LAYOUT, LOCAL_PROVIDER_LAYOUT, OVERVIEW_LAYOUT } from './defaultLayout';
import { applyMinSizeConstraints } from './layoutConstraints';

const cols = { lg: 12, md: 10 };

describe('applyMinSizeConstraints', () => {
  it('returns an empty object when given empty layouts', () => {
    expect(applyMinSizeConstraints({}, {}, cols)).toEqual({});
    expect(applyMinSizeConstraints(undefined as never, {}, cols)).toEqual({});
  });

  it('clamps item w/h to be at least the default item size when smaller', () => {
    const layouts = {
      lg: [{ i: 'OVERVIEW', x: 0, y: 0, w: 1, h: 1 }],
    };
    const defaults = {
      lg: [{ i: 'OVERVIEW', x: 0, y: 0, w: 4, h: 2 }],
    };

    const result = applyMinSizeConstraints(layouts, defaults, cols);
    expect(result.lg[0].w).toBe(4);
    expect(result.lg[0].h).toBe(2);
    expect(result.lg[0].minW).toBe(4);
    expect(result.lg[0].minH).toBe(2);
  });

  it('respects existing larger sizes', () => {
    const layouts = {
      lg: [{ i: 'OVERVIEW', x: 0, y: 0, w: 8, h: 5 }],
    };
    const defaults = {
      lg: [{ i: 'OVERVIEW', x: 0, y: 0, w: 4, h: 2 }],
    };

    const result = applyMinSizeConstraints(layouts, defaults, cols);
    expect(result.lg[0].w).toBe(8);
    expect(result.lg[0].h).toBe(5);
  });

  it('caps minW at the breakpoint column count', () => {
    const layouts = {
      lg: [{ i: 'WIDE', x: 0, y: 0, w: 1, h: 1 }],
    };
    const defaults = {
      lg: [{ i: 'WIDE', x: 0, y: 0, w: 50, h: 2 }],
    };

    const result = applyMinSizeConstraints(layouts, defaults, cols);
    expect(result.lg[0].minW).toBe(12);
    expect(result.lg[0].w).toBe(12);
  });

  it('keeps dashboard widgets inside the breakpoint columns', () => {
    const layouts = {
      lg: [{ i: 'WIDGET', x: 20, y: -2, w: 50, h: 1 }],
    };

    const result = applyMinSizeConstraints(layouts, {}, cols);

    expect(result.lg[0]).toMatchObject({ x: 0, y: 0, w: 12, h: 1 });
  });

  it('clamps an oversized default widget before using it as a minimum', () => {
    const layouts = {
      lg: [{ i: 'OVERVIEW', x: 0, y: 0, w: 1, h: 1 }],
    };
    const defaults = {
      lg: [{ i: 'OVERVIEW', x: 0, y: 0, w: 50, h: 2 }],
    };

    const result = applyMinSizeConstraints(layouts, defaults, cols);

    expect(result.lg[0]).toMatchObject({ x: 0, y: 0, w: 12, minW: 12, h: 2 });
  });

  it('falls back to widget sizing when no default item matches', () => {
    const layouts = {
      lg: [{ i: 'NEW_WIDGET', x: 0, y: 0, w: 1, h: 1 }],
    };
    const widgetSizing = {
      NEW_WIDGET: { w: 3, h: 2 },
    };

    const result = applyMinSizeConstraints(layouts, {}, cols, widgetSizing);
    expect(result.lg[0].minW).toBe(3);
    expect(result.lg[0].minH).toBe(2);
  });

  it('defaults to 1x1 minimum when no defaults or sizing are provided', () => {
    const layouts = {
      lg: [{ i: 'UNKNOWN', x: 0, y: 0, w: 0, h: 0 }],
    };
    const result = applyMinSizeConstraints(layouts, {}, cols);
    expect(result.lg[0].minW).toBe(1);
    expect(result.lg[0].minH).toBe(1);
    expect(result.lg[0].w).toBe(1);
    expect(result.lg[0].h).toBe(1);
  });

  it('defaults breakpoint cols to 12 when not present in the cols config', () => {
    const layouts = {
      xl: [{ i: 'WIDE', x: 0, y: 0, w: 1, h: 1 }],
    };
    const defaults = {
      xl: [{ i: 'WIDE', x: 0, y: 0, w: 100, h: 1 }],
    };

    const result = applyMinSizeConstraints(layouts, defaults, cols);
    expect(result.xl[0].minW).toBe(12);
  });

  it('keeps every default layout within the column limit', () => {
    const allCols = { lg: 12, md: 10, sm: 6, xs: 4, xxs: 2 };

    for (const layouts of [DEFAULT_LAYOUT, LOCAL_PROVIDER_LAYOUT, OVERVIEW_LAYOUT]) {
      const result = applyMinSizeConstraints(layouts, layouts, allCols);
      for (const [bp, items] of Object.entries(result)) {
        for (const item of items) {
          expect(item.x + item.w, `${bp} ${item.i}`).toBeLessThanOrEqual(allCols[bp]);
        }
      }
    }
  });

  it('closes vertical gaps without reordering widgets', () => {
    const layouts = {
      lg: [
        { i: 'FIRST', x: 0, y: 4, w: 3, h: 2 },
        { i: 'SECOND', x: 0, y: 40, w: 3, h: 2 },
      ],
    };

    const result = applyMinSizeConstraints(layouts, {}, cols);
    expect(result.lg.map(({ i, y }) => [i, y])).toEqual([
      ['FIRST', 0],
      ['SECOND', 2],
    ]);
  });

  it('preserves additional layout item properties', () => {
    const layouts = {
      lg: [{ i: 'OVERVIEW', x: 4, y: 3, w: 6, h: 4, moved: true, static: true }],
    };
    const result = applyMinSizeConstraints(layouts, {}, cols);
    expect(result.lg[0]).toMatchObject({
      i: 'OVERVIEW',
      x: 4,
      y: 3,
      moved: false, // the grid resets this drag flag when it closes gaps
      static: true,
    });
  });
});
