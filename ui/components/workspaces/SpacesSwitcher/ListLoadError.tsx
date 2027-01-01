import React from 'react';
import { Box, Button, Typography } from '@sistent/sistent';

type ListLoadErrorProps = {
  message: string;
  onRetry: () => void;
};

/**
 * Inline error for a designs or views list whose request failed, so that a
 * failure is not mistaken for an empty list.
 */
const ListLoadError = ({ message, onRetry }: ListLoadErrorProps) => (
  <Box
    role="alert"
    sx={{
      display: 'flex',
      flexDirection: 'column',
      alignItems: 'center',
      gap: '0.5rem',
      padding: '1rem',
    }}
  >
    <Typography variant="body2">{message}</Typography>
    <Button variant="outlined" size="small" onClick={onRetry}>
      Retry
    </Button>
  </Box>
);

export default ListLoadError;
