import { describe, expectTypeOf, it } from 'vitest';
import type { v1beta2 } from '@meshery/schemas';
import type {
  DownloadModalState,
  MesheryCatalogData,
  MesheryFilterData,
  MesheryPattern,
  MesheryPatternCardProps,
  MesheryPatternFile,
  MesheryPatternGridProps,
  PatternJsonSchema,
  PatternServiceProps,
  PatternSubmitPayload,
  PublishModalState,
  SelectedPatternState,
} from './patterns';

describe('shared pattern types', () => {
  it('reuses canonical @meshery/schemas types for pattern files and catalog data', () => {
    expectTypeOf<MesheryPatternFile>().toEqualTypeOf<v1beta2.Design>();
    expectTypeOf<MesheryCatalogData>().toEqualTypeOf<v1beta2.CatalogData>();
  });

  it('defines strict structures for patterns, filters, modals, and callbacks', () => {
    expectTypeOf<MesheryPattern['name']>().toEqualTypeOf<string>();
    expectTypeOf<MesheryFilterData['name']>().toEqualTypeOf<string>();
    expectTypeOf<SelectedPatternState>().toEqualTypeOf<{
      show: boolean;
      pattern: MesheryPattern | null;
    }>();
    expectTypeOf<DownloadModalState>().toEqualTypeOf<{
      open: boolean;
      content: MesheryPattern | null;
    }>();
    expectTypeOf<PublishModalState['open']>().toEqualTypeOf<boolean>();
    expectTypeOf<PatternSubmitPayload['type']>().toEqualTypeOf<string>();
    expectTypeOf<PatternServiceProps['type']>().toEqualTypeOf<'trait' | 'workload'>();
    expectTypeOf<PatternServiceProps['jsonSchema']>().toEqualTypeOf<
      PatternJsonSchema | null | undefined
    >();
    expectTypeOf<MesheryPatternGridProps['patterns']>().toEqualTypeOf<
      MesheryPattern[] | undefined
    >();
    expectTypeOf<MesheryPatternCardProps['pattern']>().toEqualTypeOf<MesheryPattern>();
  });
});
