import type { ChartSeries, PanelMeta } from './types';

type StatCalculation = 'min' | 'max' | 'last' | 'lastNotNull';

export function getStatCalculation(panel: PanelMeta): StatCalculation | 'unsupported' | undefined {
  if (panel.type !== 'stat') return;
  const options = panel.reduceOptions;
  if (options?.unsupported) return 'unsupported';
  if (!options?.calcs?.length) return;

  const [calc] = options.calcs;
  switch (calc) {
    case 'min':
    case 'max':
    case 'last':
    case 'lastNotNull':
      return calc;
    default:
      return 'unsupported';
  }
}

export function reduceStat(points: ChartSeries['points'], calc: StatCalculation): number {
  switch (calc) {
    case 'last':
      return points.at(-1)?.[1] ?? NaN;
    case 'lastNotNull':
      for (let i = points.length - 1; i >= 0; i--) {
        if (!Number.isNaN(points[i][1])) return points[i][1];
      }
      return NaN;
    case 'min':
    case 'max': {
      let result = NaN;
      for (const [, value] of points) {
        if (Number.isNaN(value)) continue;
        result = Number.isNaN(result) ? value : Math[calc](result, value);
      }
      return result;
    }
  }
}
