// Plays one recording at a time (web: an <audio> element).
import type {AudioStatus} from './audio';

let el: HTMLAudioElement | null = null;

export const audio = {
  async start(url: string): Promise<void> {
    audio.stop();
    el = new Audio(url);
    await el.play();
  },
  pause: () => el?.pause(),
  resume: () => void el?.play().catch(() => {}),
  seek: (ms: number) => {
    if (el) el.currentTime = ms / 1000;
  },
  stop: () => {
    el?.pause();
    el?.removeAttribute('src');
    el = null;
  },
  status: async (): Promise<AudioStatus | null> =>
    el && {
      position: el.currentTime * 1000,
      duration: Number.isFinite(el.duration) ? el.duration * 1000 : 0,
      playing: !el.paused && !el.ended,
      ended: el.ended,
    },
};
