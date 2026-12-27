// "+15185953475" → "(518) 595-3475"; anything else as given.
export function formatNumber(e164: string): string {
  const m = /^\+1(\d{3})(\d{3})(\d{4})$/.exec(e164);
  return m ? `(${m[1]}) ${m[2]}-${m[3]}` : e164;
}

// What the user typed → E.164, or null if it isn't a 10-digit NANP number.
// The server checks again; this just catches typos before sending.
export function toE164(input: string): string | null {
  let d = input.replace(/[\s().+-]/g, '');
  if (!/^\d+$/.test(d)) return null;
  if (d.length === 11 && d[0] === '1') d = d.slice(1);
  if (d.length !== 10 || d[0] < '2' || d[3] < '2') return null;
  return `+1${d}`;
}

// What the user typed → a number to call: toE164, or 911 as it is.
export function toCallable(input: string): string | null {
  return input.trim() === '911' ? '911' : toE164(input);
}

// A time for a list: "2:14 PM" today, "Mon" this week, else "Dec 3".
export function shortTime(iso: string): string {
  const t = new Date(iso);
  const now = new Date();
  if (t.toDateString() === now.toDateString()) {
    return t.toLocaleTimeString([], {hour: 'numeric', minute: '2-digit'});
  }
  if (now.getTime() - t.getTime() < 6 * 24 * 3600 * 1000) {
    return t.toLocaleDateString([], {weekday: 'short'});
  }
  return t.toLocaleDateString([], {month: 'short', day: 'numeric'});
}
