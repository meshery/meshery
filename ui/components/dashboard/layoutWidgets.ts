interface LayoutItem {
  i: string;
}

type Layouts<T extends LayoutItem> = Record<string, T[]>;

// Returns a new object. The layouts held in state can be the saved layout from the
// store (frozen) or a default layout constant, so they must not be changed in place.
export const removeWidgetFromLayout = <T extends LayoutItem>(
  layouts: Layouts<T>,
  breakpoint: string,
  key: string,
): Layouts<T> => ({
  ...layouts,
  [breakpoint]: (layouts[breakpoint] || []).filter((item) => item.i !== key),
});

// Adds the widget to every breakpoint that doesn't already have it. A widget removed
// from one breakpoint is still on the others, and a second copy there would give two
// grid items the same key. Each breakpoint gets its own copy of the item.
// Only the breakpoints present in `layouts` are touched: the dashboard writes all five
// every time it saves, and one that is missing is not created here.
export const addWidgetToLayouts = <T extends LayoutItem>(
  layouts: Layouts<T>,
  widget: T,
): Layouts<T> =>
  Object.fromEntries(
    Object.entries(layouts).map(([breakpoint, items]) => [
      breakpoint,
      items.some((item) => item.i === widget.i) ? items : [...items, { ...widget }],
    ]),
  );

// Keeps the first entry of each widget per breakpoint. Layouts saved before #24615 was
// fixed can hold a re-added widget twice, which renders it twice and gives two grid
// items the same key.
export const dedupeLayoutWidgets = <T extends LayoutItem>(layouts: Layouts<T>): Layouts<T> =>
  Object.fromEntries(
    Object.entries(layouts).map(([breakpoint, items]) => [
      breakpoint,
      Array.isArray(items)
        ? items.filter((item, index) => items.findIndex((other) => other.i === item.i) === index)
        : items,
    ]),
  );
