// Calls: one at a time, signalled through the server's API and carried by
// WebRTC (audio only, G.711 µ-law end to end, so the server just forwards
// packets to and from VoIP.ms).
//
// Ringing comes from the event socket ({"type":"call"} with status
// "ringing"). Every open app rings; the first to answer gets the call and
// the rest stop ("answered on another device").
import {useSyncExternalStore} from 'react';

import {Api, ApiError, Call, RtcConfig} from './api';
import {formatNumber} from './format';
import {nativeCall} from './nativeCall';
import {received, Watch} from './quality';
import {mediaDevices, playRemote, RTCPeerConnection, stopRemote} from './rtc';

export type Phase = 'idle' | 'ringing' | 'connecting' | 'dialing' | 'active' | 'ended';

export interface PhoneCall {
  phase: Phase;
  id: string | null;
  direction: 'in' | 'out';
  peer: string;
  // Our number the call is on (E.164).
  line: string;
  answeredAt?: number;
  // The server is recording it.
  recording?: boolean;
  recordError?: string;
  muted: boolean;
  speaker: boolean;
  // Shrunk to the bar over the app, so you can text and look around mid-call.
  minimized: boolean;
  reason?: string;
  // The call's audio connection to the server is down (not up yet, or lost
  // mid-call): the screen says "Reconnecting…" and soft beeps play.
  audioDown?: boolean;
}

// Contact names (the store sets this; it imports us, not the other way).
let nameOf: (peer: string) => string | undefined = () => undefined;
export function setNameLookup(f: (peer: string) => string | undefined): void {
  nameOf = f;
}

const idle: PhoneCall = {phase: 'idle', id: null, direction: 'out', peer: '', line: '', muted: false, speaker: false, minimized: false};

let current: PhoneCall = idle;
const listeners = new Set<() => void>();
let api: Api | null = null;
let rtc: RtcConfig | null = null;
let pc: any = null; // RTCPeerConnection (browser or react-native-webrtc)
let mic: any = null; // MediaStream
let audioStarted = false;
// This call's audio as it goes, sent to the server when it ends.
let watch: Watch | null = null;
// The server has answered our offer: from here on we can reconnect.
let joined = false;
let reconnecting = false;
let networkChanged = false; // since the reconnect under way began
let network = ''; // the one the phone is on, as far as we've heard
let clearTimer: ReturnType<typeof setTimeout> | null = null;
// The audio connection's watch: when to start the beeps, when to give up.
let slowTimer: ReturnType<typeof setTimeout> | null = null;
let dropTimer: ReturnType<typeof setTimeout> | null = null;
// How long a lost connection gets to come back before the call is dropped.
const RECONNECT_MS = 30000;
// Call events that arrived before we knew the call's id (a dial in flight).
const early = new Map<string, Call>();
// From the Android notification's Answer: answer this one when it shows up.
let answerWhenSeen: string | null = null;

function set(next: PhoneCall) {
  current = next;
  listeners.forEach(l => l());
}

export function usePhone(): PhoneCall {
  return useSyncExternalStore(
    l => {
      listeners.add(l);
      return () => listeners.delete(l);
    },
    () => current,
  );
}

function reasonText(c: Call): string {
  switch (c.status) {
    case 'missed':
      return c.reason === 'caller hung up' ? 'Missed call' : 'Missed';
    case 'declined':
      return 'Declined';
    case 'failed':
      return c.reason ? capitalize(c.reason) : 'Call failed';
    default:
      return 'Call ended';
  }
}

function capitalize(s: string): string {
  return s.charAt(0).toUpperCase() + s.slice(1);
}

/** Wait for ICE candidates to be gathered (no trickle), up to a limit. */
function gathered(conn: any, ms = 2500): Promise<void> {
  if (conn.iceGatheringState === 'complete') return Promise.resolve();
  return new Promise(resolve => {
    const done = () => {
      clearTimeout(timer);
      conn.removeEventListener?.('icegatheringstatechange', check);
      resolve();
    };
    const check = () => conn.iceGatheringState === 'complete' && done();
    const timer = setTimeout(done, ms);
    conn.addEventListener('icegatheringstatechange', check);
  });
}

