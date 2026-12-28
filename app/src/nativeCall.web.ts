// Calls' browser side: a ringtone made with Web Audio, a system
// notification when the tab isn't in front, and a flashing title.
import type {CallPermissions, LaunchAction} from './nativeCall';

export type {CallPermissions, LaunchAction};

let ctx: AudioContext | null = null;
let ringing: {stop: () => void} | null = null;
let notice: Notification | null = null;
let titleTimer: ReturnType<typeof setInterval> | null = null;
// Low, high Hz for each key (the phone-network pairs).
const DTMF: Record<string, [number, number]> = {
  '1': [697, 1209], '2': [697, 1336], '3': [697, 1477],
  '4': [770, 1209], '5': [770, 1336], '6': [770, 1477],
  '7': [852, 1209], '8': [852, 1336], '9': [852, 1477],
  '*': [941, 1209], '0': [941, 1336], '#': [941, 1477],
};
let audio: AudioContext | null = null;
let waitTimer: ReturnType<typeof setInterval> | null = null;

const baseTitle = typeof document !== 'undefined' ? document.title : '';

// Browsers only let a page make sound after the user has touched it: open
// the audio context on the first tap or key so a later call can ring.
if (typeof window !== 'undefined') {
  const unlock = () => {
    ctx ??= new AudioContext();
    void ctx.resume();
  };
  window.addEventListener('pointerdown', unlock, {once: false, passive: true});
  window.addEventListener('keydown', unlock, {once: false});
}

/** A North American ring: 440+480 Hz, two seconds on, four off. */
function startTone(): {stop: () => void} | null {
  if (!ctx || ctx.state !== 'running') return null;
  const c = ctx;
  const gain = c.createGain();
  gain.gain.value = 0;
  gain.connect(c.destination);
  const oscs = [440, 480].map(f => {
    const o = c.createOscillator();
    o.frequency.value = f;
    o.connect(gain);
    o.start();
    return o;
  });
  const cycle = () => {
    const t = c.currentTime;
    gain.gain.cancelScheduledValues(t);
    gain.gain.setValueAtTime(0, t);
    gain.gain.linearRampToValueAtTime(0.15, t + 0.05);
    gain.gain.setValueAtTime(0.15, t + 2);
    gain.gain.linearRampToValueAtTime(0, t + 2.05);
  };
  cycle();
  const timer = setInterval(cycle, 6000);
  return {
    stop() {
      clearInterval(timer);
      oscs.forEach(o => o.stop());
      gain.disconnect();
    },
  };
}

export const nativeCall = {
  backgroundRinging: false,
  canChooseSpeaker: false,

  configure(_server: string | null, _token: string | null) {},
  savedSession: (): Promise<{server: string; token: string} | null> => Promise.resolve(null),
  getLaunchAction: (): Promise<LaunchAction | null> => Promise.resolve(null),
  onAction: (_cb: (a: LaunchAction) => void) => () => {},
  onNetwork(cb: (kind: string, moved: boolean) => void) {
    window.addEventListener('online', () => cb('online', true));
    window.addEventListener('offline', () => cb('none', true));
  },
  freshConnections() {},
  callStarted(_peer: string) {},
  callEnded() {},
  setSpeaker(_on: boolean) {},

  // The page's own ring stops with ringStop; nothing else rings here.
  ignoreRinging(_id: string) {},

  /** Soft double beeps every 2s while the call's connection is down. */
  waitingTone(on: boolean) {
    if (waitTimer) clearInterval(waitTimer);
    waitTimer = null;
    if (!on || typeof AudioContext === 'undefined') return;
    const beep = () => {
      try {
        audio ??= new AudioContext();
        const now = audio.currentTime;
        for (const start of [0, 0.2]) {
          const gain = audio.createGain();
          gain.gain.setValueAtTime(0, now + start);
          gain.gain.linearRampToValueAtTime(0.05, now + start + 0.01);
          gain.gain.setValueAtTime(0.05, now + start + 0.1);
          gain.gain.linearRampToValueAtTime(0, now + start + 0.13);
          gain.connect(audio.destination);
          const o = audio.createOscillator();
          o.frequency.value = 660;
          o.connect(gain);
          o.start(now + start);
          o.stop(now + start + 0.14);
        }
      } catch {
        // no audio; the screen still says what's happening
      }
    };
    beep();
    waitTimer = setInterval(beep, 2000);
  },

  /** A soft beep for a keypad key: the two DTMF frequencies, quietly. */
  keyTone(key: string) {
    const f = DTMF[key];
    if (!f || typeof AudioContext === 'undefined') return;
    try {
      audio ??= new AudioContext();
      const now = audio.currentTime;
      const gain = audio.createGain();
      gain.gain.setValueAtTime(0, now);
      gain.gain.linearRampToValueAtTime(0.06, now + 0.01);
      gain.gain.setValueAtTime(0.06, now + 0.08);
      gain.gain.linearRampToValueAtTime(0, now + 0.11);
      gain.connect(audio.destination);
      for (const hz of f) {
        const o = audio.createOscillator();
        o.frequency.value = hz;
        o.connect(gain);
        o.start(now);
        o.stop(now + 0.12);
      }
    } catch {
      // no audio; a missing beep is fine
    }
  },

  ringStart(peer: string) {
    nativeCall.ringStop();
    ringing = startTone();
    navigator.vibrate?.([800, 400, 800]);
    let on = false;
    titleTimer = setInterval(() => {
      on = !on;
      document.title = on ? `📞 ${peer}` : 'Incoming call';
    }, 1000);
    if ('Notification' in window && Notification.permission === 'granted' && document.visibilityState !== 'visible') {
      notice = new Notification('Incoming call', {body: peer, tag: 'sippycup-call', requireInteraction: true});
      notice.onclick = () => {
        window.focus();
        notice?.close();
      };
    }
  },

  ringStop() {
    ringing?.stop();
    ringing = null;
    notice?.close();
    notice = null;
    if (titleTimer) clearInterval(titleTimer);
    titleTimer = null;
    document.title = baseTitle;
  },

  async ensureMic(): Promise<boolean> {
    return true; // getUserMedia asks
  },

  async askOnce(): Promise<void> {},

  async permissions(): Promise<CallPermissions> {
    let mic = true;
    try {
      const s = await navigator.permissions.query({name: 'microphone' as PermissionName});
      mic = s.state !== 'denied';
    } catch {
      // Firefox doesn't know "microphone"; getUserMedia will ask.
    }
    return {
      mic,
      notifications: !('Notification' in window) || Notification.permission === 'granted',
      fullScreen: true,
      battery: true,
    };
  },

  async fixMic() {
    try {
      const s = await navigator.mediaDevices.getUserMedia({audio: true});
      s.getTracks().forEach(t => t.stop());
      return true;
    } catch {
      return false;
    }
  },
  fixNotifications: () => {
    if ('Notification' in window) void Notification.requestPermission();
  },
  fixFullScreen: () => {},
  fixBattery: () => {},
};
