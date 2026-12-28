# sippy-cup

Your VoIP.ms number on your own server. A Go server (`server/`) holds the SIP
line to VoIP.ms; a React Native app (`app/`) talks to it, on the web and as a
sideloaded Android app (`release/`).

```
phones ── VoIP.ms (newyork3) ──SIP over TLS, SRTP── sippy-cup server ──HTTPS, WebSocket, WebRTC── app (web / Android)
```

- **Calls, both ways.** An incoming call rings every open app; the first to
  answer takes it. Outgoing calls from the keypad, a conversation, or the
  call log. Mute, keypad tones (DTMF), speaker/earpiece on Android. The
  server bridges VoIP.ms's audio (RTP) to the app's WebRTC, G.711 µ-law end
  to end, so nothing is transcoded.
  - **Web:** a ringing screen with the caller's number, a ring tone, a
    flashing tab title, and a system notification when the tab is in the
    background. A link can open the keypad with a number filled in:
    `https://<your server>/?dial=5185551234`. It never calls by itself.
  - **Android:** a background service listens for calls (no Google push
    needed) and rings with a full-screen call notification over the lock
    screen, with Answer/Decline. During a call it runs as a phone-call
    service, so audio keeps going with the screen off; the proximity sensor
    blanks the screen at your ear; Bluetooth/wired headsets are used when
    present.
  - With no app open, a call is turned away at once (to the DID's failover,
    e.g. voicemail) and logged as missed.
- **Voicemail:** the server watches the VoIP.ms voicemail boxes your numbers
  fail over to (needs the REST API) and keeps its own copy of each message;
  the app plays, marks and deletes them. Set the DID's Busy, Unreachable and
  No Answer failovers to the box.
- **Call recordings:** tap Record during a call and the server records both
  sides (from then on; tap again to stop) as a WAV file in its data dir,
  about 58 MB an hour. The Recordings tab plays and deletes them. Nothing is
  recorded unless you ask, and nothing is announced on the call: getting
  everyone's consent, where the law wants it, is up to you.
- **Texts (SMS) both ways over SIP**, split into 160-character parts.
- **Several numbers (lines)**, each its own sub account, plus contacts
  with names, a call bar to keep using the app during a call, calls on
  other devices shown, and Ignore to let a ringing call go to someone else.
- **Picture messages (MMS):** received through the DID's webhook, sent
  through the VoIP.ms REST API (up to 3 pictures; big photos are shrunk to
  fit).

## VoIP.ms setup

On the DID (Manage DIDs → edit):

- Routing: SIP/IAX → the sub account (`592487_monkey`); POP
  `newyork3.voip.ms`, the same one the server uses.
- SMS/MMS enabled, and **Link the SMS received to this DID to a SIP
  Account** → the same sub account.
- For receiving MMS, the **SMS URL callback** (webhook), with retries on:
  `https://<your server>/v1/hook/voipms/<SIPPYCUP_WEBHOOK_SECRET>?to={TO}&from={FROM}&message={MESSAGE}&id={ID}&date={TIMESTAMP}&media={MEDIA}`

For sending MMS: Main Menu → SOAP and REST/JSON API: enable the API, set an
API password, and allow the server's public IP.

## Running it

```sh
cp .env.example .env   # fill in SIPPYCUP_SIP_PASSWORD and a root password
nix develop            # prints the dev commands
run-sippycup           # the server on 127.0.0.1:8090 (SIP on UDP 5062)
run-app-web            # the app on http://localhost:5173 (proxies the API)
run-app-android        # the sideload debug build on a phone/emulator
run-tests
```

Sign in with `SIPPYCUP_ROOT_PASSWORD`. Settings shows whether the line is
registered (and why not), and what this device still needs for calls
(microphone, notifications, full-screen calls, battery). `sudo sngrep port
5062` shows the SIP traffic.

**Without the real account:** `run-fake-voipms`, then `SIPPYCUP_FAKE=1
run-sippycup`. The fake answers your calls with a tone and rings you on
`curl -X POST 'localhost:15080/ring?from=5185550123'` (also `/text`,
`/hangup`, `/stats`).

### Networking

- **SIP goes straight out to VoIP.ms.** The server registers out and keeps
  the connection (or NAT mapping) open, so nothing needs to be forwarded.
  It only accepts SIP from the POP's own addresses.
- **Encrypted SIP (TLS) and audio (SRTP).** With *Encrypted SIP Traffic* on
  for the sub account in the portal, set `SIPPYCUP_SIP_TRANSPORT=tls`. SIP
  then goes over TLS to the POP on 5061, with its certificate checked, and
  call audio is SRTP with keys exchanged inside that TLS (SDES,
  AES_CM_128_HMAC_SHA1_80). Packets that fail SRTP's check, or replay an old
  one, are dropped. Once encryption is on, VoIP.ms refuses plain SIP, so
  keep the two settings matched.
