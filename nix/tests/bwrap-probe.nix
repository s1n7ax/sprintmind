# A script that runs bubblewrap the way the app does, with Chromium (as
# playwright-mcp uses it) in it: bwrap-probe <config.json> <work dir>.
{ pkgs }:
pkgs.writeShellScript "bwrap-probe" ''
  set -eux
  work=$2/probe
  env=$(${pkgs.jq}/bin/jq -r .sandboxEnv "$1")
  "$env/bin/mkdir" -p "$work"
  bwrap --unshare-all --share-net --die-with-parent \
    --ro-bind /nix/store /nix/store \
    --bind "$work" /work --chdir /work \
    --proc /proc --dev /dev --tmpfs /tmp \
    --setenv PATH "$env/bin" --setenv HOME /work \
    "$env/bin/bash" -c 'git --version && echo hello > /work/out && id -u'
  test "$("$env/bin/cat" "$work/out")" = hello
  chrome=$(echo ${pkgs.playwright-driver.browsers}/chromium-*/chrome-linux*/chrome)
  bwrap --unshare-all --die-with-parent \
    --ro-bind /nix/store /nix/store \
    --bind "$work" /work --chdir /work \
    --proc /proc --dev /dev --tmpfs /tmp --tmpfs /dev/shm \
    --setenv HOME /work \
    "$chrome" --headless --disable-gpu --dump-dom \
      'data:text/html,<p id=x>sandboxed-chromium-ok</p>' > "$work/dom"
  "$env/bin/grep" -q sandboxed-chromium-ok "$work/dom"
''
