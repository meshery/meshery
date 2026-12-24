import { describe, expect, it } from 'vitest';
import { removeDuplicatesAndSortByAlphabet } from '../hooks/useMeshModelComponents';

const def = (kind: string, version: string) => ({ component: { kind, version } });

describe('removeDuplicatesAndSortByAlphabet apiVersion selection', () => {
  it('picks the most recent apiVersion within one API group', () => {
    const result = removeDuplicatesAndSortByAlphabet([
      def('VirtualService', 'networking.istio.io/v1alpha3'),
      def('VirtualService', 'networking.istio.io/v1'),
    ]);

    expect(result.map((c) => c.apiVersion)).toEqual([
      'networking.istio.io/v1',
      'networking.istio.io/v1',
    ]);
  });

  it('never assigns one API group the apiVersion of another group defining the same kind', () => {
    const result = removeDuplicatesAndSortByAlphabet([
      def('Event', 'v1'),
      def('Event', 'events.k8s.io/v1'),
      def('Ingress', 'extensions/v1beta1'),
      def('Ingress', 'networking.k8s.io/v1'),
    ]);

    expect(result.map((c) => [c.component.version, c.apiVersion])).toEqual([
      ['v1', 'v1'],
      ['events.k8s.io/v1', 'events.k8s.io/v1'],
      ['extensions/v1beta1', 'extensions/v1beta1'],
      ['networking.k8s.io/v1', 'networking.k8s.io/v1'],
    ]);
  });
});
