# NixOS VM test of a local server: the real compose.yaml in Docker. A VM has no
# internet, so it differs from a user's computer in three ways: the images are
# small ones made here, /nix is the VM's own with the app already installed in
# the profile, and new versions come from fakes instead of GitHub.
{
  pkgs,
  # The container's package for a git revision (flake.nix).
  containerFor,
}:
let
  inherit (pkgs) lib;

  profile = "/nix/var/nix/profiles/sprintmind";
  first = containerFor "rev-one";
  second = containerFor "rev-two";
  # A version whose app does not start.
  broken = pkgs.runCommand "sprintmind-container-broken" { } ''
    cp -r ${containerFor "rev-broken"} $out
    chmod -R u+w $out
    rm $out/bin/sprintmind-serve
    printf '#!${pkgs.runtimeShell}\nexit 1\n' > $out/bin/sprintmind-serve
    chmod +x $out/bin/sprintmind-serve
  '';

  # Answers like nix for one new version: the revision in /fake/state/rev, built
  # as the path in /fake/state/version.
  fakeNix = pkgs.writeShellScript "fake-nix" ''
    case "$1" in
      flake) echo "{\"revision\":\"$(cat /fake/state/rev)\",\"url\":\"path:/fake\"}" ;;
      build) cat /fake/state/version ;;
    esac
  '';
  # Nix's clean-up would delete the VM's own files: their roots are not
  # visible in the container.
  fakeNixStore = pkgs.writeShellScript "fake-nix-store" ''echo "nix-store $*" >> /fake/state/nix-store.log'';

  image =
    name: packages: etc: config:
    pkgs.dockerTools.buildImage {
      inherit name;
      tag = "test";
      copyToRoot = pkgs.runCommand "root" { } ''
        mkdir -p $out/bin $out/usr/bin $out/etc/nix $out/tmp $out/var/lib $out/run
        cd $out/etc
        ${etc}
      '';
      config = {
        Env = [
          "PATH=${lib.makeBinPath packages}"
          "SSL_CERT_FILE=${certificates}"
          "NIX_SSL_CERT_FILE=${certificates}"
        ];
      }
      // config;
    };
  # What the image nixos/nix sets. Agents' sandboxes do not have this file.
  certificates = "/nix/var/nix/profiles/default/etc/ssl/certs/ca-bundle.crt";
  accounts = ''
    echo 'root:x:0:0::/root:/bin/sh' > passwd
    echo 'root:x:0:' > group
  '';
  appPackages = [
    pkgs.bashInteractive
    pkgs.coreutils
    pkgs.nix
  ];
  appImage = image "app" appPackages accounts { };
  # Another version of nixos/nix on the same volume: these files link into its
  # own /nix, which the volume hides.
  newerImage = image "newer" appPackages ''
    for file in passwd group shadow nix/nix.conf; do
      ln -s /nix/store/hidden-base-system/etc/$file $file
    done
  '' { };
  phoneImage = image "phone" [ pkgs.caddy ] accounts {
    Env = [ "XDG_DATA_HOME=/data" ];
    Cmd = [
      (lib.getExe pkgs.caddy)
      "run"
      "--config"
      "/etc/caddy/Caddyfile"
    ];
  };

  # A build that needs nothing but Nix and its build users.
  smallBuild = pkgs.writeText "small-build.nix" ''
    derivation {
      name = "small-build";
      system = "${pkgs.stdenv.hostPlatform.system}";
      builder = "/bin/sh";
      args = [ "-c" "echo $UID > $out" ];
    }
  '';

  override = pkgs.writeText "compose.override.yaml" (
    builtins.toJSON {
      services.app = {
        image = "app:test";
        pull_policy = "never";
        volumes = [
          "/nix:/nix"
          "/fake:/fake"
        ];
      };
      services.phone = {
        image = "phone:test";
        pull_policy = "never";
        # Docker cannot load its own profile on NixOS, whose /etc/apparmor.d has
        # no tunables.
        security_opt = [ "apparmor=unconfined" ];
      };
    }
  );
