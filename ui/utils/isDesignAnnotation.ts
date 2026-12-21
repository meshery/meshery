// Visual annotations belong to the design but do not participate in deployment or dry-run.
export function isDesignAnnotation(component: { metadata?: { isAnnotation?: boolean } }): boolean {
  return Boolean(component?.metadata?.isAnnotation);
}
