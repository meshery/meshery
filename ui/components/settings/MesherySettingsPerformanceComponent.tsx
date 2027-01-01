/* eslint-disable */
import React, { useState, useEffect } from 'react';
import { durationOptions } from '../../lib/prePopulatedOptions';
import { useNotification } from '../../utils/hooks/useNotification';
import { EVENT_TYPES } from '../../lib/event-types';
import {
  FormControl,
  CircularProgress,
  RadioGroup,
  FormControlLabel,
  TextField,
  Grid2,
  Button,
  CustomTooltip,
  useTheme,
  styled,
  Autocomplete,
  NoSsr,
  Radio,
  SaveIcon,
  Box,
} from '@sistent/sistent';
import { useGetLoadTestPrefsQuery, useUpdateLoadTestPrefsMutation } from '@/rtk-query/user';
import { useSelector, useDispatch } from 'react-redux';
import { updateProgress } from '@/store/slices/mesheryUi';
import { updateLoadTestPref } from '@/store/slices/prefTest';
import { isRunnableLoadTestDuration, normalizeLoadTestPrefs } from '../../lib/load-test-prefs';
import { formatApiError } from '@/utils/helpers/meshkitError';

const loadGenerators = ['fortio'];

const FormControlWrapper = styled(FormControl)({
  minWidth: 180,
  margin: '10px',
});

