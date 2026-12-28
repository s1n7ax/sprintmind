# What a server runs next to the app: the agents, their tools, and the script
# that updates the app. NixOS servers (module.nix) and the container of a local
# server (container.nix) take it from here, so both have the same.
{
  lib,
  pkgs,
  nixpkgs-claude,
}:
let
  # Claude Code built from the pinned nixpkgs master manifest (the
  # nixpkgs-claude flake input) with this nixpkgs' dependencies, used only
  # while it is newer than the channel's. Once nixos-unstable catches up,
  # the channel's claude-code is the default again with no change here.
  claudeManifest = lib.importJSON "${nixpkgs-claude}/pkgs/by-name/cl/claude-code/manifest.zst.json";
in
{
  claudePackage =
    if lib.versionOlder pkgs.claude-code.version claudeManifest.version then
      pkgs.claude-code.override { manifest = claudeManifest; }
    else
      pkgs.claude-code;

  # The folder pi loads for a run on Cursor.
  piCursorExtension = "${pkgs.callPackage ./pi-cursor-sdk { }}/lib/node_modules/pi-cursor-sdk";

  mcpServers.playwright = {
    # The nixpkgs wrapper pins PLAYWRIGHT_BROWSERS_PATH to
    # playwright-driver.browsers and defaults to chromium.
    command = lib.getExe pkgs.playwright-mcp;
    args = [
      "--headless"
      "--browser"
      "chromium"
    ];
  };

  # Packages on the sandbox PATH.
  sandboxPackages = with pkgs; [
    bashInteractive
    coreutils
    findutils
    diffutils
    gnugrep
    gnused
    gawk
    gnutar
    gzip
    xz
    unzip
    which
    file
    less
    procps
    git
    openssh
    curl
    jq
    cacert
    nodejs
    gnumake
    gcc
    ripgrep
    fd
    python3
    # uvx starts Python MCP servers added in Settings, as npx does Node ones.
    uv
    go
  ];

  # One tree of the given packages. It is bound read-only (it lives in
  # /nix/store), and its bin/ is the sandbox PATH.
  sandboxEnv =
    packages:
    pkgs.buildEnv {
      name = "sprintmind-sandbox-env";
      paths = packages;
      pathsToLink = [
        "/bin"
        "/share"
        "/etc"
        "/lib"
      ];
      ignoreCollisions = true;
    };

  # The script that installs new versions of the app, for the given app package.
  autoDeploy =
    sprintmind:
    pkgs.writeShellApplication {
      name = "sprintmind-auto-deploy";
      runtimeInputs = [
        pkgs.curl
        pkgs.jq
        pkgs.coreutils
        sprintmind
      ];
      text = builtins.readFile ./auto-deploy.sh;
    };
}