in
pkgs.testers.runNixOSTest {
  name = "sprintmind-container";

  nodes.server = {
    virtualisation = {
      docker.enable = true;
      memorySize = 3072;
      diskSize = 8192;
      cores = 2;
      additionalPaths = [
        first
        second
        broken
      ];
    };
    # In the container, root may not remount the store to write to it; a
    # volume of its own is writable from the start.
    boot.nixStoreMountOpts = lib.mkForce [ ];
    environment.systemPackages = [
      pkgs.jq
    ];
    # Docker ignores every AppArmor profile where this file does not exist, as
    # on NixOS.
    systemd.tmpfiles.rules = [
      "L+ /sbin/apparmor_parser - - - - ${lib.getExe' pkgs.apparmor-parser "apparmor_parser"}"
    ];
    # Stand in for Ubuntu's limit on user namespaces, which this kernel does
    # not have: under "limited", bubblewrap gets a namespace but no rights in
    # it. "podman" is Ubuntu's own profile.
    security.apparmor = {
      enable = true;
      policies.limited.profile = ''
        abi <abi/4.0>,
        profile limited flags=(attach_disconnected) {
          allow all,
          change_profile -> podman,
          /nix/store/*/bin/bwrap pix -> &limited_bwrap,
        }
        profile limited_bwrap flags=(attach_disconnected) {
          allow all,
          deny capability,
        }
      '';
      policies.podman.profile = ''
        abi <abi/4.0>,
        profile podman flags=(unconfined) {
          userns,
        }
      '';
    };
  };

  nodes.client.environment.systemPackages = [ pkgs.curl ];

  testScript = ''
    import json

    app = "http://localhost:7700"
    compose = "cd /srv/sprintmind && docker compose"

    # Without the redirect, exec reads the test driver's console, and a command
    # with a timeout runs in the background, where that read stops it for good.
    def inside(command, options=""):
        return f"{compose} exec -T {options} app {command} </dev/null"

    def healthy():
        server.wait_until_succeeds("docker inspect -f '{{.State.Health.Status}}' sprintmind-app-1 | grep -qx healthy", timeout=180)
        server.wait_until_succeeds(f"curl -fsS {app}/healthz", timeout=60)

    def api(path, options=""):
        token = server.succeed(inside("cat /var/lib/sprintmind/login-token")).strip()
        return f"curl -sS -H 'Authorization: Bearer {token}' -H 'X-Requested-With: sprintmind' -H 'Content-Type: application/json' {options} {app}{path}"

    def state():
        return json.loads(server.succeed(api("/api/state")))

    def update(rev, version):
        server.succeed(f"echo {rev} > /fake/state/rev; echo {version} > /fake/state/version")
        env = "-e SPRINTMIND_DEPLOY_NIX=${fakeNix} -e SPRINTMIND_DEPLOY_NIX_STORE=${fakeNixStore} -e SPRINTMIND_DEPLOY_HEALTH_RETRIES=10 -e SPRINTMIND_DEPLOY_HEALTH_DELAY=2 -e SPRINTMIND_DEPLOY_POLL_SECS=1"
        code, out = server.execute(inside("${profile}/bin/sprintmind-update", env) + " 2>&1", timeout=300)
        print(out)
        return code, out

    # The AppArmor profile the app runs under.
    def profile_of_app():
        return server.succeed(inside("sh -c 'cat /proc/$(cat /run/sprintmind/app.pid)/attr/apparmor/current'")).strip()

    probe = "${
      import ./bwrap-probe.nix { inherit pkgs; }
    } /run/sprintmind/config.json /var/lib/sprintmind"
    probe_options = "-u sprintmind -e PATH=${lib.makeBinPath [ pkgs.bubblewrap ]}"

    def revision():
        return server.succeed("cat ${profile}/share/sprintmind/revision").strip()

    start_all()
    server.wait_for_unit("docker.service")
    client.wait_for_unit("multi-user.target")
    server.succeed(
        "docker load < ${appImage}",
        "docker load < ${newerImage}",
        "docker load < ${phoneImage}",
        "mkdir -p /srv/sprintmind /fake/state",
        "cp ${../../compose.yaml} /srv/sprintmind/compose.yaml",
        "cp ${override} /srv/sprintmind/compose.override.yaml",
        "nix-env --profile ${profile} --set ${first}",
    )

    with subtest("docker compose up starts the app, which asks for the login token"):
        server.succeed(f"{compose} up -d")
        healthy()
        assert server.succeed(f"curl -s -o /dev/null -w '%{{http_code}}' {app}/api/state") == "401"
        assert state()["settings"]["platforms"] == ["claude", "chatgpt", "cursor", "openrouter"]

    with subtest("the app has a user of its own and no capability"):
        server.succeed(inside("sh -c 'cat /proc/$(cat /run/sprintmind/app.pid)/status' > /tmp/status"))
        status = dict(l.split(":\t", 1) for l in server.succeed("cat /tmp/status").splitlines() if ":\t" in l)
        assert status["Uid"].split() == ["7700"] * 4, status["Uid"]
        for caps in ("CapInh", "CapPrm", "CapEff", "CapBnd", "CapAmb"):
            assert int(status[caps], 16) == 0, f"{caps} {status[caps]}"
        assert status["NoNewPrivs"] == "1"
        assert profile_of_app() != "podman (unconfined)"

    with subtest("agents find the public certificates"):
        environ = server.succeed(inside("sh -c 'cat /proc/$(cat /run/sprintmind/app.pid)/environ'", "-u sprintmind")).split("\0")
        files = [v.split("=", 1)[1] for v in environ if v.startswith(("SSL_CERT_FILE=", "NIX_SSL_CERT_FILE="))]
        assert len(files) == 2 and all(f.startswith("/nix/store/") for f in files), files
        server.succeed(*(f"test -s {f}" for f in files))

    with subtest("an agent's sandbox works in the container, with a browser in it"):
        server.succeed(inside(probe, probe_options))

    with subtest("where the kernel limits user namespaces, the app starts under the podman profile"):
        server.succeed(f"sed -i s/apparmor=unconfined/apparmor=limited/ /srv/sprintmind/compose.yaml && {compose} up -d")
        healthy()
        assert profile_of_app() == "podman (unconfined)", profile_of_app()
        server.fail(inside(probe, probe_options))
        server.succeed(inside(f"/bin/sh -c 'echo exec podman > /proc/self/attr/apparmor/exec && exec {probe}'", probe_options))
        assert "cannot start" not in server.succeed(f"{compose} logs app")

    with subtest("where that does not help either, the log says what to do"):
        server.succeed("echo -n podman > /sys/kernel/security/apparmor/.remove", f"{compose} restart app")
        healthy()
        said = server.succeed(f"{compose} logs app")
        assert "the sandbox every agent runs in cannot start" in said and "sudo sysctl -w" in said, said
        server.succeed(f"sed -i s/apparmor=limited/apparmor=unconfined/ /srv/sprintmind/compose.yaml && {compose} up -d")
        healthy()

    with subtest("no other computer reaches the app while phone access is off"):
        client.succeed("ping -c1 -W5 server")
        for port in (7700, 7701, 7702, 7743, 7744):
            client.fail(f"curl -ksS --max-time 5 http://server:{port}/healthz")

    with subtest("the app comes back after it is killed, after Docker restarts, and in a new container"):
        server.succeed(api("/api/settings", "-f -X PUT -d '{\"dailyCapUsd\": 7}'"))
        for stop in (inside("sh -c 'kill -9 $(cat /run/sprintmind/app.pid)'"), "systemctl restart docker", f"{compose} down && {compose} up -d"):
            server.succeed(stop)
            server.wait_until_succeeds(f"curl -fsS {app}/healthz", timeout=60)
            assert state()["settings"]["dailyCapUsd"] == 7, stop

    with subtest("a compose.yaml with another base image keeps the board, and Nix can build"):
        server.succeed(f"sed -i s/app:test/newer:test/ /srv/sprintmind/compose.override.yaml && {compose} up -d")
        healthy()
        assert server.succeed("docker inspect -f '{{.Config.Image}}' sprintmind-app-1").strip() == "newer:test"
        assert state()["settings"]["dailyCapUsd"] == 7
        uid = int(server.succeed(inside("sh -c 'cat $(nix-build --no-out-link --option substitute false ${smallBuild})'")))
        assert 30001 <= uid <= 30032, uid

    # These run on the other base image.
    with subtest("a new version is installed"):
        code, out = update("rev-one", "${first}")
        assert code == 0 and "up to date" in out
        code, out = update("rev-two", "${second}")
        assert code == 0 and "deployed rev-two" in out
        assert revision() == "rev-two"

    with subtest("a version that does not start is rolled back, and the user is told once"):
        code, out = update("rev-broken", "${broken}")
        assert code == 1 and "app healthy after rollback" in out
        assert revision() == "rev-two"
        code, out = update("rev-broken", "${broken}")
        assert code == 0 and "skipping rev-broken" in out
        told = server.succeed(f"{compose} logs app").count("Version rev-bro did not pass its health check")
        assert told == 1, told

    with subtest("only the AI services switched on in Settings can be used, also after a restart"):
        server.succeed(api("/api/settings", "-f -X PUT -d '{\"platforms\": [\"chatgpt\", \"cursor\"]}'"))
        server.succeed(f"{compose} restart app")
        healthy()
        st = state()
        assert st["settings"]["platforms"] == ["chatgpt", "cursor"]
        assert list(st["models"]) == ["pi"] and all(m.startswith(("chatgpt/", "cursor/")) for m in st["models"]["pi"]), st["models"]
        refused = server.succeed(api("/api/accounts", "-d '{\"label\": \"a\", \"token\": \"b\"}'"))
        assert "may not use Claude" in refused, refused

    with subtest("phone access serves the app over HTTPS on the local network"):
        server.succeed(f"printf 'COMPOSE_PROFILES=phone\\nSPRINTMIND_PHONE_HOST=server\\n' >> /srv/sprintmind/.env && {compose} up -d")
        healthy()
        server.wait_until_succeeds(f"{compose} cp phone:/data/caddy/pki/authorities/local/root.crt /tmp/root.crt", timeout=60)
        root = server.succeed("cat /tmp/root.crt")
        client.succeed(f"cat > /tmp/root.crt <<'EOF'\n{root}\nEOF")
        client.wait_until_succeeds("curl -fsS --cacert /tmp/root.crt https://server:7743/healthz", timeout=60)
        code = client.succeed("curl -sS --cacert /tmp/root.crt -o /dev/null -w '%{http_code}' https://server:7743/api/state")
        assert code == "401", code
        assert state()["previewUrls"] == ["http://localhost:7702", "https://server:7744"]
        # The app itself stays on this computer.
        client.fail("curl -sS --max-time 5 http://server:7700/healthz")
  '';
}
