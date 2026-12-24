# sippy-cup plan

A server that holds the line to VoIP.ms over SIP, and a React Native app
(web + sideloaded Android) that makes and takes calls on the rented number
through it.

```
PSTN ── VoIP.ms (newyork3) ──SIP/RTP── sippy-cup server ──WebSocket + WebRTC── app (web / Android)
          DID 518-595-3475             registers as 592487_monkey
```

## Boilerplate source

Copy from **super-matrix**. It's the newest of the super-* apps and already has
web and Android with only the `sideload` and `debug` flavors (no Play build),
which is what we want.

Take:
- `flake.nix` dev shell pattern (`run-*` scripts, help on enter), renamed to
  `run-sippycup`, `run-app-web`, `run-app-web-build`, `run-app-android`, `run-tests`.
- `nix/server.nix` as the NixOS module (`services.sippycup`), with the SIP
  password read from an environment file, never the Nix store.
- `server/` skeleton: `cmd/sippycup-server`, `config`, `database` (gorm +
  sqlite + goose migrations), `mail`, `static` (serves the built web app),
  and the email-code sign-in from `api/session.go`.
- `app/`: RN 0.81 + react-native-web via Vite, `theme.tsx`, `keystore*.ts`,
  `api.ts`, `store.ts`, `distribution.ts`, `appUpdater.ts` plus its native
  `AppUpdaterModule.kt`, the splash/logo pieces, `pwa/`, the web stubs.
- `release/` (`release.sh`, `gen-keystore.sh`, README). New keystore for
  this app; never copy super-matrix's.

Drop: `tunnel`, `edge`, `bridgepub`, `certs`, `registry`, `nixagent`,
`nixsrc`, `schema`, `guard`, the relay and CLI commands, `deploy/`,
`Dockerfile`, and all their screens.

Sideload only: keep `productFlavors { sideload }`. Leave out the `play`
branch everywhere `distribution.ts` checks for it.

## Server

Go, one binary.

