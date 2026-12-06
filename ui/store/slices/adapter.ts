import { createSlice, isPlainObject, type PayloadAction } from '@reduxjs/toolkit';

interface UpdateAdaptersInfoPayload {
  meshAdapters: Record<string, any>[];
  [key: string]: any;
}

interface SetAdapterPayload {
  selectedAdapter: string;
  [key: string]: any;
}

const isUpdateAdaptersInfoPayload = (obj: unknown): obj is UpdateAdaptersInfoPayload => {
  return isPlainObject(obj) && Array.isArray((obj as Record<string, any>).meshAdapters);
};

const isSetAdapterPayload = (obj: unknown): obj is SetAdapterPayload => {
  return isPlainObject(obj) && typeof (obj as Record<string, any>).selectedAdapter === 'string';
};

interface AdapterState {
  meshAdapters: Record<string, any>[];
  meshAdaptersts: number;
  selectedAdapter: string;
}

const initialState: AdapterState = {
  meshAdapters: [],
  meshAdaptersts: Date.now(),
  selectedAdapter: '',
};

const adapterSlice = createSlice({
  name: 'adapter',
  initialState,
  reducers: {
    updateAdaptersInfo: (state, action: PayloadAction<UpdateAdaptersInfoPayload>) => {
      const payload = action?.payload;
      if (!isUpdateAdaptersInfoPayload(payload)) {
        return;
      }
      state.meshAdapters = payload.meshAdapters.filter(isPlainObject);
      state.meshAdaptersts = Date.now();
    },
    setAdapter: (state, action: PayloadAction<SetAdapterPayload>) => {
      const payload = action?.payload;
      if (!isSetAdapterPayload(payload)) {
        return;
      }
      state.selectedAdapter = payload.selectedAdapter;
    },
  },
});

export const { updateAdaptersInfo, setAdapter } = adapterSlice.actions;

export default adapterSlice.reducer;
