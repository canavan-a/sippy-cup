// The sippy-cup server's API (server/api) and its live event socket.
import type {Quality} from './quality';

/** One SIP registration (a line's VoIP.ms sub account). */
export interface SipState {
  status: 'off' | 'registering' | 'registered' | 'failed';
  error?: string;
  since: string;
  server: string;
  user: string;
  did: string;
  contact?: string;
}

/** One of our numbers: its DID (id, E.164), a name, and its registration. */
export interface Line extends SipState {
  id: string;
  name: string;
}

export interface Message {
  id: string;
  line: string;
  direction: 'in' | 'out';
  peer: string;
  body: string;
  status: 'received' | 'sending' | 'sent' | 'failed';
  error?: string;
  createdAt: string;
  readAt?: string;
  media?: Media[];
}

/** An MMS attachment; fetch it with api.mediaUrl(id). */
export interface Media {
  id: string;
  type: string;
  size: number;
}

/** A picture to send, base64. */
export interface Attachment {
  type: string;
  data: string;
}

export interface ThreadSummary {
  line: string;
  peer: string;
  body: string;
  direction: 'in' | 'out';
  status: Message['status'];
  createdAt: string;
  unread: number;
}

export interface Call {
  id: string;
  line: string;
  direction: 'in' | 'out';
  peer: string;
  // ringing | dialing | active | done | missed | declined | failed
  status: string;
  startedAt: string;
  answeredAt?: string;
  endedAt?: string;
  reason?: string;
  recording?: boolean; // right now
}

/** A call, or part of one, that someone recorded. */
export interface Recording {
  id: string;
  callId: string;
  line: string;
  direction: 'in' | 'out';
  peer: string;
  seconds: number;
  startedAt: string;
}

/** A message a caller left. */
export interface Voicemail {
  id: string;
  line: string;
  peer: string; // E.164, or "anonymous"
  name?: string; // from caller ID
  seconds: number;
  hasAudio: boolean; // false while the server is still getting it
  receivedAt: string;
  readAt?: string;
}

/** on: a VoIP.ms voicemail box is set up for one of our numbers. */
export interface Voicemails {
  on: boolean;
  voicemails: Voicemail[];
}

// A name we gave a number.
export interface Contact {
  number: string;
  name: string;
}

export interface RtcConfig {
  iceServers: {urls: string[]; username?: string; credential?: string}[];
  calls: boolean;
}

export type ServerEvent =
  | {type: 'status'; lines: Line[]}
  | {type: 'message'; message: Message}
  | {type: 'deleted'; message: Pick<Message, 'id' | 'line' | 'peer'>}
  | {type: 'call'; call: Call}
  | ({type: 'voicemails'} & Voicemails)
  | {type: 'recordings'; recordings: Recording[]}
  | {type: 'contacts'; contacts: Contact[]};

export class ApiError extends Error {
  constructor(message: string, readonly status: number) {
    super(message);
  }
}

async function request<T>(server: string, path: string, token: string | null, init?: {method?: string; body?: unknown; signal?: AbortSignal}): Promise<T> {
  let res: Response;
  try {
    res = await fetch(server + path, {
      method: init?.method ?? 'GET',
      headers: {
        'Content-Type': 'application/json',
        ...(token ? {Authorization: `Bearer ${token}`} : {}),
      },
      body: init?.body !== undefined ? JSON.stringify(init.body) : undefined,
      signal: init?.signal,
    });
  } catch {
    throw new ApiError(`Can't reach ${server}`, 0);
  }
  const text = await res.text();
  let data: any = null;
  try {
    data = text ? JSON.parse(text) : null;
  } catch {
    // not JSON (a proxy's error page, say)
  }
  if (!res.ok) throw new ApiError(data?.error ?? `${res.status} ${res.statusText}`, res.status);
  return data as T;
}

export async function login(server: string, password: string): Promise<string> {
  const r = await request<{token: string}>(server, '/v1/login', null, {method: 'POST', body: {password}});
  return r.token;
}