- **`sip/` registration**: [sipgo](https://github.com/emiago/sipgo) client
  that REGISTERs to `newyork3.voip.ms` as `592487_monkey` (digest auth),
  refreshes before expiry and reports state (`registered`, `failed: 403`,
  etc.) to the app.
- **`sip/` calls**: acts as a back-to-back user agent.
  - Inbound INVITE: answer `180 Ringing` and push `ring` to every signed-in
    client over the WebSocket. First client to accept gets the call; we send
    `200 OK` to VoIP.ms and bridge media.
  - Outbound: client sends `dial`; server sends INVITE with digest auth,
    `1` + 10 digits, and bridges once answered.
  - BYE, CANCEL, hold, DTMF (RFC 2833 to WebRTC DTMF and back).
- **`media/`**: [pion/webrtc](https://github.com/pion/webrtc). Negotiate
  **PCMU (G.711u)** on both legs so audio is passed through with no
  transcoding: RTP from VoIP.ms → `TrackLocalStaticRTP` to the client, and
  the client's track → RTP to VoIP.ms. G.722 and Opus with transcoding come
  later, if ever.
- **Fan-out**: the same inbound track can be written to more than one peer
  connection. A second client joins a live call listen-only (or as a
  talker, with server-side mixing later).
- **`api/`**: email-code sign-in, `GET /status` (registration, active
  calls), call history, and `/ws` for call signalling (`ring`, `accept`,
  `dial`, `offer`/`answer`/`ice`, `hangup`, `dtmf`).
- **DB**: users, devices, call log (and later messages).
- **NAT**: simplest on a VPS with a public IP (set pion's NAT 1:1 IP). Android
  on mobile data will need TURN: either pion's `turn` package in-process or
  coturn from the NixOS module.

## App (stubbed first)

Screens: Login, Home (registration status, recent calls), Dialer, Incoming
call, In call (mute, keypad, speaker, hang up), Settings (server URL,
update check).

Stub phase: the screens and navigation work against a fake `calls.ts` that
emits a fake `ring` and fake call states. No WebRTC yet. Web and Android both
build and run.

Then for real:
- Web: browser `RTCPeerConnection`.
- Android: `react-native-webrtc`, plus a foreground service holding the
  WebSocket so calls ring while the app is backgrounded (the sideload build
  is allowed to; super-matrix already does this for notifications). A
  full-screen-intent notification for incoming calls. `ConnectionService`
  integration later.

## Phases

Done (2026-12-23):
- Phases 0–4 and most of 5: registration; texts over SIP; calls both ways on
  web and Android (RTP ⇄ WebRTC bridge, PCMU passthrough, DTMF, every app
  rings and the first answer wins); Android background call service with a
  full-screen ringing notification, call-audio routing and permissions.
- MMS: inbound by webhook (GET URL callback; stored under data/media),
  outbound by the REST API's sendMMS; SIP/webhook duplicates dropped.
- Verified: Go tests (fake VoIP.ms over real SIP: register, texts, inbound
  answer/decline/cancel, outbound with 407 auth, busy; real WebRTC audio
  through the bridge; webhook, MMS send, media serving; all clean under the
  race detector) and an end-to-end run of the real server against
  `cmd/fake-voipms` with a pion client in the app's place: audio at full
  rate both ways, DTMF, fan-out, decline, hang-up from either side.
- Not yet verified: a live call through the real VoIP.ms, the Android APK
  on a phone (it builds), headless Chrome's media (no network interfaces in
  this environment; its signalling and UI were driven end to end).

Next:
- First live call and first signed APK (`release.sh`).
- Listeners on a live call (the rest of phase 5).
- Hardening (phase 6): TLS + SRTP to VoIP.ms (port 5061), IP restriction on
  the sub account, POP restriction.
- Re-INVITEs (hold, session refresh) are refused with 488 for now; VoIP.ms
  rarely sends them on a plain call, but hold from the far end would end up
  one-way.

0. **Scaffold**: copy and strip boilerplate, rename, `nix develop` works,
   server serves a hello and the web app, Android sideload debug installs.
1. **Register**: server registers to VoIP.ms; app shows "Registered".
2. **Inbound to web**: call the number from a cell phone, web client rings,
   answer, two-way audio.
3. **Outbound from web**.
4. **Android**: react-native-webrtc, foreground service, incoming call UI,
   first signed APK via `release.sh`.
5. **Fan-out**: several devices ring; extra listeners on a live call.
6. **Hardening**: TLS + SRTP to VoIP.ms (port 5061), Static IP auth or IP
   restriction on the sub account, POP restriction, rate limits.
7. **SMS/MMS**: see below.

## SMS / MMS

- **SMS over SIP** (done). The DID's SMS is linked to the sub account, so
  texts arrive as SIP `MESSAGE`s on the line we already hold, and go out the
  same way. No public URL needed.
- **MMS** (done): inbound by the DID's URL callback (webhook) to
  `/v1/hook/voipms/<secret>` (GET with `{TO}{FROM}{MESSAGE}{ID}{MEDIA}`; a
  JSON POST is also accepted); media fetched from voip.ms only and stored;
  202 back so VoIP.ms stops retrying. Outbound by REST `sendMMS` (base64
  media1–3, ≤1300 KB each).
- **Texts while the server is down**: with the webhook on (retries enabled),
  VoIP.ms keeps retrying until the server is back; the copy that also comes
  over SIP is dropped (same number and text within ten minutes).
- US numbers: **10DLC / TCR registration** applies to application-sent
  (A2P) texts. Unregistered traffic gets filtered or blocked. Need to
  confirm in the portal whether a personal, low-volume number like ours is
  covered and what it costs.

## VoIP.ms account state (2026-12-23)

- DID `5185953475` (Altamont NY), per-minute, POP New York 3, routed to
  sub account `592487_monkey`.
- Sub account: SIP, user/password, device type "Asterisk/IP PBX", codecs
  G.711U + G.722, NAT yes, encryption off, international off.
- e911 being registered; then set the sub account's e911 CallerID.

## Open questions

- Where does the server run: a VPS (recommended for media and NAT) or home?
- Single user, or several people with their own sign-in?
- Should every device ring, or per-user routing?
