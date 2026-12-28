# pi-cursor-sdk: the pi extension that runs models on Cursor
# (https://github.com/fitchmultz/pi-cursor-sdk), with Cursor's own SDK in it.
# The app loads it for Cursor runs only (piCursorExtension).
#
# To update: change the version in package.json, run
#   npm install --package-lock-only --omit=peer --ignore-scripts
# in this folder, set npmDepsHash to lib.fakeHash, build, and paste the hash
# Nix prints. The words the app looks for in its errors are in
# internal/agent/pi/parse.go and internal/orchestrator/cursor.go.
{
  lib,
  buildNpmPackage,
  nodejs,
}:
buildNpmPackage {
  pname = "pi-cursor-sdk";
  version = (lib.importJSON ./package.json).dependencies.pi-cursor-sdk;
  src = lib.fileset.toSource {
    root = ./.;
    fileset = lib.fileset.unions [
      ./package.json
      ./package-lock.json
    ];
  };
  inherit nodejs;
  npmDepsHash = "sha256-SHu/vRLYg+Jt6q9q4XQFC/bbWpTcYsQgTe8G/EZpH7Y=";
  # pi itself provides the peer dependencies, and the packages come built.
  npmFlags = [
    "--omit=peer"
    "--ignore-scripts"
  ];
  dontNpmBuild = true;
  # Cursor's binaries are static; patching them would only break them.
  dontPatchELF = true;
  dontStrip = true;
  installPhase = ''
    runHook preInstall
    mkdir -p $out/lib
    cp -r node_modules $out/lib/
    runHook postInstall
  '';
  meta = {
    description = "Cursor as a model provider of pi";
    homepage = "https://github.com/fitchmultz/pi-cursor-sdk";
    platforms = lib.platforms.linux;
  };
}
