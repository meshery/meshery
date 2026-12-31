import React from 'react';
import {
  Alert,
  AlertTitle,
  Box,
  Link,
  List,
  ListItem,
  RenderMarkdown,
  Typography,
} from '@sistent/sistent';
import type { ConsoleErrorDescription } from 'lib/console/errors';

const Section = ({ heading, lines }: { heading: string; lines?: string[] }) => {
  if (!lines?.length) return null;
  return (
    <Box sx={{ mt: 1 }}>
      <Typography variant="body2" sx={{ fontWeight: 600 }}>
        {heading}
      </Typography>
      <List dense disablePadding sx={{ listStyleType: 'disc', pl: 2.5 }}>
        {lines.map((line, idx) => (
          <ListItem
            key={idx}
            disableGutters
            sx={{ display: 'list-item', py: 0, '& p': { margin: 0 } }}
          >
            {/* MeshKit text uses markdown, e.g. backticks around `pods/exec`. */}
            <RenderMarkdown content={line} />
          </ListItem>
        ))}
      </List>
    </Box>
  );
};

export interface ConsoleErrorAlertProps {
  error: ConsoleErrorDescription;
}

/**
 * Renders a failed console's MeshKit error: the short description, then the long
 * description, probable causes and suggested remediations when the server sent
 * them, and the code linked to its entry in the error code reference, where a
 * socket error that carried only its code finds the rest.
 */
const ConsoleErrorAlert = ({ error }: ConsoleErrorAlertProps) => {
  const hasDetail =
    Boolean(error.longDescription?.length) ||
    Boolean(error.probableCause?.length) ||
    Boolean(error.suggestedRemediation?.length);

  return (
    <Alert severity="error" variant="outlined" data-testid="console-error">
      <AlertTitle sx={{ mb: 0 }}>{error.message}</AlertTitle>
      {error.detail && <Typography variant="body2">{error.detail}</Typography>}

      {hasDetail && (
        <>
          <Section heading="Details" lines={error.longDescription} />
          <Section heading="Probable cause" lines={error.probableCause} />
          <Section heading="Suggested remediation" lines={error.suggestedRemediation} />
        </>
      )}

      {error.code && (
        <Typography variant="caption" sx={{ display: 'block', mt: 0.5, opacity: 0.8 }}>
          {error.referenceUrl ? (
            <Link href={error.referenceUrl} target="_blank" rel="noopener noreferrer">
              {error.code}
            </Link>
          ) : (
            error.code
          )}
        </Typography>
      )}
    </Alert>
  );
};

export default ConsoleErrorAlert;
