// WebRTC in the browser: the built-ins, plus an <audio> element to hear the
// other side.
export const RTCPeerConnection = window.RTCPeerConnection;
export const mediaDevices = navigator.mediaDevices;

let el: HTMLAudioElement | null = null;

export function playRemote(stream: MediaStream): void {
  if (!el) {
    el = document.createElement('audio');
    el.autoplay = true;
    document.body.appendChild(el);
  }
  el.srcObject = stream;
  void el.play().catch(() => {});
}

export function stopRemote(): void {
  if (el) el.srcObject = null;
}
