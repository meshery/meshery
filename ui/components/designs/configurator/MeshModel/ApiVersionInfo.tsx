import { Box, Button, InfoOutlinedIcon, Typography } from '@sistent/sistent';
import { useId, useMemo, useState } from 'react';
import { describeApiVersions } from '../../../../utils/versionSort';

interface Props {
  selected: string | null | undefined;
  versions: readonly string[];
  wildcard: boolean;
}

export default function ApiVersionInfo({ selected, versions, wildcard }: Props) {
  const id = useId();
  const [open, setOpen] = useState(false);
  const details = useMemo(
    () =>
      typeof selected === 'string' && selected.trim()
        ? describeApiVersions(selected, versions, wildcard)
        : null,
    [selected, versions, wildcard],
  );
  if (!details) return null;

  const { options, reason, selectedStability } = details;
  const selectedInComparison = reason && options.some((option) => option.version === selected);
  return (
    <Box sx={{ mb: 1, overflowWrap: 'anywhere' }}>
      <Box sx={{ display: 'flex', flexWrap: 'wrap', alignItems: 'center', columnGap: 1 }}>
        <Typography variant="body2">
          API Version: {selected}
          {!selectedInComparison && ` · ${selectedStability}`}
        </Typography>
        {reason && (
          <Button
            type="button"
            variant="text"
            size="small"
            aria-controls={id}
            aria-expanded={open}
            startIcon={<InfoOutlinedIcon />}
            onClick={() => setOpen(!open)}
            sx={{
              typography: 'body2',
              textTransform: 'none',
              '&:focus-visible': { outline: '2px solid currentColor' },
            }}
          >
            Why this version?
          </Button>
        )}
      </Box>
      <div id={id} hidden={!open || !reason}>
        <Typography variant="body2">{reason}</Typography>
        {options.length > 0 && (
          <>
            <Typography variant="body2">Available API versions</Typography>
            <Box component="ul" sx={{ my: 1, pl: 2 }}>
              {options.map((option) => (
                <Typography component="li" variant="body2" key={option.version}>
                  {option.version} — {option.version === selected && 'Selected · '}
                  {option.stability}
                </Typography>
              ))}
            </Box>
          </>
        )}
      </div>
    </Box>
  );
}
