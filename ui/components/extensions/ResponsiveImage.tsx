import React, { useState } from 'react';
import { styled } from '@sistent/sistent';

type ResponsiveImageProps = {
  src: string;
  alt?: string;
  testId?: string;
  fallbackSrc?: string;
};

const StyledResponsiveImage = styled('img')({
  height: 'auto',
  width: 'auto',
  maxWidth: '140px',
  maxHeight: '85px',
  flexShrink: 0,
});

export const ResponsiveImage = ({ src, alt, testId, fallbackSrc }: ResponsiveImageProps) => {
  const [failedSrc, setFailedSrc] = useState<string | null>(null);
  const resolvedSrc = failedSrc === src && fallbackSrc ? fallbackSrc : src;

  return (
    <StyledResponsiveImage
      data-testid={testId}
      src={resolvedSrc}
      alt={alt || ''}
      onError={() => {
        if (fallbackSrc && resolvedSrc !== fallbackSrc) {
          setFailedSrc(src);
        }
      }}
    />
  );
};
