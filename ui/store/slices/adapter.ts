import { createSlice, isPlainObject } from '@reduxjs/toolkit';

const initialState = {
  meshAdapters: [],
  meshAdaptersts: Date.now(),
  selectedAdapter: '',
};

const adapterSlice = createSlice({
  name: 'adapter',
  initialState,
  reducers: {
    updateAdaptersInfo: (state, action) => {
      if (!isPlainObject(action.payload) || !Array.isArray(action.payload.meshAdapters)) {
        return;
      }
      state.meshAdapters = action.payload.meshAdapters.filter(isPlainObject);
      state.meshAdaptersts = Date.now();
    },
    setAdapter: (state, action) => {
      if (!isPlainObject(action.payload) || typeof action.payload.selectedAdapter !== 'string') {
        return;
      }
      state.selectedAdapter = action.payload.selectedAdapter;
    },
  },
});

export const { updateAdaptersInfo, setAdapter } = adapterSlice.actions;

export default adapterSlice.reducer;
