// Calls' Android side (android/…/CallModule.kt, CallService.kt): the
// background listener that rings over the lock screen, call audio routing,
// and the permissions a calling app needs.
import {NativeEventEmitter, NativeModules, PermissionsAndroid, Platform} from 'react-native';

const M = NativeModules.SippyCall;
const emitter = M ? new NativeEventEmitter(M) : null;

export interface LaunchAction {
  action: 'answer' | 'ring' | 'show' | 'dismiss';
  callId: string | null;
}

export interface CallPermissions {
  mic: boolean;
  notifications: boolean;
  fullScreen: boolean;
  battery: boolean;
}

export const nativeCall = {
  /** Android has a ringing service; web rings from the page itself. */
  backgroundRinging: true,
  canChooseSpeaker: true,

  configure(server: string | null, token: string | null) {
    M?.configure(server, token);
  },

  /** Soft beeps every 2s in the call's audio while its connection is down. */
  waitingTone(on: boolean) {
    M?.waitingTone?.(on);
  },

  /** The server and token last given to the call service, if any. */
  async savedSession(): Promise<{server: string; token: string} | null> {
    try {
      return M?.savedSession ? await M.savedSession() : null;
    } catch {
      return null;
    }
  },

  getLaunchAction(): Promise<LaunchAction | null> {
    return M ? M.getLaunchAction() : Promise.resolve(null);
  },

  onAction(cb: (a: LaunchAction) => void): () => void {
    const sub = emitter?.addListener('SippyCallAction', cb);
    return () => sub?.remove();
  },

  /**
   * During a call: which network the phone is on ("wifi", "cell", …), once
   * at the start and then each time it moves to another or has "none".
   */
  onNetwork(cb: (kind: string, moved: boolean) => void) {
    emitter?.addListener('SippyCallNetwork', (e: {kind: string; moved: boolean}) => cb(e.kind, e.moved));
  },

  /** Forget kept-open server connections: they died with the old network. */
  freshConnections() {
    M?.freshConnections?.();
  },

  callStarted(peer: string) {
    M?.callStarted(peer);
  },
  callEnded() {
    M?.callEnded();
  },
  setSpeaker(on: boolean) {
    M?.setSpeaker(on);
  },
  /** A soft beep for a keypad key. */
  keyTone(key: string) {
    M?.keyTone?.(key);
  },

  /** Stop this phone ringing for a call, without ending it for anyone else. */
  ignoreRinging(id: string) {
    M?.ignoreRinging?.(id);
  },

  // The service's notification rings; nothing to do in the app.
  ringStart(_peer: string) {},
  ringStop() {},

  async ensureMic(): Promise<boolean> {
    if (Platform.OS !== 'android') return true;
    const r = await PermissionsAndroid.request(PermissionsAndroid.PERMISSIONS.RECORD_AUDIO);
    return r === PermissionsAndroid.RESULTS.GRANTED;
  },

  /** Ask for what calls need, once, after sign-in. */
  async askOnce(): Promise<void> {
    if (Platform.OS !== 'android') return;
    const wanted = [PermissionsAndroid.PERMISSIONS.RECORD_AUDIO];
    if (Number(Platform.Version) >= 33) wanted.push(PermissionsAndroid.PERMISSIONS.POST_NOTIFICATIONS);
    if (Number(Platform.Version) >= 31) wanted.push(PermissionsAndroid.PERMISSIONS.BLUETOOTH_CONNECT);
    await PermissionsAndroid.requestMultiple(wanted);
  },

  async permissions(): Promise<CallPermissions> {
    const mic = await PermissionsAndroid.check(PermissionsAndroid.PERMISSIONS.RECORD_AUDIO);
    const s = M ? await M.permissionsState() : {notifications: true, fullScreen: true, battery: true};
    return {mic, ...s};
  },

  fixMic: () => nativeCall.ensureMic(),
  fixNotifications: () => M?.openNotificationSettings(),
  fixFullScreen: () => M?.openFullScreenSettings(),
  fixBattery: () => M?.openBatterySettings(),
};