/** Microphone, peer connection, offer: the app's side of the call. */
async function makeOffer(): Promise<string> {
  // Fresh for every call: the TURN login in it is short-lived.
  if (api) rtc = await api.rtc();
  mic = await mediaDevices.getUserMedia({
    audio: {echoCancellation: true, noiseSuppression: true, autoGainControl: true} as any,
    video: false,
  });
  // Audio waiting to be played is delay: hold at most 20 packets (0.4 s, the
  // least WebRTC takes; it would allow 4 s) and catch up quickly after a
  // hiccup. Android only; browsers take jitterBufferTarget, below.
  pc = new RTCPeerConnection({iceServers: rtc?.iceServers ?? [], audioJitterBufferMaxPackets: 20, audioJitterBufferFastAccelerate: true} as any);
  mic.getTracks().forEach((t: any) => pc.addTrack(t, mic));
  pc.addEventListener('track', (e: any) => {
    try {
      if (e.receiver && 'jitterBufferTarget' in e.receiver) e.receiver.jitterBufferTarget = 0;
    } catch {}
    if (e.streams?.[0]) playRemote(e.streams[0]);
  });
  const mine = pc;
  joined = false;
  watch?.stop();
  watch = new Watch(mine);
  if (network) watch.note(`network ${network}`);
  pc.addEventListener('connectionstatechange', () => {
    if (pc !== mine) return;
    watch?.note(mine.connectionState);
    switch (mine.connectionState) {
      case 'connected':
        stopWatch();
        audioDown(false);
        break;
      case 'connecting':
        // Not up within 2s: beep, so the wait isn't dead air.
        slowTimer ??= setTimeout(() => pc === mine && mine.connectionState !== 'connected' && audioDown(true), 2000);
        break;
      case 'disconnected':
      case 'failed':
        if (!joined) {
          void phone.hangup("Couldn't connect the call's audio to the server");
          break;
        }
        // Lost mid-call (a network switch, a tunnel): make a new path.
        audioDown(true);
        void reconnect();
        break;
    }
  });
  // Audio that never connects (a firewall between here and the server, no
  // TURN) would otherwise be a call with a ticking clock and silence.
  setTimeout(() => {
    if (pc === mine && !reconnecting && mine.connectionState !== 'connected') {
      void phone.hangup("Couldn't connect the call's audio to the server");
    }
  }, 12000);
  const offer = await pc.createOffer({offerToReceiveAudio: true});
  await pc.setLocalDescription(offer);
  await gathered(pc);
  return pc.localDescription.sdp;
}

nativeCall.onNetwork((kind, moved) => {
  network = kind;
  if (!pc) return;
  watch?.note(`network ${kind}`);
  // Our address changed, so the old path is dead or about to be.
  if (moved && kind !== 'none') void reconnect(true);
});

const sleep = (ms: number) => new Promise<void>(r => setTimeout(r, ms));

/**
 * Gives the call's audio a new path to the server (an ICE restart) from
 * whatever network we're on now, trying until it works or RECONNECT_MS is up.
 */
async function reconnect(moved = false) {
  const mine = pc;
  if (!mine) return;
  if (reconnecting) {
    networkChanged ||= moved;
    return;
  }
  reconnecting = true;
  const beeps = setTimeout(() => pc === mine && audioDown(true), 1000);
  try {
    while (pc === mine) {
      dropTimer ??= setTimeout(() => {
        if (pc === mine) void phone.hangup("Call dropped: the connection didn't come back");
      }, RECONNECT_MS);
      networkChanged = false;
      if ((await tryReconnect(mine).catch(() => false)) && !networkChanged) {
        if (pc !== mine) return;
        watch?.note('reconnected');
        stopWatch();
        clearTimeout(beeps);
        audioDown(false);
        return;
      }
      await sleep(500);
    }
  } finally {
    clearTimeout(beeps);
    reconnecting = false;
    // A new call may have needed us while this one was winding up.
    if (networkChanged && pc && pc !== mine) void reconnect(true);
  }
}

