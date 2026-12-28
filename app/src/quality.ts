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

export async function measure(pc: any): Promise<Quality | null> {
  const q: Quality = {rttMs: 0, bufferMs: 0, jitterMs: 0, received: 0, lost: 0, concealedPct: 0};
  const ms = (s: unknown) => Math.round((Number(s) || 0) * 1000);
  // A Map on Android as in the browser.
  (await pc.getStats()).forEach((r: any) => {
    if (r.type === 'inbound-rtp' && (r.kind ?? r.mediaType) === 'audio') {
      q.received = Number(r.packetsReceived) || 0;
      q.lost = Number(r.packetsLost) || 0;
      q.jitterMs = ms(r.jitter);
      q.bufferMs = ms(Number(r.jitterBufferDelay) / (Number(r.jitterBufferEmittedCount) || 1));
      q.concealedPct = Math.round((1000 * (Number(r.concealedSamples) || 0)) / (Number(r.totalSamplesReceived) || 1)) / 10;
    } else if (r.type === 'candidate-pair' && r.nominated && r.currentRoundTripTime) {
      q.rttMs = ms(r.currentRoundTripTime);
    }
  });
  return q.received ? q : null;
}
