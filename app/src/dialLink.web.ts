// A link that opens the keypad with a number filled in: /?dial=5185551234.
// It only fills the number in; calling still takes a press of Call, so a link
// can't place a call by itself.

function read(): string {
  // Formatting ("+1 (518) 555-1234", "tel:...") is dropped, as the keypad has none.
  const raw = new URLSearchParams(window.location.search).get('dial') ?? '';
  return raw.replace(/[^\d*#]/g, '').slice(0, 15);
}

export function hasDialLink(): boolean {
  return read() !== '';
}

/** The link's number, once: it leaves the address bar, so a reload or a return to the keypad starts empty. */
export function takeDialLink(): string {
  const number = read();
  const url = new URL(window.location.href);
  if (url.searchParams.has('dial')) {
    url.searchParams.delete('dial');
    window.history.replaceState(window.history.state, '', url);
  }
  return number;
}
