import { useState } from 'react';
import { styled } from '@sistent/sistent';

const StyledResponsiveImage = styled('img')({
  height: 'auto',
  width: 'auto',
  maxWidth: '140px',
  maxHeight: '85px',
  flexShrink: 0,
});

// Shown when an extension supplies no icon, or its icon fails to load.
export const DEFAULT_EXTENSION_ICON = '/static/img/meshery-logo/meshery-logo.svg';

export type ResponsiveImageProps = {
  src: string;
  alt?: string;
  testId?: string;
};

export const ResponsiveImage = ({ src, alt, testId }: ResponsiveImageProps) => {
  // Remember which source failed rather than a boolean, so a new `src` gets a
  // fresh attempt without an effect to reset the flag.
  const [failedSrc, setFailedSrc] = useState<string | null>(null);
  const resolvedSrc = failedSrc === src ? DEFAULT_EXTENSION_ICON : src;

  return (
    <StyledResponsiveImage
      data-testid={testId}
      src={resolvedSrc}
      alt={alt || ''}
      onError={() => {
        // If the default icon itself fails, do nothing, so onError cannot loop.
        if (resolvedSrc !== DEFAULT_EXTENSION_ICON) {
          setFailedSrc(src);
        }
      }}
    />
  );
};
