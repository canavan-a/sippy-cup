// App updates for the sideloaded Android build (the same flow as super-chat
// and super-badger): look at the repo's GitHub Releases on launch and when
// the app comes back to the front, show a quiet "update available" notice,
// and download + hand the APK to Android's installer when asked (the
// native half is android/app/src/sideload/.../UpdateInstaller.kt). Nothing
// here runs on the web or in any other build.
import {useSyncExternalStore} from 'react';
import {AppState, Platform} from 'react-native';

import {compareVersions, DowngradeBlockedError, fetchReleases, getVersionInfo, onDownloadProgress, Release, runUpdate} from './appUpdater';
import {isSideload} from './distribution';

export interface UpdateState {
  // This device can update itself (Android, sideloaded build).
  supported: boolean;
  current: string | null; // versionName
  latest: Release | null;
  available: boolean;
  checking: boolean;
  busy: boolean;
  status: string | null;
}

/** Don't ask GitHub more often than this from launch/resume checks. */
const MIN_INTERVAL_MS = 30 * 60_000;

const supported = Platform.OS === 'android' && isSideload;
let state: UpdateState = {supported, current: null, latest: null, available: false, checking: false, busy: false, status: null};
const listeners = new Set<() => void>();
let lastCheck = 0;
let started = false;
let stopProgress: (() => void) | null = null;

function set(patch: Partial<UpdateState>) {
  state = {...state, ...patch};
  state.available = !!state.latest && !!state.current && compareVersions(state.latest.version, state.current) > 0;
  listeners.forEach(l => l());
}

export function useUpdates(): UpdateState {
  return useSyncExternalStore(
    l => {
      listeners.add(l);
      return () => listeners.delete(l);
    },
    () => state,
  );
}

export const updates = {
  /** Once, at app start: check now and on every return to the foreground. */
  start() {
    if (!supported || started) return;
    started = true;
    void updates.check({force: true});
    AppState.addEventListener('change', s => s === 'active' && void updates.check());
  },

  /** Looks for a newer release. Never throws: offline just tries again later. */
  async check({force = false} = {}) {
    if (!supported || state.checking) return;
    if (!force && Date.now() - lastCheck < MIN_INTERVAL_MS) return;
    lastCheck = Date.now();
    set({checking: true});
    try {
      const [v, releases] = await Promise.all([getVersionInfo(), fetchReleases()]);
      set({current: v.versionName, latest: releases[0] ?? null, checking: false});
    } catch (e) {
      set({checking: false, status: force ? `Couldn't check for updates: ${(e as Error).message ?? e}` : state.status});
    }
  },

  /** Downloads the latest release and opens the installer when it's done. */
  async install() {
    const target = state.latest;
    if (!supported || !target || state.busy) return;
    set({busy: true, status: 'Starting the download…'});
    stopProgress?.();
    stopProgress = onDownloadProgress(({bytesDownloaded, bytesTotal}) => {
      if (bytesTotal > 0 && bytesDownloaded >= bytesTotal) {
        set({status: 'Downloaded. Opening the installer…'});
        stopProgress?.();
        stopProgress = null;
      } else {
        const pct = bytesTotal > 0 ? Math.round((bytesDownloaded / bytesTotal) * 100) : 0;
        set({status: `Downloading v${target.version}… ${pct}%`});
      }
    });
    try {
      await runUpdate(target);
      set({busy: false, status: "Downloading in the background. The installer opens when it's done, even if you leave the app."});
    } catch (e) {
      stopProgress?.();
      stopProgress = null;
      set({
        busy: false,
        status: e instanceof DowngradeBlockedError ? 'That would be a downgrade: uninstall the app first to go back a version.' : `Update failed: ${(e as Error).message ?? e}`,
      });
    }
  },
};