async function tryReconnect(mine: any): Promise<boolean> {
  // Dialing still: the first offer has to be answered before a second.
  if (!joined || !current.id || !api) return false;
  watch?.note('reconnecting');
  nativeCall.freshConnections();
  const offer = await mine.createOffer({iceRestart: true, offerToReceiveAudio: true});
  await mine.setLocalDescription(offer);
  // The server finds our new address from our packets; only a TURN relay's
  // has to be in the offer, and that takes a moment to get.
  await gathered(mine, rtc?.iceServers?.length ? 1500 : 200);
  if (pc !== mine || !current.id || !api) return false;
  // A request can hang on the old network's connection: give up and retry.
  const abort = new AbortController();
  const timer = setTimeout(() => abort.abort(), 4000);
  try {
    const r = await api.reconnect(current.id, mine.localDescription.sdp, abort.signal);
    if (pc !== mine) return false;
    await mine.setRemoteDescription({type: 'answer', sdp: r.sdp});
  } catch (e) {
    // They hung up while we were away.
    if (pc === mine && e instanceof ApiError && e.message === 'that call is over') end('Call ended');
    throw e;
  } finally {
    clearTimeout(timer);
  }
  // The state can say connected about the old path: go by audio arriving.
  const before = await received(mine);
  for (let i = 0; i < 20 && pc === mine && !networkChanged; i++) {
    await sleep(200);
    if ((await received(mine)) > before) return true;
  }
  // Nothing arriving can also be a far end that sends nothing.
  return pc === mine && mine.connectionState === 'connected';
}

function stopWatch() {
  if (slowTimer) clearTimeout(slowTimer);
  if (dropTimer) clearTimeout(dropTimer);
  slowTimer = dropTimer = null;
}

/** The beeps and the "Reconnecting…" status, on or off. */
function audioDown(on: boolean) {
  if (!busy() || !!current.audioDown === on) return;
  nativeCall.waitingTone(on);
  set({...current, audioDown: on});
}

function teardown() {
  stopWatch();
  const how = watch?.stop();
  watch = null;
  joined = false;
  if (how && current.id) void api?.callQuality(current.id, how).catch(() => {});
  nativeCall.waitingTone(false);
  try {
    mic?.getTracks().forEach((t: any) => t.stop());
  } catch {}
  try {
    pc?.close();
  } catch {}
  mic = null;
  pc = null;
  stopRemote();
  nativeCall.ringStop();
  if (audioStarted) nativeCall.callEnded();
  audioStarted = false;
}

// Calls you let ring through on this device: they keep ringing elsewhere.
const ignored = new Set<string>();

function end(reason: string) {
  teardown();
  if (current.phase === 'idle') return;
  set({...current, phase: 'ended', reason, audioDown: false});
  if (clearTimer) clearTimeout(clearTimer);
  clearTimer = setTimeout(() => set(idle), 3000);
}

function errorText(e: unknown): string {
  if (e instanceof ApiError) return e.message;
  const name = (e as any)?.name;
  if (name === 'NotAllowedError' || name === 'SecurityError') return 'Microphone access was refused';
  if (name === 'NotFoundError') return 'No microphone found';
  return (e as any)?.message ?? String(e);
}

function busy(): boolean {
  return current.phase !== 'idle' && current.phase !== 'ended';
}