- **VoIP.ms audio (RTP)** uses one UDP port per call, from
  `SIPPYCUP_RTP_PORTS` (10000-10199). There are two ways to run it:
  - *Direct (default):* the server sends first, and VoIP.ms (NAT=yes)
    answers where that came from. Nothing to forward. With a public address,
    open the range in the firewall (UDP) so VoIP.ms's first packets get in.
  - *Behind Super Matrix:* make one public UDP bridge with **Ports** set to
    the size of the range, for example public 10000 with 19 ports leading to
    127.0.0.1:20000. Then set `SIPPYCUP_RTP_PORTS=20000-20018`,
    `SIPPYCUP_RTP_PUBLIC_PORT=10000` and `SIPPYCUP_PUBLIC_IP` to the
    server's public address. The RTP ports are then bound on loopback only;
    each call tells VoIP.ms the bridge's port for it, the server never sends
    first, and its replies go back through the bridge. If VoIP.ms waits for
    our audio before sending its own, such a call is silent both ways, so
    prefer direct wherever the server can reach the internet.
- **A silent call** shows in the log as "answered, but no audio from
  VoIP.ms", with the address we were sending to and how much we sent.
- **App audio (WebRTC)** goes to one UDP port on the server, 10200, shared
  by every call. Give it a public UDP bridge on the same port (or forward
  it), and set `SIPPYCUP_PUBLIC_IP`.
- **Changing networks mid-call** (Wi-Fi to cell): the app gives the call a new
  path with an ICE restart (`POST /v1/calls/:id/reconnect`), and the VoIP.ms
  side never drops. It tries for 30 seconds before giving up. When a call
  ends, the app's timeline of it (networks, drops, how long audio waited to
  be played) is in the log as "call audio at the app".
- **TURN is built in** (`media/turnserver`, modeled on uup-chat's), for apps
  on networks that block UDP. Set `SIPPYCUP_TURN_HOST` to turn it on. It
  listens on plain TCP (5349) behind a Super Matrix public TCP bridge with
  **Terminate TLS**, so apps reach it only as `turns:`. `/v1/rtc` gives each
  signed-in app a fresh 12-hour login, signed with the relay's secret, with
  an opaque username; nothing is stored. A relay may only reach this
  server's own audio port, so it isn't an open proxy.
- The app needs HTTPS (browsers allow the microphone only on HTTPS or
  localhost): put it behind Super Matrix or Caddy.

#### Behind Super Matrix, in short

| Bridge | Protocol | Public | Leads to |
| --- | --- | --- | --- |
| App and API | HTTPS route | `sippy.<domain>` | `127.0.0.1:8090` |
| App audio | UDP | 10200 | `127.0.0.1:10200` |
| TURN | TCP, Terminate TLS | 5349 | `127.0.0.1:5349` |

VoIP.ms's side needs no bridge: SIP goes out over TLS, and call audio goes
direct (above).

On Super Matrix's own box the bridges own the public ports, so sippy listens
elsewhere and announces theirs: `SIPPYCUP_WEBRTC_PORT=20200` with
`SIPPYCUP_WEBRTC_PUBLIC_PORT=10200`, and TURN on `SIPPYCUP_TURN_LISTEN=:15349`
(the bridges then lead to 127.0.0.1:20200 and :15349).

## Deploying

`nixosModules.default` (`services.sippycup`, see `nix/server.nix`): the sub
account, DID and password files, `sip.transport` (`"tls"` for encrypted SIP
and SRTP), plus optional `media.*` (RTP ports, `rtpPublicPort` for a Super
Matrix range, public IP, STUN, the built-in TURN relay) and `voipms.*` (API
user and password, webhook secret). More numbers go in `extraLines` (name, sub
account, DID and password file each). Secrets are only ever paths to files,
read through systemd credentials. `openFirewall` opens SIP, the WebRTC port
and (with TURN) the relay's TCP port.

## Layout

- `server/` — Go: gin, SQLite (goose migrations), sipgo, pion/webrtc.
  `voip/` is the SIP line (registration, texts, calls), `media/` the
  RTP ⇄ WebRTC bridge, `voipms/` the REST API, `api/` the app's API,
  WebSocket and the MMS webhook. `cmd/fake-voipms` is the stand-in.
- `app/` — React Native 0.81 + react-native-web (Vite), react-native-webrtc.
  `src/phone.ts` is the call engine; Android's call service and module are
  `android/app/src/main/java/com/sippycupapp/Call*.kt`.
- `release/` — signing and the guided APK release (`release/README.md`).