export function makeApi(server: string, token: string) {
  const peer = (p: string) => encodeURIComponent(p);
  const on = (line: string) => `?line=${encodeURIComponent(line)}`;
  return {
    status: () => request<{lines: Line[]; version: string}>(server, '/v1/status', token),
    // Every line's conversations; each says which line it's on.
    threads: () => request<{threads: ThreadSummary[]}>(server, '/v1/threads', token).then(r => r.threads),
    thread: (line: string, p: string) =>
      request<{messages: Message[]}>(server, `/v1/threads/${peer(p)}${on(line)}`, token).then(r => r.messages),
    send: (line: string, p: string, body: string, media?: Attachment[]) =>
      request<{message: Message}>(server, `/v1/threads/${peer(p)}${on(line)}`, token, {method: 'POST', body: {body, media}}).then(
        r => r.message,
      ),
    mediaUrl: (id: string) => `${server}/v1/media/${encodeURIComponent(id)}?token=${encodeURIComponent(token)}`,
    markRead: (line: string, p: string) => request(server, `/v1/threads/${peer(p)}/read${on(line)}`, token, {method: 'POST'}),
    // Ours only: a text can't be taken back from the other person's phone.
    deleteMessage: (id: string) => request(server, `/v1/messages/${encodeURIComponent(id)}`, token, {method: 'DELETE'}),
    calls: () => request<{calls: Call[]}>(server, '/v1/calls', token).then(r => r.calls),
    rtc: () => request<RtcConfig>(server, '/v1/rtc', token),
    dial: (line: string, to: string, sdp: string) =>
      request<{call: Call; sdp: string}>(server, '/v1/calls', token, {method: 'POST', body: {to, sdp, line}}),
    answer: (id: string, sdp: string) =>
      request<{call: Call; sdp: string}>(server, `/v1/calls/${id}/answer`, token, {method: 'POST', body: {sdp}}),
    // The same call from a new network: an offer with an ICE restart.
    reconnect: (id: string, sdp: string, signal: AbortSignal) =>
      request<{sdp: string}>(server, `/v1/calls/${id}/reconnect`, token, {method: 'POST', body: {sdp}, signal}),
    hangup: (id: string) => request(server, `/v1/calls/${id}/hangup`, token, {method: 'POST', body: {}}),
    callQuality: (id: string, q: Quality & {timeline: string}) => request(server, `/v1/calls/${id}/quality`, token, {method: 'POST', body: q}),
    dtmf: (id: string, key: string) => request(server, `/v1/calls/${id}/dtmf`, token, {method: 'POST', body: {key}}),
    record: (id: string, on: boolean) => request<{call: Call}>(server, `/v1/calls/${id}/record`, token, {method: 'POST', body: {on}}).then(r => r.call),
    recordings: () => request<{recordings: Recording[]}>(server, '/v1/recordings', token).then(r => r.recordings),
    recordingUrl: (id: string) => `${server}/v1/recordings/${encodeURIComponent(id)}/audio?token=${encodeURIComponent(token)}`,
    deleteRecording: (id: string) => request(server, `/v1/recordings/${encodeURIComponent(id)}`, token, {method: 'DELETE'}),
    voicemails: () => request<Voicemails>(server, '/v1/voicemails', token),
    voicemailUrl: (id: string) => `${server}/v1/voicemails/${encodeURIComponent(id)}/audio?token=${encodeURIComponent(token)}`,
    readVoicemail: (id: string, read: boolean) => request(server, `/v1/voicemails/${encodeURIComponent(id)}/read`, token, {method: 'POST', body: {read}}),
    deleteVoicemail: (id: string) => request(server, `/v1/voicemails/${encodeURIComponent(id)}`, token, {method: 'DELETE'}),
    contacts: () => request<{contacts: Contact[]}>(server, '/v1/contacts', token).then(r => r.contacts),
    // An empty name forgets the number.
    setContact: (p: string, name: string) =>
      request<{number: string; name: string}>(server, `/v1/contacts/${peer(p)}`, token, {method: 'PUT', body: {name}}),
    logout: () => request(server, '/v1/logout', token, {method: 'POST'}),
  };
}

export type Api = ReturnType<typeof makeApi>;

/**
 * Keeps a WebSocket to /v1/ws open, reconnecting with backoff, and hands
 * every event to onEvent. onAuthFailed fires if the server rejects the
 * token (signed out elsewhere, password changed). Returns a stop function.
 */
export function connectEvents(
  server: string,
  token: string,
  onEvent: (e: ServerEvent) => void,
  onConnected: (up: boolean) => void,
  onAuthFailed: () => void,
): () => void {
  let ws: WebSocket | null = null;
  let stopped = false;
  let delay = 1000;
  let timer: ReturnType<typeof setTimeout> | null = null;

  const open = () => {
    if (stopped) return;
    ws = new WebSocket(server.replace(/^http/, 'ws') + '/v1/ws');
    ws.onopen = () => {
      ws?.send(JSON.stringify({type: 'auth', token}));
    };
    ws.onmessage = ev => {
      delay = 1000;
      onConnected(true);
      try {
        onEvent(JSON.parse(String(ev.data)));
      } catch {
        // ignore anything we don't understand
      }
    };
    ws.onclose = ev => {
      onConnected(false);
      if (stopped) return;
      if (ev.code === 4001) {
        onAuthFailed();
        return;
      }
      timer = setTimeout(open, delay);
      delay = Math.min(delay * 2, 30000);
    };
    ws.onerror = () => ws?.close();
  };
  open();
  return () => {
    stopped = true;
    if (timer) clearTimeout(timer);
    ws?.close();
  };
}
