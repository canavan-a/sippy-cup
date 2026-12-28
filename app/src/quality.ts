// How a call sounds from here: the audio connection's own numbers, for the
// server's log (they're the only view of the phone's end of the delay).

/** Totals since the call's audio began; see WebRTC's getStats. */
export interface Quality {
  rttMs: number; // to the server and back
  bufferMs: number; // how long audio waits here to be played, on average
  jitterMs: number;
  received: number; // packets
  lost: number;
  concealedPct: number; // audio made up to cover for what was late or lost
}

interface Sample extends Quality {
  // Seconds, added up over every audio sample played, and how many those are.
  delay: number;
  target: number;
  emitted: number;
}

async function sample(pc: any): Promise<Sample> {
  const q: Sample = {rttMs: 0, bufferMs: 0, jitterMs: 0, received: 0, lost: 0, concealedPct: 0, delay: 0, target: 0, emitted: 0};
  const ms = (s: unknown) => Math.round((Number(s) || 0) * 1000);
  // A Map on Android as in the browser.
  (await pc.getStats()).forEach((r: any) => {
    if (r.type === 'inbound-rtp' && (r.kind ?? r.mediaType) === 'audio') {
      q.received = Number(r.packetsReceived) || 0;
      q.lost = Number(r.packetsLost) || 0;
      q.jitterMs = ms(r.jitter);
      q.delay = Number(r.jitterBufferDelay) || 0;
      q.target = Number(r.jitterBufferTargetDelay) || 0;
      q.emitted = Number(r.jitterBufferEmittedCount) || 0;
      q.bufferMs = ms(q.delay / (q.emitted || 1));
      q.concealedPct = Math.round((1000 * (Number(r.concealedSamples) || 0)) / (Number(r.totalSamplesReceived) || 1)) / 10;
    } else if (r.type === 'candidate-pair' && r.nominated && r.currentRoundTripTime) {
      q.rttMs = ms(r.currentRoundTripTime);
    }
  });
  return q;
}

/** Audio packets that have arrived so far. */
export async function received(pc: any): Promise<number> {
  return (await sample(pc)).received;
}

const EVERY_MS = 3000;
const MOST_EVENTS = 120;

/** Follows one call's audio: its totals, and a timeline of what happened when. */
export class Watch {
  private readonly from = Date.now();
  private readonly timer: ReturnType<typeof setInterval>;
  private last: Sample | null = null;
  private noted = -1;
  private events: string[] = [];

  constructor(private readonly pc: any) {
    this.timer = setInterval(() => void this.look().catch(() => {}), EVERY_MS);
  }

  /** Puts something on the timeline. */
  note(what: string) {
    if (this.events.length < MOST_EVENTS) this.events.push(`${((Date.now() - this.from) / 1000).toFixed(1)}s ${what}`);
  }

  private async look() {
    const s = await sample(this.pc);
    const n = s.emitted - (this.last?.emitted ?? 0);
    if (n > 0) {
      const ms = (total: number, before = 0) => Math.round((1000 * (total - before)) / n);
      const buffer = ms(s.delay, this.last?.delay);
      // Only when it moves, so a long call's timeline stays short.
      if (this.noted < 0 || Math.abs(buffer - this.noted) >= 20) {
        this.noted = buffer;
        this.note(`buffer ${buffer}ms (wants ${ms(s.target, this.last?.target)}ms)`);
      }
    }
    this.last = s;
  }

  /** Ends it, with what to send the server. */
  stop(): Quality & {timeline: string} {
    clearInterval(this.timer);
    const {rttMs = 0, bufferMs = 0, jitterMs = 0, received: got = 0, lost = 0, concealedPct = 0} = this.last ?? {};
    return {rttMs, bufferMs, jitterMs, received: got, lost, concealedPct, timeline: this.events.join('; ')};
  }
}
