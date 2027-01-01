export type ConnectionMetadataMap =
  | Record<string, { icon?: string } | undefined>
  | null
  | undefined;

export function getFallbackImageBasedOnKind(kind) {
  const fallbackComponent = {
    meshery: 'static/img/meshery-logo/meshery-logo.png',
    kubernetes: 'static/img/integrations/kubernetes.svg',
    github: 'static/img/extensions/github.svg',
  };
  return fallbackComponent[kind];
}

/**
 * Resolves a connection chip icon URL in priority order: per-connection
 * `kindLogo`, the connection-definition icon stored in `connectionMetadataState`,
 * then the static per-kind fallback.
 */
export function getConnectionIconSrc(
  kind?: string,
  connectionMetadataState?: ConnectionMetadataMap,
  kindLogo?: string,
): string | undefined {
  const resolvedKind = kind?.trim();
  return (
    normalizeStaticImagePath(kindLogo) ||
    normalizeStaticImagePath(resolvedKind ? connectionMetadataState?.[resolvedKind]?.icon : '') ||
    normalizeStaticImagePath(resolvedKind ? getFallbackImageBasedOnKind(resolvedKind) : '') ||
    undefined
  );
}

export function normalizeStaticImagePath(path) {
  if (!path) {
    return '';
  }

  const trimmed = path.trim();
  if (!trimmed || ['empty', 'none', 'null', 'undefined'].includes(trimmed.toLowerCase())) {
    return '';
  }

  // Inline SVG markup (e.g. a connection/component definition's styles.svgColor)
  // is encoded as a data URI so it can be used directly as an <img> src.
  if (trimmed.startsWith('<svg') || trimmed.startsWith('<?xml')) {
    return `data:image/svg+xml;charset=utf-8,${encodeURIComponent(trimmed)}`;
  }

  if (trimmed.startsWith('http') || trimmed.startsWith('data:') || trimmed.startsWith('blob:')) {
    return trimmed;
  }

  const normalized = trimmed.replace(/^\/+/, '');

  // Model component icon SVGs are generated under ui/public at runtime and are served by Meshery Server
  // through the same ui/public-prefixed path.
  if (normalized.startsWith('ui/public/static/img/meshmodels/')) {
    return `/${normalized}`;
  }

  return `/${normalized.replace(/^ui\/public\//, '')}`;
}
