// Plays one recording at a time (android/…/AudioModule.kt).
import {NativeModules} from 'react-native';

export interface AudioStatus {
  position: number; // ms
  duration: number; // ms
  playing: boolean;
  ended: boolean;
}

const M = NativeModules.SippyAudio;

export const audio = {
  /** Loads and plays url; resolves once it's playing. */
  async start(url: string): Promise<void> {
    if (!M) throw new Error("playing isn't supported in this build");
    await M.start(url);
  },
  pause: () => M?.pause(),
  resume: () => M?.resume(),
  seek: (ms: number) => M?.seek(ms),
  stop: () => M?.stop(),
  status: (): Promise<AudioStatus | null> => (M ? M.status() : Promise.resolve(null)),
};
