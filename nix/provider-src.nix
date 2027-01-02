{
  applyPatches,
  genProvider,
  go,
  gomod2nix,
  lib,
  openapi,
  schemaFile,
  runCommand,
  scaffold,
  symlinkJoin,
  tools,
  writeShellApplication,
}:
let
  goPackage = "github.com/unstoppablemango/terraform-provider-pfsense";
  scaffoldedProvider = scaffold {
    command = "provider";
    name = "pfSense";
    package = "provider_pfsense";
    scaffoldName = "pfsense";
  };

  # The tests import the mock, which the generated module doesn't have
  client = lib.fileset.toSource {
    root = ../internal/client;
    fileset = lib.fileset.fileFilter (f: !lib.hasSuffix "_test.go" f.name) ../internal/client;
  };

  patchedProvider = runCommand "provider_pfsense" { } ''
    # TODO: Factor out the patching of the provider
    mkdir -p $out/provider_pfsense $out/internal
    cp -r ${client} $out/internal/client
    ${tools}/bin/patch-provider \
      ${scaffoldedProvider}/provider.go \
      ${schemaFile} \
      ${openapi} \
      > $out/provider_pfsense/provider.go
  '';

  generatedCmd = runCommand "cmd" { } ''
    mkdir -p $out/cmd/terraform-provider-pfsense
    ${tools}/bin/gen-main \
      "registry.terraform.io/unstoppablemango/pfsense" \
      "${goPackage}" \
      "provider_pfsense" \
      > $out/cmd/terraform-provider-pfsense/main.go
  '';

  goSrc = symlinkJoin {
    name = "go-src";
    paths = [
      generatedCmd
      patchedProvider
      (genProvider {
        name = "terraform-provider-pfsense";
        input = schemaFile;
      })
      (runCommand "go.mod" { } ''
        mkdir -p $out && cd $out
        ${go}/bin/go mod init ${goPackage}
      '')
    ];
  };

  goModPatch = writeShellApplication {
    name = "go.mod.patch.sh";
    runtimeInputs = [ go ];

    text = ''
      go -C ${goSrc} mod tidy -diff >"$1" || true
    '';
  };

  patched = applyPatches {
    src = runCommand "deref-symlinks" { } ''
      cp -rL ${goSrc} $out
    '';
    patches = [ ../gen/go.mod.patch ];
  };

  gomod2nixToml = writeShellApplication {
    name = "gomod2nix.toml.sh";
    runtimeInputs = [ gomod2nix ];

    text = ''
      tmpdir=$(mktemp -d)
      gomod2nix generate --dir "${patched}" --outdir "$tmpdir"
      cp "$tmpdir/gomod2nix.toml" "$1"
    '';
  };
in
patched.overrideAttrs (oldAttrs: {
  passthru = {
    inherit goModPatch gomod2nixToml;
  };
})
