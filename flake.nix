{
  description = "sippy-cup: a VoIP.ms line on your own server, with a web + sideloaded Android app. Dev shell + NixOS module";

  inputs = {
    nixpkgs.url = "github:nixos/nixpkgs/nixos-26.05";
    flake-utils.url = "github:numtide/flake-utils";
  };

  outputs = { self, nixpkgs, flake-utils }:
    let
      perSystem = flake-utils.lib.eachDefaultSystem (system:
        let
          pkgs = nixpkgs.legacyPackages.${system};

          # The repo root is $PWD when a script starts, so run these from the
          # repo root (`cd sippy-cup && nix develop`).
          repoRoot = "$root";
          script = name: text: pkgs.writeShellScriptBin name (''
            root="$PWD"
          '' + text);
          dataDir = "${repoRoot}/.data";
          port = "8090";
          # SIP settings come from .env at the repo root (see .env.example),
          # so the sub account password never lands in this file or the store.
          devEnv = ''
            if [ -f "${repoRoot}/.env" ]; then
              set -a; . "${repoRoot}/.env"; set +a
            fi
            export SIPPYCUP_HTTP_ADDR="''${SIPPYCUP_HTTP_ADDR:-127.0.0.1:${port}}"
            export SIPPYCUP_DATA_DIR="${dataDir}"
            export SIPPYCUP_ROOT_PASSWORD="''${SIPPYCUP_ROOT_PASSWORD:-sippycup}"
            if [ -d "${repoRoot}/app/dist" ]; then
              export SIPPYCUP_STATIC_DIR="${repoRoot}/app/dist"
            fi
          '';

          db-reset = script "db-reset" ''
            set -e
            rm -rf "${dataDir}"
            echo "removed ${dataDir} (a fresh database is created on next start)"
          '';

          # foreground, hot-reload via air (see server/.air.toml)
          run-sippycup = script "run-sippycup" ''
            set -e
            mkdir -p "${dataDir}"
            ${devEnv}
            if [ "''${SIPPYCUP_FAKE:-}" = 1 ]; then
              # Against run-fake-voipms instead of the real account.
              export SIPPYCUP_SIP_SERVER=127.0.0.1 SIPPYCUP_SIP_PORT=15060 SIPPYCUP_SIP_USER=fake \
                SIPPYCUP_SIP_PASSWORD=fake SIPPYCUP_DID=+15185953475 SIPPYCUP_SIP_LISTEN=127.0.0.1:15062
              echo "using fake VoIP.ms on 127.0.0.1:15060"
            fi
            cd "${repoRoot}/server"
            exec ${pkgs.air}/bin/air
          '';

          # A stand-in VoIP.ms (server/cmd/fake-voipms): rings you, answers
          # your calls with a tone. Drive it with curl; see its comment.
          run-fake-voipms = script "run-fake-voipms" ''
            set -e
            cd "${repoRoot}/server"
            exec ${pkgs.go}/bin/go run ./cmd/fake-voipms "$@"
          '';

          run-app-web = script "run-app-web" ''
            set -e
            cd "${repoRoot}/app"
            exec ${pkgs.nodejs_22}/bin/npm run web
          '';

          run-app-web-build = script "run-app-web-build" ''
            set -e
            cd "${repoRoot}/app"
            exec ${pkgs.nodejs_22}/bin/npm run build:web
          '';

          # Needs the system-wide Android SDK already on PATH; nothing
          # Android-related is added to this flake on purpose.
          run-app-android = script "run-app-android" ''
            set -e
            cd "${repoRoot}/app"
            exec ${pkgs.nodejs_22}/bin/npm run android
          '';

          run-tests = script "run-tests" ''
            set -e
            (cd "${repoRoot}/server" && ${pkgs.go}/bin/go vet ./... && ${pkgs.go}/bin/go test ./...)
            (cd "${repoRoot}/app" && ${pkgs.nodejs_22}/bin/npm run typecheck)
          '';

          printHelp = ''
            echo "sippy-cup dev shell"
            echo "  run-sippycup      # the server with hot reload on localhost:${port} (SIP settings from .env)"
            echo "  run-app-web       # the app's web target via Vite on :5173"
            echo "  run-app-web-build # builds app/dist, which the dev server then serves"
            echo "  run-app-android   # the sideload debug build on a device/emulator (needs the system Android SDK)"
            echo "  run-fake-voipms   # a stand-in VoIP.ms; then SIPPYCUP_FAKE=1 run-sippycup, and"
            echo "                    #   curl -X POST 'localhost:15080/ring?from=5185550123' to ring the app"
            echo "  run-tests         # server vet + tests, app typecheck"
            echo "  db-reset          # delete the local database"
            echo "  dev-help          # re-print this list"
            echo "dev root password: \$SIPPYCUP_ROOT_PASSWORD or 'sippycup'"
          '';

          dev-help = pkgs.writeShellScriptBin "dev-help" printHelp;
        in
        {
          devShells.default = pkgs.mkShell {
            buildInputs = [
              pkgs.go
              pkgs.gopls
              pkgs.air
              pkgs.sqlite
              pkgs.nodejs_22
              pkgs.watchman
              pkgs.sngrep # watch the SIP traffic: sudo sngrep port 5062
              db-reset
              run-sippycup
              run-fake-voipms
              run-app-web
              run-app-web-build
              run-app-android
              run-tests
              dev-help
            ];
            shellHook = printHelp;
          };
        }
      );

      # No buildGoModule package on purpose, the same tradeoff as
      # super-matrix: the module builds from source in an activation script
      # instead of keeping a vendorHash (or npmDepsHash) in sync by hand.
      nixosModules = rec {
        server = import ./nix/server.nix { inherit self; };
        default = server;
      };
    in
    perSystem // { inherit nixosModules; };
}
