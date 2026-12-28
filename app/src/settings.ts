import AsyncStorage from '@react-native-async-storage/async-storage';
import {useEffect, useState} from 'react';

const STORAGE_KEY = 'sippycup.settings.v1';

export interface Settings {
  // The sippy-cup server this app is signed in to; null on the sign-in screen.
  server: string | null;
  // Which number the lists show: one line's DID, or 'all'.
  line: string;
}

const DEFAULT_SETTINGS: Settings = {server: null, line: 'all'};

type Listener = (settings: Settings) => void;

let current: Settings = DEFAULT_SETTINGS;
let loaded = false;
const listeners = new Set<Listener>();

async function load(): Promise<Settings> {
  if (loaded) return current;
  try {
    const raw = await AsyncStorage.getItem(STORAGE_KEY);
    if (raw) current = {...DEFAULT_SETTINGS, ...JSON.parse(raw)};
  } catch {
    // a corrupt or missing value shouldn't crash startup
  }
  loaded = true;
  // Whoever subscribed before this finished still has the defaults.
  listeners.forEach(l => l(current));
  return current;
}

async function save(next: Settings): Promise<void> {
  current = next;
  listeners.forEach(l => l(current));
  try {
    await AsyncStorage.setItem(STORAGE_KEY, JSON.stringify(next));
  } catch {
    // best effort; the in-memory value is still updated
  }
}

export const settingsStore = {
  get: (): Settings => current,
  load,
  save,
  update: (patch: Partial<Settings>) => save({...current, ...patch}),
  subscribe(listener: Listener): () => void {
    listeners.add(listener);
    return () => listeners.delete(listener);
  },
};

export function normalizeServer(url: string): string {
  let u = url.trim().replace(/\/+$/, '');
  if (u && !/^https?:\/\//.test(u)) u = `https://${u}`;
  return u;
}

export function useSettings(): Settings {
  const [s, setS] = useState(current);
  useEffect(() => {
    setS(settingsStore.get());
    const unsubscribe = settingsStore.subscribe(setS);
    return () => {
      unsubscribe();
    };
  }, []);
  return s;
}
