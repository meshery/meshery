import React, { useEffect, useRef, useState } from 'react';
import {
  Box,
  CheckIcon,
  CloseIcon,
  CustomTooltip,
  EditIcon,
  IconButton,
  TextField,
} from '@sistent/sistent';

type ConnectionNameEditorProps = {
  connectionId: string;
  name: string;
  canRename: boolean;
  onRename: (connectionId: string, newName: string) => Promise<boolean>;
  children: React.ReactNode;
};

const iconProps = { width: 16, height: 16, fill: 'currentColor' };

// A click or key press in the editor must not reach the row, which would expand or select it.
const stopPropagation = (event: React.SyntheticEvent) => event.stopPropagation();

// The Name cell: the connection chip (children) with a rename button. Enter or the
// check button saves, Escape or the close button cancels. The connection keeps its id.
export const ConnectionNameEditor = ({
  connectionId,
  name,
  canRename,
  onRename,
  children,
}: ConnectionNameEditorProps) => {
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState(name);
  const [saving, setSaving] = useState(false);
  const trimmed = draft.trim();
  const renameButtonRef = useRef<HTMLButtonElement>(null);
  const returnFocus = useRef(false);

  // After an explicit save or cancel, keyboard focus goes back to the rename button (and only
  // then: not on mount, and not when the field loses focus).
  useEffect(() => {
    if (editing || !returnFocus.current) return;
    returnFocus.current = false;
    renameButtonRef.current?.focus();
  }, [editing]);

  const stopEditing = () => {
    returnFocus.current = true;
    setEditing(false);
  };

  const startEditing = (event: React.MouseEvent) => {
    event.stopPropagation();
    setDraft(name);
    setEditing(true);
  };

  const save = async () => {
    if (saving || !trimmed) return;
    if (trimmed === name.trim()) {
      stopEditing();
      return;
    }
    setSaving(true);
    try {
      if (await onRename(connectionId, trimmed)) stopEditing();
    } catch {
      // A rejected save counts as a failed one: the field stays open with the typed text.
    } finally {
      setSaving(false);
    }
  };

  if (!editing) {
    return (
      <Box sx={{ display: 'inline-flex', alignItems: 'center' }}>
        {children}
        {canRename && (
          <CustomTooltip title="Rename connection">
            <IconButton
              size="small"
              ref={renameButtonRef}
              aria-label={`Rename connection ${name}`}
              onClick={startEditing}
              // Shown while the row is hovered, or when the button has keyboard focus.
              sx={{ opacity: 0, 'tr:hover &, &:focus-visible': { opacity: 1 } }}
            >
              <EditIcon {...iconProps} />
            </IconButton>
          </CustomTooltip>
        )}
      </Box>
    );
  }

  return (
    <Box
      sx={{ display: 'inline-flex', alignItems: 'center', gap: 0.5 }}
      onClick={stopPropagation}
      onMouseDown={stopPropagation}
    >
      <TextField
        variant="standard"
        size="small"
        autoFocus
        value={draft}
        disabled={saving}
        error={!trimmed}
        helperText={trimmed ? undefined : 'Name cannot be blank'}
        onChange={(event) => setDraft(event.target.value)}
        // Select the whole name, so typing replaces it.
        onFocus={(event) => event.target.select()}
        onKeyDown={(event) => {
          event.stopPropagation();
          // Enter or Escape that ends an IME composition belongs to the composition.
          if (event.nativeEvent.isComposing) return;
          if (event.key === 'Enter') {
            event.preventDefault();
            void save();
          } else if (event.key === 'Escape') {
            event.preventDefault();
            stopEditing();
          }
        }}
        slotProps={{ htmlInput: { 'aria-label': 'Connection name' } }}
        sx={{ width: '12rem' }}
      />
      <IconButton
        size="small"
        aria-label="Save name"
        disabled={saving || !trimmed}
        onClick={() => void save()}
      >
        <CheckIcon {...iconProps} />
      </IconButton>
      <IconButton size="small" aria-label="Cancel rename" disabled={saving} onClick={stopEditing}>
        <CloseIcon {...iconProps} />
      </IconButton>
    </Box>
  );
};
