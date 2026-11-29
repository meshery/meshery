import { createSlice } from '@reduxjs/toolkit';

const isPlainObject = (value: unknown): value is Record<string, any> => {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) {
    return false;
  }
  const proto = Object.getPrototypeOf(value);
  return proto === Object.prototype || proto === null;
};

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
      state.meshAdapters = action.payload.meshAdapters;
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