const MesherySettingsPerformanceComponent = () => {
  const { notify } = useNotification();
  const { loadTestPref } = useSelector((state) => state.prefTest);
  const {
    qps: initialQps = 0,
    c: initialC = 0,
    t: initialT = '30s',
    gen: initialGen = 'fortio',
  } = loadTestPref;
  const { selectedK8sContexts } = useSelector((state) => state.ui);

  const { data: loadTestPrefs } = useGetLoadTestPrefsQuery(selectedK8sContexts);
  const [updateLoadTestPrefs, { isLoading: isSaving }] = useUpdateLoadTestPrefsMutation();
  const [qps, setQps] = useState<number>(initialQps);
  const [c, setC] = useState<number>(initialC);
  const [t, setT] = useState<string>(initialT);
  const [storedDuration, setStoredDuration] = useState<string>(initialT);
  const [durationEdited, setDurationEdited] = useState(false);
  const [tValue, setTValue] = useState<string>(initialT);
  const [gen, setGen] = useState<string>(initialGen);
  const [tError, setTError] = useState<string>('');
  const dispatch = useDispatch();

  useEffect(() => {
    if (loadTestPrefs) {
      setQps(loadTestPrefs.qps ?? 0);
      setC(loadTestPrefs.c ?? 0);
      setT(loadTestPrefs.t ?? '30s');
      setStoredDuration(loadTestPrefs.t ?? '30s');
      setDurationEdited(false);
      setGen(loadTestPrefs.gen ?? 'fortio');
      setTValue(loadTestPrefs.t ?? '30s');
    }
  }, [loadTestPrefs]);

  const handleChange = (name: string) => (event: React.ChangeEvent<HTMLInputElement>) => {
    const value = event.target.value;
    if (name === 'qps' || name === 'c') {
      const setter = name === 'qps' ? setQps : setC;
      if (value === '') {
        setter(0);
        return;
      }
      const parsedValue = Number(value);
      if (
        Number.isInteger(parsedValue) &&
        parsedValue >= 0 &&
        parsedValue <= Number.MAX_SAFE_INTEGER &&
        !Object.is(parsedValue, -0)
      ) {
        setter(parsedValue);
      }
    } else {
      name === 't' ? setT(value) : setGen(value);
    }
  };

  const handleDurationChange = (_event: unknown, newValue: string | null) => {
    setTValue(newValue);
    if (newValue !== null) {
      setTError('');
    }
  };

  const handleInputDurationChange = (_event: unknown, newValue: string, reason: string) => {
    setT(newValue);
    if (reason === 'input' || reason === 'clear') {
      setDurationEdited(true);
    }
    setTError('');
  };

  const handleSubmit = () => {
    if (!t) {
      setTError('error-autocomplete-value');
      return;
    }
    // An unchanged stored duration (e.g. a compound 1h30m saved before this
    // check existed, or a stored zero) must not block saving other changes;
    // only a newly entered duration has to be runnable.
    const unchangedStoredDuration = !durationEdited && t === storedDuration;
    if (!isRunnableLoadTestDuration(t) && !unchangedStoredDuration) {
      setTError('error-autocomplete-value');
      return;
    }

    submitPerfPreference();
  };

  const submitPerfPreference = async () => {
    // The server only parses lowercase units, so normalize an accepted
    // uppercase duration (e.g. 24H) before saving it.
    const duration = isRunnableLoadTestDuration(t) ? t.toLowerCase() : t;
    const loadTestPrefs = { qps, c, t: duration, gen };
    updateProgress({ showProgress: true });

    try {
      await updateLoadTestPrefs({
        selectedK8sContexts,
        loadTestPrefs,
      }).unwrap();

      setT(duration);
      setTValue(duration);
      setStoredDuration(duration);
      setDurationEdited(false);

      notify({ message: 'Preferences saved', event_type: EVENT_TYPES.SUCCESS });
      dispatch(updateLoadTestPref({ loadTestPref: { qps, c, t: duration, gen } }));
    } catch (error) {
      handleError('There was an error saving your preferences')(error);
    } finally {
      updateProgress({ showProgress: false });
    }
  };

  const handleError = (msg: string) => (error: unknown) => {
    let finalMsg = msg;
    if (typeof error === 'string') {
      finalMsg = `${msg}: ${error}`;
    }
    notify({
      message: finalMsg,
      event_type: EVENT_TYPES.ERROR,
      details: formatApiError(error, finalMsg).message,
    });
  };

  // const { blockRunTest, qps, t, c, gen, tValue, tError } = state;
  const theme = useTheme();
  return (
    <NoSsr>
      <React.Fragment>
        <Box sx={{ p: { xs: 2, md: 10 } }}>
          <Box component="h2" sx={{ m: 0, fontSize: '1.25rem', fontWeight: 600 }}>
            Performance Load Test Defaults
          </Box>
          <Grid2 container spacing={3} size="grow">
            <Grid2 size={{ xs: 12, lg: 4 }}>
              <TextField
                required
                id="c"
                name="c"
                label="Concurrent requests"
                type="number"
                fullWidth
                value={c}
                inputProps={{ min: '0', step: '1' }}
                margin="normal"
                variant="outlined"
                onChange={handleChange('c')}
                InputLabelProps={{ shrink: true }}
              />
            </Grid2>
            <Grid2 size={{ xs: 12, lg: 4 }}>
              <TextField
                required
                id="qps"
                name="qps"
                label="Queries per second"
                type="number"
                fullWidth
                value={qps}
                inputProps={{ min: '0', step: '1' }}
                margin="normal"
                variant="outlined"
                onChange={handleChange('qps')}
                InputLabelProps={{ shrink: true }}
              />
            </Grid2>
            <Grid2 size={{ xs: 12, lg: 4 }}>
              <CustomTooltip
                placement="top"
                title={"Please use 'h', 'm' or 's' suffix for hour, minute or second respectively."}
              >
                <Autocomplete
                  required
                  id="t"
                  name="t"
                  freeSolo
                  label="Duration*"
                  fullWidth
                  variant="outlined"
                  // className={classes.errorValue}
                  classes={{ root: tError }}
                  value={tValue}
                  inputValue={t}
                  onChange={handleDurationChange}
                  onInputChange={handleInputDurationChange}
                  options={durationOptions}
                  style={{ marginTop: '16px', marginBottom: '8px' }}
                  renderInput={(params) => (
                    <TextField
                      {...params}
                      label="Duration*"
                      variant="outlined"
                      error={!!tError}
                      helperText={
                        tError
                          ? 'Use a whole number with h, m or s, for example 90s, 5m or 2h.'
                          : ''
                      }
                    />
                  )}
                />
              </CustomTooltip>
            </Grid2>
            <Grid2 size={{ xs: 12, lg: 4 }}>
              <FormControlWrapper component="loadGenerator">
                <label>
                  <strong>Default Load Generator</strong>
                </label>
                <RadioGroup
                  aria-label="loadGenerator"
                  name="loadGenerator"
                  value={gen}
                  onChange={handleChange('gen')}
                  row
                >
                  {loadGenerators.map((lg) => (
                    <FormControlLabel
                      key={lg}
                      value={lg}
                      control={
                        <Radio
                          color="primary"
                          sx={{
                            '&.Mui-checked': {
                              color:
                                theme.palette.mode === 'dark'
                                  ? '#00B39F'
                                  : theme.palette.primary.main,
                            },
                          }}
                        />
                      }
                      label={lg}
                    />
                  ))}
                </RadioGroup>
              </FormControlWrapper>
            </Grid2>
          </Grid2>
          <div style={{ display: 'flex', justifyContent: 'flex-end' }}>
            <Button
              type="submit"
              variant="contained"
              color="primary"
              size="large"
              onClick={handleSubmit}
              disabled={isSaving}
            >
              <SaveIcon style={{ marginRight: '3px' }} />
              {isSaving ? <CircularProgress size={30} /> : 'Save'}
            </Button>
          </div>
        </Box>
      </React.Fragment>
    </NoSsr>
  );
};

export default MesherySettingsPerformanceComponent;
