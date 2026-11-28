import { describe, expect, it } from 'vitest';
import { removeWidgetFromLayout } from './layoutWidgets';

const item = (i: string) => ({ i, x: 0, y: 0, w: 1, h: 1 });

describe('removeWidgetFromLayout', () => {
  it('removes the widget from the given breakpoint only', () => {
    const layouts = {
      lg: [item('OVERVIEW'), item('LATEST_BLOGS')],
      md: [item('OVERVIEW'), item('LATEST_BLOGS')],
    };

    const result = removeWidgetFromLayout(layouts, 'lg', 'OVERVIEW');

    expect(result.lg.map((w) => w.i)).toEqual(['LATEST_BLOGS']);
    expect(result.md.map((w) => w.i)).toEqual(['OVERVIEW', 'LATEST_BLOGS']);
  });

  it('leaves the layouts it was given unchanged', () => {
    const layouts = { lg: [item('OVERVIEW'), item('LATEST_BLOGS')] };

    const result = removeWidgetFromLayout(layouts, 'lg', 'OVERVIEW');

    expect(result).not.toBe(layouts);
    expect(layouts.lg.map((w) => w.i)).toEqual(['OVERVIEW', 'LATEST_BLOGS']);
  });

  it('removes a widget from a frozen layout, as the saved layout from the store is', () => {
    const layouts = Object.freeze({ lg: Object.freeze([item('OVERVIEW'), item('LATEST_BLOGS')]) });

    const result = removeWidgetFromLayout(layouts as never, 'lg', 'OVERVIEW');

    expect(result.lg.map((w: { i: string }) => w.i)).toEqual(['LATEST_BLOGS']);
  });

  it('returns an empty list for a breakpoint the layouts do not have', () => {
    expect(removeWidgetFromLayout({ lg: [item('OVERVIEW')] }, 'md', 'OVERVIEW').md).toEqual([]);
  });
});
