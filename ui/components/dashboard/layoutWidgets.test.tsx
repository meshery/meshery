import { describe, expect, it } from 'vitest';
import { addWidgetToLayouts, removeWidgetFromLayout } from './layoutWidgets';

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

describe('addWidgetToLayouts', () => {
  it('adds the widget to every breakpoint', () => {
    const layouts = { lg: [item('OVERVIEW')], md: [item('OVERVIEW')] };

    const result = addWidgetToLayouts(layouts, item('LATEST_BLOGS'));

    expect(result.lg.map((w) => w.i)).toEqual(['OVERVIEW', 'LATEST_BLOGS']);
    expect(result.md.map((w) => w.i)).toEqual(['OVERVIEW', 'LATEST_BLOGS']);
  });

  it('does not add a second copy to a breakpoint that still has the widget', () => {
    const layouts = {
      lg: [item('OVERVIEW'), item('LATEST_BLOGS')],
      md: [item('OVERVIEW'), item('LATEST_BLOGS')],
    };

    const removed = removeWidgetFromLayout(layouts, 'lg', 'OVERVIEW');
    const result = addWidgetToLayouts(removed, item('OVERVIEW'));

    expect(result.lg.map((w) => w.i)).toEqual(['LATEST_BLOGS', 'OVERVIEW']);
    expect(result.md.map((w) => w.i)).toEqual(['OVERVIEW', 'LATEST_BLOGS']);
  });

  it('leaves the layouts it was given unchanged', () => {
    const layouts = { lg: [item('OVERVIEW')] };

    const result = addWidgetToLayouts(layouts, item('LATEST_BLOGS'));

    expect(result).not.toBe(layouts);
    expect(layouts.lg.map((w) => w.i)).toEqual(['OVERVIEW']);
  });

  it('gives each breakpoint its own copy of the widget', () => {
    const layouts = { lg: [item('OVERVIEW')], md: [item('OVERVIEW')] };
    const widget = item('LATEST_BLOGS');

    const result = addWidgetToLayouts(layouts, widget);

    expect(result.lg[1]).toEqual(widget);
    expect(result.lg[1]).not.toBe(widget);
    expect(result.lg[1]).not.toBe(result.md[1]);
  });

  it('does not create a breakpoint the layouts do not have', () => {
    const layouts = { lg: [item('OVERVIEW')], sm: [item('OVERVIEW')] };

    const result = addWidgetToLayouts(layouts, item('LATEST_BLOGS'));

    expect(Object.keys(result)).toEqual(['lg', 'sm']);
    expect(result.lg.map((w) => w.i)).toEqual(['OVERVIEW', 'LATEST_BLOGS']);
    expect(result.sm.map((w) => w.i)).toEqual(['OVERVIEW', 'LATEST_BLOGS']);
  });
});
