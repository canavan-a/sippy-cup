// What the app knows about the server, kept live by the event socket.
import {useSyncExternalStore} from 'react';

import {Api, Attachment, Call, Contact, Line, Message, Recording, ServerEvent, ThreadSummary, Voicemail} from './api';
import {phone, setNameLookup} from './phone';

/** A conversation: one of our lines and the other party. */
export interface ThreadRef {
  line: string;
  peer: string;
}

export const threadKey = (t: ThreadRef) => `${t.line}|${t.peer}`;

export interface State {
  // Our numbers, in the server's order (the first is the default).
  lines: Line[];
  connected: boolean;
  threads: ThreadSummary[];
  // threadKey → that conversation, oldest first (only the ones opened).
  messages: Record<string, Message[]>;
  calls: Call[];
  voicemails: Voicemail[];
  recordings: Recording[];
  // A voicemail box is set up for one of our numbers.
  voicemailOn: boolean;
  // number (E.164) → the name we gave it.
  contacts: Record<string, string>;
  // The conversation on screen: its texts arrive already read.
  open: ThreadRef | null;
}

const initial: State = {lines: [], connected: false, threads: [], messages: {}, calls: [], voicemails: [], recordings: [], voicemailOn: false, contacts: {}, open: null};

let state: State = initial;
const listeners = new Set<() => void>();
let api: Api | null = null;

function set(patch: Partial<State>) {
  state = {...state, ...patch};
  listeners.forEach(l => l());
}

export function useStore<T>(select: (s: State) => T): T {
  return useSyncExternalStore(
    l => {
      listeners.add(l);
      return () => listeners.delete(l);
    },
    () => select(state),
  );
}

const same = (a: ThreadRef | null, b: ThreadRef) => !!a && a.line === b.line && a.peer === b.peer;

export const store = {
  get: () => state,

  /** Where to load an MMS attachment from (carries the token). */
  mediaUrl: (id: string) => api?.mediaUrl(id) ?? '',

  start(a: Api) {
    api = a;
    state = initial;
    void store.refresh();
  },

  stop() {
    api = null;
    set(initial);
  },

  async refresh() {
    if (!api) return;
    const [status, contacts] = await Promise.all([api.status(), api.contacts(), store.refreshThreads(), store.refreshCalls()]);
    set({lines: status.lines, contacts: contactMap(contacts)});
    void store.refreshVoicemails();
    void store.refreshRecordings();
  },

  setConnected(up: boolean) {
    if (up !== state.connected) set({connected: up});
    // Anything may have happened while we were away.
    if (up) {
      void store.refreshThreads();
      void store.refreshCalls();
      void store.refreshVoicemails();
      void store.refreshRecordings();
      if (state.open) void store.loadThread(state.open);
    }
  },

  async refreshThreads() {
    if (api) set({threads: await api.threads()});
  },

  async refreshCalls() {
    if (api) set({calls: await api.calls()});
  },

  async refreshVoicemails() {
    if (!api) return;
    try {
      const r = await api.voicemails();
      set({voicemails: r.voicemails, voicemailOn: r.on});
    } catch {
      // A server from before voicemail, or a blip: reconnecting asks again.
    }
  },

  async refreshRecordings() {
    if (!api) return;
    try {
      set({recordings: await api.recordings()});
    } catch {
      // As for voicemail.
    }
  },

  /** Where to play a recording from (carries the token). */
  recordingUrl: (id: string) => api?.recordingUrl(id) ?? '',

  async deleteRecording(id: string) {
    if (!api) throw new Error('Not signed in');
    await api.deleteRecording(id);
    set({recordings: state.recordings.filter(r => r.id !== id)});
  },

  /** Where to play a voicemail from (carries the token). */
  voicemailUrl: (id: string) => api?.voicemailUrl(id) ?? '',

  async readVoicemail(id: string, read: boolean) {
    if (!api) throw new Error('Not signed in');
    await api.readVoicemail(id, read);
    set({voicemails: state.voicemails.map(v => (v.id === id ? {...v, readAt: read ? new Date().toISOString() : undefined} : v))});
  },

  async deleteVoicemail(id: string) {
    if (!api) throw new Error('Not signed in');
    await api.deleteVoicemail(id);
    set({voicemails: state.voicemails.filter(v => v.id !== id)});
  },

  async loadThread(t: ThreadRef) {
    if (!api) return;
    const list = await api.thread(t.line, t.peer);
    set({messages: {...state.messages, [threadKey(t)]: list}});
  },

  async open(t: ThreadRef | null) {
    set({open: t});
    if (t && api) {
      await store.loadThread(t);
      await api.markRead(t.line, t.peer);
      void store.refreshThreads();
    }
  },

  async send(t: ThreadRef, body: string, media?: Attachment[]): Promise<Message> {
    if (!api) throw new Error('signed out');
    const m = await api.send(t.line, t.peer, body, media);
    upsert(m);
    return m;
  },

  /** Deletes a text, sent or received, from the server and every open app. */
  async deleteMessage(m: Message) {
    if (!api) throw new Error('Not signed in');
    await api.deleteMessage(m.id);
    remove(m);
    void store.refreshThreads();
  },

  /** Names a number; an empty name forgets it. Shows at once, the server confirms. */
  async setContact(peer: string, name: string) {
    if (!api) throw new Error('Not signed in');
    const r = await api.setContact(peer, name);
    const contacts = {...state.contacts};
    if (r.name) contacts[r.number] = r.name;
    else delete contacts[r.number];
    set({contacts});
  },

  apply(e: ServerEvent) {
    switch (e.type) {
      case 'status':
        set({lines: e.lines});
        break;
      case 'message':
        upsert(e.message);
        if (e.message.direction === 'in' && same(state.open, e.message)) {
          void api?.markRead(e.message.line, e.message.peer);
        }
        void store.refreshThreads();
        break;
      case 'deleted':
        remove(e.message);
        void store.refreshThreads();
        break;
      case 'call':
        set({calls: [e.call, ...state.calls.filter(c => c.id !== e.call.id)]});
        phone.onEvent(e.call);
        break;
      case 'voicemails':
        set({voicemails: e.voicemails, voicemailOn: e.on});
        break;
      case 'recordings':
        set({recordings: e.recordings});
        break;
      case 'contacts':
        set({contacts: contactMap(e.contacts)});
        break;
    }
  },
};

function upsert(m: Message) {
  const key = threadKey(m);
  const list = state.messages[key];
  if (!list) return; // not opened; the thread list refresh covers it
  const i = list.findIndex(x => x.id === m.id);
  const next = i >= 0 ? list.map(x => (x.id === m.id ? m : x)) : [...list, m];
  set({messages: {...state.messages, [key]: next}});
}

function remove(m: Pick<Message, 'id' | 'line' | 'peer'>) {
  const key = threadKey(m);
  const list = state.messages[key];
  if (list) set({messages: {...state.messages, [key]: list.filter(x => x.id !== m.id)}});
}

// The phone (ringing) shows names too.
setNameLookup(peer => state.contacts[peer]);

function contactMap(list: Contact[]): Record<string, string> {
  return Object.fromEntries(list.map(c => [c.number, c.name]));
}

/** The name we gave this number, if any. */
export function useContactName(peer: string): string | undefined {
  return useStore(s => s.contacts[peer]);
}
