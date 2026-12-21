import type { ChartSeries } from './types';

// undefined denotes an unsupported calculation. NaN denotes no numeric sample.
export function reduceStat(points: ChartSeries['points'], calc: string): number | undefined {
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
    default:
      return undefined;
  }
}
