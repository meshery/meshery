import { LinearProgress } from '@sistent/sistent';
import { useEffect, useRef } from 'react';
import { useSnackbar, SnackbarKey } from 'notistack';
import { useSelector } from 'react-redux';

const MesheryProgressBar = () => {
  const { enqueueSnackbar, closeSnackbar } = useSnackbar();
  const { showProgress } = useSelector((state) => state.ui);
  const snackbarKey = useRef<SnackbarKey | null>(null);
  const closeSnackbarRef = useRef(closeSnackbar);
  closeSnackbarRef.current = closeSnackbar;

  useEffect(() => {
    if (showProgress) {
      if (snackbarKey.current === null) {
        snackbarKey.current = enqueueSnackbar(
          <div style={{ width: 250 }}>
            <LinearProgress />
          </div>,
          { variant: 'default', persist: true },
        );
      }
    } else if (snackbarKey.current !== null) {
      closeSnackbar(snackbarKey.current);
      snackbarKey.current = null;
    }
  }, [showProgress, enqueueSnackbar, closeSnackbar]);

  useEffect(() => {
    return () => {
      if (snackbarKey.current !== null) {
        closeSnackbarRef.current(snackbarKey.current);
        snackbarKey.current = null;
      }
    };
  }, []);

  return null;
};

export default MesheryProgressBar;
