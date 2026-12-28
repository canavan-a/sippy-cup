# NixOS module for the sippy-cup server: services.sippycup.
#
# Built by an activation script rather than buildGoModule, the same tradeoff
# as super-matrix: no vendorHash to keep in sync. It rebuilds from
# ${self}/server on every activation and only restarts the service when the
# binary changed (a restart drops the SIP registration for a moment).
{ self }:
{ config, lib, pkgs, ... }:
let
  cfg = config.services.sippycup;
  stateDir = "/var/lib/sippycup";
  serverBin = "${stateDir}/bin/sippycup-server";
  goCache = "/var/cache/sippycup-go";
  npmCache = "/var/cache/sippycup-npm";
  webDir = "${stateDir}/web";
  portOf = a: lib.toInt (lib.last (lib.splitString ":" a));
  # extraLines as lines 2, 3, ...: { n, line } (sip is line 1).
  extraLines = lib.imap0 (i: line: { n = i + 2; inherit line; }) cfg.extraLines;
in
{
  options.services.sippycup = {
    enable = lib.mkEnableOption "the sippy-cup VoIP.ms line server";

    httpAddr = lib.mkOption {
      type = lib.types.str;
      default = "127.0.0.1:8090";
      description = "The API and web app (plain HTTP: put a TLS proxy such as Caddy in front).";
    };

    rootPasswordFile = lib.mkOption {
      type = lib.types.str;
      example = "/run/secrets/sippycup-root";
      description = ''
        File holding the app's sign-in password. Passed via LoadCredential:
        give a runtime path as a string, not a Nix path literal (which would
        copy it into the store).
      '';
    };

    sip = {
      name = lib.mkOption {
        type = lib.types.nullOr lib.types.str;
        default = null;
        example = "Home";
        description = "What the app calls this number, to tell it from the extraLines.";
      };
      server = lib.mkOption {
        type = lib.types.str;
        default = "newyork3.voip.ms";
        description = "The VoIP.ms POP. Must match the POP set on the DID in the portal.";
      };
      user = lib.mkOption {
        type = lib.types.str;
        example = "592487_monkey";
        description = "The VoIP.ms sub account.";
      };
      passwordFile = lib.mkOption {
        type = lib.types.str;
        example = "/run/secrets/sippycup-sip";
        description = "File holding the sub account's SIP password (runtime path, as a string).";
      };
      did = lib.mkOption {
        type = lib.types.str;
        example = "+15185953475";
        description = "The number (DID) routed to the sub account.";
      };
      listen = lib.mkOption {
        type = lib.types.str;
        default = "0.0.0.0:5062";
        description = ''
          Local UDP address for SIP. Nothing needs to be forwarded to it: the
          server registers out to VoIP.ms and keeps the NAT mapping open.
        '';
      };
      transport = lib.mkOption {
        type = lib.types.enum [ "udp" "tls" ];
        default = "udp";
        description = ''
          "tls" for a sub account with Encrypted SIP Traffic on: SIP over TLS to
          the POP on 5061 (its certificate checked), and SRTP for call audio.
          VoIP.ms then refuses plain SIP and RTP.
        '';
      };
    };

    extraLines = lib.mkOption {
      default = [ ];
      description = ''
        More numbers, up to 8. Each needs its own VoIP.ms sub account, with the
        DID's routing, SMS and caller ID pointed at it in the portal. The SIP
        server and transport are those of `sip`, and each line listens on the
        next port up from sip.listen. Line numbers follow the list's order.
      '';
      type = lib.types.listOf (lib.types.submodule {
        options = {
          name = lib.mkOption {
            type = lib.types.str;
            example = "Work";
            description = "What the app calls this number.";
          };
          user = lib.mkOption {
            type = lib.types.str;
            example = "592487_work";
            description = "The VoIP.ms sub account.";
          };
          passwordFile = lib.mkOption {
            type = lib.types.str;
            example = "/run/secrets/sippycup-sip-work";
            description = "File holding the sub account's SIP password (runtime path, as a string).";
          };
          did = lib.mkOption {
            type = lib.types.str;
            example = "+15185550100";
            description = "The number (DID) routed to the sub account.";
          };
        };
      });
    };

    media = {
      rtpPorts = lib.mkOption {
        type = lib.types.str;
        default = "10000-10199";
        description = ''
          UDP range for call audio to and from VoIP.ms. The server sends
          first and VoIP.ms (NAT=yes) answers to where it came from, so
          nothing has to be forwarded; with a public address, opening the
          range in the firewall lets VoIP.ms's first packets in too.
        '';
      };
      rtpPublicPort = lib.mkOption {
        type = lib.types.nullOr lib.types.port;
        default = null;
        example = 10000;
        description = ''
          Put VoIP.ms's call audio behind Super Matrix too: the first port of a
          public UDP bridge range (Ports = the size of rtpPorts) that leads to
          rtpPorts on this machine. rtpPorts are then bound on 127.0.0.1 only,
          and calls announce publicIP and the bridge's port. Needs publicIP.
          The server can't send first through a bridge: a call where VoIP.ms
          waits for our audio stays silent. Prefer rtpPorts on their own.
        '';
      };
      webrtcPort = lib.mkOption {
        type = lib.types.port;
        default = 10200;
        description = ''
          The one UDP port for call audio to and from the apps (WebRTC); every
          call shares it. Behind Super Matrix, give it a public UDP bridge on
          the same port, and set publicIP to the bridge's address.
          openFirewall opens it.
        '';
      };
      webrtcPublicPort = lib.mkOption {
        type = lib.types.nullOr lib.types.port;
        default = null;
        example = 10200;
        description = ''
          The port apps reach webrtcPort at on publicIP, when it differs: with
          sippy on Super Matrix's own box, its public UDP bridge owns that
          port and leads to webrtcPort on loopback. Needs publicIP.
        '';
      };
      publicIP = lib.mkOption {
        type = lib.types.nullOr lib.types.str;
        default = null;
        description = "Public IP where webrtcPort is reachable (Super Matrix's bridge, or 1:1 NAT). Required for the TURN relay.";
      };
      stun = lib.mkOption {
        type = lib.types.str;
        default = "stun:stun.l.google.com:19302";
        description = "STUN servers, comma-separated (\"none\" for none).";
      };
      turn = {
        host = lib.mkOption {
          type = lib.types.nullOr lib.types.str;
          default = null;
          example = "turn.example.com";
          description = ''
            Turns on the built-in TURN relay, for apps on networks that block
            UDP. This is the DNS name where TLS ends (Super Matrix's TLS
            bridge); apps dial turns:host:port. The relay itself is plain TCP
            on listenPort, relays only to this server's own audio port, and
            takes only the short-lived logins /v1/rtc gives signed-in apps.
          '';
        };
        port = lib.mkOption {
          type = lib.types.port;
          default = 5349;
          description = "The TLS port apps dial on host (the bridge's).";
        };
        listenPort = lib.mkOption {
          type = lib.types.port;
          default = 5349;
          description = "Where the plain TCP relay listens, for the bridge to forward to. openFirewall opens it.";
        };
        secretFile = lib.mkOption {
          type = lib.types.nullOr lib.types.path;
          default = null;
          description = "Optional file with the secret that signs TURN logins (16+ characters). Without it, a random one each start.";
        };
      };
    };

    voipms = {
      apiUser = lib.mkOption {
        type = lib.types.nullOr lib.types.str;
        default = null;
        description = ''
          VoIP.ms account email, for the REST API (sending picture messages).
          Enable the API in the portal and allow the server's IP.
        '';
      };
      apiUserFile = lib.mkOption {
        type = lib.types.nullOr lib.types.path;
        default = null;
        description = "File holding the API user (the VoIP.ms account email), in place of apiUser: keeps the email out of a public config.";
      };
      apiPasswordFile = lib.mkOption {
        type = lib.types.nullOr lib.types.path;
        default = null;
        description = "File holding the VoIP.ms API password (not the portal password).";
      };
      webhookSecretFile = lib.mkOption {
        type = lib.types.nullOr lib.types.path;
        default = null;
        description = ''
          File holding the secret (16+ characters) that ends the DID's
          webhook URL, for receiving picture messages:
          https://<host>/v1/hook/voipms/<secret>?to={TO}&from={FROM}&message={MESSAGE}&id={ID}&date={TIMESTAMP}&media={MEDIA}
        '';
      };
    };

    web.enable = lib.mkOption {
      type = lib.types.bool;
      default = true;
      description = "Build the web app and serve it next to the API.";
    };

    openFirewall = lib.mkOption {
      type = lib.types.bool;
      default = false;
      description = ''
        Open the SIP UDP port, the WebRTC UDP port, and (with TURN) the TURN
        relay's TCP port, for Super Matrix's bridges to reach.
      '';
    };
  };

  config = lib.mkIf cfg.enable {
    users.users.sippycup = {
      isSystemUser = true;
      group = "sippycup";
      home = stateDir;
    };
    users.groups.sippycup = { };

    systemd.tmpfiles.rules = [
      "d ${stateDir} 0750 sippycup sippycup -"
      "d ${stateDir}/data 0750 sippycup sippycup -"
      "d ${stateDir}/bin 0755 root root -"
      "d ${goCache} 0755 root root -"
    ] ++ lib.optionals cfg.web.enable [
      "d ${npmCache} 0755 root root -"
    ];

    networking.firewall.allowedUDPPorts = lib.mkIf cfg.openFirewall
      ([ (portOf cfg.sip.listen) cfg.media.webrtcPort ] ++ map (l: portOf cfg.sip.listen + l.n - 1) extraLines);
    networking.firewall.allowedTCPPorts = lib.mkIf (cfg.openFirewall && cfg.media.turn.host != null) [ cfg.media.turn.listenPort ];

    assertions = [{
      assertion = lib.length cfg.extraLines <= 8;
      message = "services.sippycup.extraLines: the server takes 9 lines in all, so at most 8 here.";
    } {
      assertion = cfg.media.turn.host == null || cfg.media.publicIP != null;
      message = "services.sippycup.media.turn.host needs media.publicIP: the relay may only reach this server's audio port there.";
    } {
      assertion = cfg.media.webrtcPublicPort == null || cfg.media.publicIP != null;
      message = "services.sippycup.media.webrtcPublicPort needs media.publicIP.";
    } {
      assertion = cfg.media.rtpPublicPort == null || cfg.media.publicIP != null;
      message = "services.sippycup.media.rtpPublicPort needs media.publicIP: the bridge's address, given to VoIP.ms for call audio.";
    }];

    system.activationScripts.sippycupBuild = {
      deps = [ ];
      text = ''
        export PATH=${pkgs.go}/bin:${pkgs.bash}/bin:${pkgs.nodejs_22}/bin:$PATH
        export HOME=${goCache}
        export GOCACHE=${goCache}/build
        export GOPATH=${goCache}/path
        # modernc sqlite is pure Go; no C toolchain needed.
        export CGO_ENABLED=0
        mkdir -p ${stateDir}/bin ${goCache}
        cd ${self}/server
        changed=0
        ${pkgs.go}/bin/go build -trimpath -buildvcs=false -o ${serverBin}.new ./cmd/sippycup-server
        if ${pkgs.diffutils}/bin/cmp -s ${serverBin}.new ${serverBin}; then
          rm -f ${serverBin}.new
        else
          mv -f ${serverBin}.new ${serverBin}
          changed=1
        fi
      '' + lib.optionalString cfg.web.enable ''
        # ${self}/app is read-only and npm ci writes into it: build a copy.
        export npm_config_cache=${npmCache}
        appBuild=${stateDir}/app-build
        rm -rf "$appBuild"
        mkdir -p "$appBuild"
        cp -r ${self}/app/. "$appBuild"/
        chmod -R u+w "$appBuild"
        cd "$appBuild"
        ${pkgs.nodejs_22}/bin/npm ci
        ${pkgs.nodejs_22}/bin/npm run build:web
        if ! ${pkgs.diffutils}/bin/diff -rq dist ${webDir} >/dev/null 2>&1; then
          rm -rf ${webDir}.new
          cp -r dist ${webDir}.new
          chown -R sippycup:sippycup ${webDir}.new
          rm -rf ${webDir}
          mv -f ${webDir}.new ${webDir}
        fi
      '' + ''
        if [ "$changed" = 1 ]; then
          ${pkgs.systemd}/bin/systemctl try-restart sippycup.service || true
        fi
      '';
    };

    systemd.services.sippycup = {
      description = "sippy-cup server";
      after = [ "network-online.target" ];
      wants = [ "network-online.target" ];
      wantedBy = [ "multi-user.target" ];
      environment = {
        SIPPYCUP_HTTP_ADDR = cfg.httpAddr;
        SIPPYCUP_DATA_DIR = "${stateDir}/data";
        SIPPYCUP_ROOT_PASSWORD_FILE = "%d/root-password";
        SIPPYCUP_SIP_SERVER = cfg.sip.server;
        SIPPYCUP_SIP_USER = cfg.sip.user;
        SIPPYCUP_SIP_PASSWORD_FILE = "%d/sip-password";
        SIPPYCUP_DID = cfg.sip.did;
        SIPPYCUP_SIP_LISTEN = cfg.sip.listen;
        SIPPYCUP_SIP_TRANSPORT = cfg.sip.transport;
        SIPPYCUP_RTP_PORTS = cfg.media.rtpPorts;
        SIPPYCUP_WEBRTC_PORT = toString cfg.media.webrtcPort;
        SIPPYCUP_STUN = cfg.media.stun;
      } // lib.optionalAttrs (cfg.sip.name != null) {
        SIPPYCUP_LINE1_NAME = cfg.sip.name;
      } // lib.mergeAttrsList (map ({ n, line }: {
        "SIPPYCUP_LINE${toString n}_NAME" = line.name;
        "SIPPYCUP_LINE${toString n}_DID" = line.did;
        "SIPPYCUP_LINE${toString n}_SIP_USER" = line.user;
        "SIPPYCUP_LINE${toString n}_SIP_PASSWORD_FILE" = "%d/sip-password-${toString n}";
      }) extraLines) // lib.optionalAttrs (cfg.media.publicIP != null) {
        SIPPYCUP_PUBLIC_IP = cfg.media.publicIP;
      } // lib.optionalAttrs (cfg.media.webrtcPublicPort != null) {
        SIPPYCUP_WEBRTC_PUBLIC_PORT = toString cfg.media.webrtcPublicPort;
      } // lib.optionalAttrs (cfg.media.rtpPublicPort != null) {
        SIPPYCUP_RTP_PUBLIC_PORT = toString cfg.media.rtpPublicPort;
      } // lib.optionalAttrs (cfg.media.turn.host != null) {
        SIPPYCUP_TURN_HOST = cfg.media.turn.host;
        SIPPYCUP_TURN_PORT = toString cfg.media.turn.port;
        SIPPYCUP_TURN_LISTEN = ":${toString cfg.media.turn.listenPort}";
      } // lib.optionalAttrs (cfg.media.turn.secretFile != null) {
        SIPPYCUP_TURN_SECRET_FILE = "%d/turn-secret";
      } // lib.optionalAttrs (cfg.voipms.apiUser != null) {
        SIPPYCUP_API_USER = cfg.voipms.apiUser;
      } // lib.optionalAttrs (cfg.voipms.apiUserFile != null) {
        SIPPYCUP_API_USER_FILE = "%d/api-user";
      } // lib.optionalAttrs (cfg.voipms.apiPasswordFile != null) {
        SIPPYCUP_API_PASSWORD_FILE = "%d/api-password";
      } // lib.optionalAttrs (cfg.voipms.webhookSecretFile != null) {
        SIPPYCUP_WEBHOOK_SECRET_FILE = "%d/webhook-secret";
      } // lib.optionalAttrs cfg.web.enable {
        SIPPYCUP_STATIC_DIR = webDir;
      };
      serviceConfig = {
        ExecStart = serverBin;
        Restart = "always";
        RestartSec = 2;
        User = "sippycup";
        Group = "sippycup";
        LoadCredential = [
          "root-password:${cfg.rootPasswordFile}"
          "sip-password:${cfg.sip.passwordFile}"
        ]
        ++ map ({ n, line }: "sip-password-${toString n}:${line.passwordFile}") extraLines
        ++ lib.optional (cfg.media.turn.secretFile != null) "turn-secret:${cfg.media.turn.secretFile}"
        ++ lib.optional (cfg.voipms.apiUserFile != null) "api-user:${cfg.voipms.apiUserFile}"
        ++ lib.optional (cfg.voipms.apiPasswordFile != null) "api-password:${cfg.voipms.apiPasswordFile}"
        ++ lib.optional (cfg.voipms.webhookSecretFile != null) "webhook-secret:${cfg.voipms.webhookSecretFile}";
        NoNewPrivileges = true;
        PrivateTmp = true;
        ProtectSystem = "strict";
        ProtectHome = true;
        ReadWritePaths = [ "${stateDir}/data" ];
        ProtectKernelTunables = true;
        ProtectKernelModules = true;
        ProtectControlGroups = true;
        RestrictSUIDSGID = true;
        LockPersonality = true;
        MemoryDenyWriteExecute = true;
        # AF_NETLINK: WebRTC (pion) lists the network interfaces for ICE.
        RestrictAddressFamilies = [ "AF_INET" "AF_INET6" "AF_UNIX" "AF_NETLINK" ];
        UMask = "0077";
      };
    };
  };
}