export const phone = {
  start(a: Api) {
    api = a;
    rtc = null;
  },

  stop() {
    if (busy()) void phone.hangup();
    api = null;
  },

  /** Every call event from the server. */
  onEvent(c: Call) {
    if (current.id === null && current.phase === 'dialing') {
      early.set(c.id, c);
      return;
    }
    if (c.status === 'ringing' && c.direction === 'in') {
      if (busy() || current.id === c.id || ignored.has(c.id)) return; // one call at a time; let it ring elsewhere
      if (clearTimer) clearTimeout(clearTimer);
      set({...idle, phase: 'ringing', id: c.id, direction: 'in', peer: c.peer, line: c.line});
      if (answerWhenSeen === c.id) {
        answerWhenSeen = null;
        void phone.answer();
        return;
      }
      nativeCall.ringStart(nameOf(c.peer) ?? formatNumber(c.peer));
      return;
    }
    if (c.id !== current.id) return;
    if (c.status === 'active') {
      if (current.phase === 'ringing') {
        // Someone else picked up.
        end('Answered on another device');
        return;
      }
      // More than once for one call: recording, or the socket coming back.
      set({...current, phase: 'active', answeredAt: current.answeredAt ?? Date.now(), recording: !!c.recording});
      return;
    }
    if (['done', 'missed', 'declined', 'failed'].includes(c.status)) end(reasonText(c));
  },

  /** Android: what was tapped on a call notification. */
  onNativeAction(a: {action: string; callId: string | null}) {
    if (a.action === 'answer' && a.callId) {
      if (current.phase === 'ringing' && current.id === a.callId) void phone.answer();
      else answerWhenSeen = a.callId;
    } else if (a.action === 'dismiss' && current.phase === 'ringing') {
      end('Declined');
    }
  },

  async answer() {
    if (!api || current.phase !== 'ringing' || !current.id) return;
    const id = current.id;
    nativeCall.ringStop();
    set({...current, phase: 'connecting'});
    try {
      if (!(await nativeCall.ensureMic())) throw new Error('Microphone access was refused');
      nativeCall.callStarted(current.peer);
      audioStarted = true;
      const offer = await makeOffer();
      // (current changes under us while we wait.)
      if (current.id !== id || (current.phase as Phase) !== 'connecting') return teardown();
      const r = await api.answer(id, offer);
      await pc.setRemoteDescription({type: 'answer', sdp: r.sdp});
      joined = true;
    } catch (e) {
      end(errorText(e));
      void api?.hangup(id).catch(() => {});
    }
  },

  /** Calls peer from one of our lines. */
  async dial(peer: string, line: string) {
    if (!api || busy()) return;
    if (clearTimer) clearTimeout(clearTimer);
    early.clear();
    set({...idle, phase: 'dialing', direction: 'out', peer, line});
    try {
      if (!(await nativeCall.ensureMic())) throw new Error('Microphone access was refused');
      nativeCall.callStarted(peer);
      audioStarted = true;
      const offer = await makeOffer();
      if (current.phase !== 'dialing') return teardown(); // hung up meanwhile
      const r = await api.dial(line, peer, offer);
      await pc.setRemoteDescription({type: 'answer', sdp: r.sdp});
      joined = true;
      if (current.phase !== 'dialing') {
        void api.hangup(r.call.id).catch(() => {});
        return;
      }
      set({...current, id: r.call.id});
      // Anything that happened before we had the id.
      const seen = early.get(r.call.id);
      early.clear();
      if (seen) phone.onEvent(seen);
    } catch (e) {
      end(errorText(e));
    }
  },

  /**
   * Stop ringing here but leave the call ringing your other devices, so
   * someone else can pick it up (Decline would end it for everyone).
   */
  ignore() {
    if (current.phase !== 'ringing' || !current.id) return;
    ignored.add(current.id);
    nativeCall.ignoreRinging(current.id);
    teardown();
    if (clearTimer) clearTimeout(clearTimer);
    set(idle);
  },

  /** Was this call let ring through on this device? */
  isIgnored(id: string): boolean {
    return ignored.has(id);
  },

  async hangup(reason = 'Call ended') {
    const id = current.id;
    if (current.phase === 'ringing') reason = 'Declined';
    end(reason);
    if (id && api) await api.hangup(id).catch(() => {});
  },

  toggleMute() {
    const muted = !current.muted;
    mic?.getAudioTracks().forEach((t: any) => (t.enabled = !muted));
    set({...current, muted});
  },

  /** Shrink the call to the bar (or bring it back). A ringing call always shows in full. */
  /** Clear the "call ended" note now instead of waiting for it to go. */
  dismiss() {
    if (current.phase !== 'ended') return;
    if (clearTimer) clearTimeout(clearTimer);
    set(idle);
  },

  /** The call right now (outside React). */
  get(): PhoneCall {
    return current;
  },

  minimize(on: boolean) {
    if (current.phase === 'idle') return;
    set({...current, minimized: on});
  },

  /** Starts or stops recording the call, on the server. */
  async toggleRecord() {
    const {id, recording} = current;
    if (!api || !id || current.phase !== 'active') return;
    set({...current, recordError: undefined});
    try {
      const c = await api.record(id, !recording);
      if (current.id === id && current.phase === 'active') set({...current, recording: !!c.recording});
    } catch (e) {
      if (current.id === id && current.phase === 'active') set({...current, recordError: capitalize(errorText(e))});
    }
  },

  toggleSpeaker() {
    const speaker = !current.speaker;
    nativeCall.setSpeaker(speaker);
    set({...current, speaker});
  },

  dtmf(key: string) {
    if (current.id && current.phase === 'active') void api?.dtmf(current.id, key).catch(() => {});
  },
};
