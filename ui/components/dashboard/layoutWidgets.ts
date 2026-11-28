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
