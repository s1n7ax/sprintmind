# What runs in the container of a local server (compose.yaml, ADR 0023). The
# container keeps this package in a Nix profile: it installs the first version
# itself, and sprintmind-update replaces it, with the script that updates NixOS
# servers too (auto-deploy.sh).
{
  lib,
  pkgs,
  runtime,
  # The app.
  sprintmind,
  # The flake's git revision, which sprintmind-update compares with the latest.
  revision,
}:
let
  profile = "/nix/var/nix/profiles/sprintmind";
  dataDir = "/var/lib/sprintmind";
  # The process that runs now, for sprintmind-rebuild.
  pidFile = "/run/sprintmind/app.pid";
  openrouterKeyFile = "${dataDir}/openrouter-key";

  # The Config contract of docs/architecture.md, as module.nix has it for a
  # NixOS server; sprintmind-serve adds what the user set in .env.
  config = pkgs.writeText "sprintmind-config.json" (
    builtins.toJSON {
      # Docker cannot forward to the container's loopback. compose.yaml
      # publishes these two ports on the computer's own loopback only.
      listen = "0.0.0.0:7700";
      previewListen = "0.0.0.0:7702";
      mcpListen = "127.0.0.1:7701";
      publicURL = "http://localhost:7700";
      previewURL = "http://localhost:7702";
      inherit dataDir;
      # What fits the memory Docker Desktop gets on a laptop; Settings can
      # change it.
      maxParallelRuns = 3;
      runTimeoutMinutes = 120;
      claudeBin = lib.getExe runtime.claudePackage;
      piBin = lib.getExe pkgs.pi-coding-agent;
      inherit (runtime) piCursorExtension;
      bwrapBin = lib.getExe pkgs.bubblewrap;
      sandboxEnv = "${runtime.sandboxEnv runtime.sandboxPackages}";
      sandboxPaths = [ "/nix/store" ];
      mcpServers = lib.mapAttrs (_: s: s // { env = { }; }) runtime.mcpServers;
      browserMcpServers = lib.attrNames runtime.mcpServers;
      skillsSeedDir = "${sprintmind}/share/sprintmind/agent-config";
    }
  );

  # The accounts and Nix's settings of the container. In the image, these files
  # are links into the image's own /nix, which the volume hides: they lead
  # nowhere when the volume comes from another version of the image.
  # The ids stay the same in every container, because the data outlives it.
  buildUsers = map (n: {
    name = "nixbld${toString n}";
    uid = 30000 + n;
  }) (lib.range 1 32);
  passwd = pkgs.writeText "passwd" ''
    root:x:0:0:System administrator:/root:/bin/sh
    sprintmind:x:7700:7700:Sprintmind:${dataDir}:/bin/sh
    ${lib.concatMapStringsSep "\n" (
      u: "${u.name}:x:${toString u.uid}:30000:Nix build user:/var/empty:/bin/false"
    ) buildUsers}
    nobody:x:65534:65534:Unprivileged account:/var/empty:/bin/false
  '';
  group = pkgs.writeText "group" ''
    root:x:0:root
    sprintmind:x:7700:
    nixbld:x:30000:${lib.concatMapStringsSep "," (u: u.name) buildUsers}
    nobody:x:65534:nobody
  '';
  # Docker's container is no place for Nix's own build sandbox.
  nixConf = pkgs.writeText "nix.conf" ''
    build-users-group = nixbld
    sandbox = false
  '';

  # Runs a command under the AppArmor profile that Ubuntu has for Podman. Ubuntu
  # 24.04 and later let a program start a sandbox only under a profile that
  # allows it; this one does, and it restricts nothing (ADR 0024).
  underPodmanProfile = pkgs.writeShellScript "under-podman-profile" ''
    echo "exec podman" >/proc/self/attr/apparmor/exec && exec "$@"
  '';

  # Starts the app as its own user, without any capability. Where no agent's
  # sandbox starts that way, it tries again under Podman's profile.
  serve = pkgs.writeShellApplication {
    name = "sprintmind-serve";
    runtimeInputs = with pkgs; [
      coreutils
      jq
      util-linux
      git
      bubblewrap
    ];
    text = ''
      config=/run/sprintmind/config.json
      openrouter=""
      if [ -e ${openrouterKeyFile} ]; then
        openrouter=${openrouterKeyFile}
        chown sprintmind:sprintmind "$openrouter"
        chmod 0400 "$openrouter"
      fi
      jq --arg phone "''${SPRINTMIND_PHONE_HOST:-}" --arg openrouter "$openrouter" '
        if $phone != "" then .phonePreviewURL = "https://\($phone):7744" else . end
        | if $openrouter != "" then .openrouterKeyFile = $openrouter else . end
      ' ${config} >"$config"

      export HOME=${dataDir}
      # Agents get both. The image sets NIX_SSL_CERT_FILE, which wins over
      # SSL_CERT_FILE, to a path that does not exist in their sandbox.
      export SSL_CERT_FILE=${pkgs.cacert}/etc/ssl/certs/ca-bundle.crt
      export NIX_SSL_CERT_FILE=$SSL_CERT_FILE
      cd ${dataDir}
      umask 0027
      as_app=(setpriv --reuid sprintmind --regid sprintmind --init-groups --no-new-privs
        --inh-caps=-all --ambient-caps=-all --bounding-set=-all)

      sandbox_starts() { "$@" ${lib.getExe sprintmind} sandbox-check --config "$config"; }
      if ! said=$(sandbox_starts "''${as_app[@]}" 2>&1); then
        if sandbox_starts ${underPodmanProfile} "''${as_app[@]}" 2>/dev/null; then
          as_app=(${underPodmanProfile} "''${as_app[@]}")
        else
          # The app starts anyway: its runs then fail with the same text.
          printf '%s\n' "$said" >&2
        fi
      fi
      exec "''${as_app[@]}" ${lib.getExe sprintmind} serve --config "$config"
    '';
  };

  # Stands in for nixos-rebuild in auto-deploy.sh: a version of the app is a
  # generation of the profile, and activating one is restarting the app.
  rebuild = pkgs.writeShellApplication {
    name = "sprintmind-rebuild";
    runtimeInputs = with pkgs; [
      coreutils
      nix
    ];
    text = ''
      case "''${1:-} ''${2:-}" in
        "switch --flake")
          version=$("''${SPRINTMIND_DEPLOY_NIX:-nix}" build --no-link --print-out-paths "$3")
          nix-env --profile ${profile} --set "$version"
          ;;
        "switch --rollback")
          nix-env --profile ${profile} --rollback
          ;;
        *)
          echo "usage: sprintmind-rebuild switch --flake <flake> | switch --rollback" >&2
          exit 2
          ;;
      esac

      # sprintmind-container starts the new version once the app is gone.
      app=$(cat ${pidFile})
      kill -TERM "$app" 2>/dev/null || true
      for ((i = 0; i < 60; i++)); do
        kill -0 "$app" 2>/dev/null || exit 0
        sleep 1
      done
      kill -KILL "$app" || true
    '';
  };

  # Installs the latest version, if there is a new one.
  update = pkgs.writeShellApplication {
    name = "sprintmind-update";
    runtimeInputs = [
      pkgs.nix
      pkgs.util-linux
      rebuild
    ];
    text = ''
      # One update at a time: the user can start this script too.
      exec 9>/run/sprintmind/update.lock
      if ! flock --nonblock 9; then
        echo "an update is running already" >&2
        exit 0
      fi

      export SPRINTMIND_DEPLOY_FLAKE="''${SPRINTMIND_FLAKE:?SPRINTMIND_FLAKE must be set}#container"
      export SPRINTMIND_DEPLOY_SYSTEM_PROFILE=${profile}
      export SPRINTMIND_DEPLOY_STATE_DIR=/nix/var/sprintmind
      export SPRINTMIND_DEPLOY_TOKEN_FILE=${dataDir}/login-token
      export SPRINTMIND_DEPLOY_NIXOS_REBUILD=sprintmind-rebuild
      export SPRINTMIND_DEPLOY_NIXOS_VERSION=${pkgs.writeShellScript "sprintmind-revision" "cat ${profile}/share/sprintmind/revision"}
      export NIX_CONFIG="experimental-features = nix-command flakes"
      exec ${lib.getExe (runtime.autoDeploy sprintmind)}
    '';
  };

  # The container's main process, as root: it keeps the app running and looks
  # for a new version every 10 minutes.
  container = pkgs.writeShellApplication {
    name = "sprintmind-container";
    runtimeInputs = with pkgs; [
      coreutils
      util-linux
    ];
    text = ''
      # The volume can be older than the image, whose files link into /nix.
      mkdir -p /run/sprintmind /usr/bin /bin
      ln -sfn ${lib.getExe pkgs.bashInteractive} /bin/sh
      ln -sfn ${pkgs.coreutils}/bin/env /usr/bin/env
      install -D -m 0644 ${passwd} /etc/passwd
      install -D -m 0644 ${group} /etc/group
      install -D -m 0644 ${nixConf} /etc/nix/nix.conf
      # This script and its tools stay when newer versions replace it.
      ln -sfn "$(readlink -f ${profile})" /nix/var/nix/gcroots/sprintmind-container

      install -d -o sprintmind -g sprintmind -m 0750 ${dataDir}

      app=""
      stopping=""
      stop() {
        stopping=1
        if [ -n "$app" ]; then kill -TERM "$app" 2>/dev/null || true; fi
      }
      trap stop TERM INT

      (
        trap - TERM INT
        sleep 300
        while true; do
          # Only sprintmind-serve needs what compose.yaml adds.
          setpriv --inh-caps=-mac_override --bounding-set=-mac_override \
            ${profile}/bin/sprintmind-update || true
          sleep 600
        done
      ) &

      while [ -z "$stopping" ]; do
        ${profile}/bin/sprintmind-serve &
        app=$!
        echo "$app" >${pidFile}
        # A signal ends wait while the app is still stopping.
        while kill -0 "$app" 2>/dev/null; do wait "$app" || true; done
        app=""
        if [ -z "$stopping" ]; then
          echo "the app stopped; starting it again" >&2
          sleep 2
        fi
      done
    '';
  };
in
pkgs.buildEnv {
  name = "sprintmind-container";
  paths = [
    sprintmind
    serve
    rebuild
    update
    container
    (pkgs.writeTextDir "share/sprintmind/revision" revision)
  ];
}
