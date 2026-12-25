{ buildGoModule, lib }:
let
  # install.sh writes it, as a build with Nix does not see the repository.
  stamp = ../version;
  variable = "github.com/theoqueyroux/mazu/internal/releases.stamped";
in
buildGoModule {
  pname = "mazu";
  version = "0.1.0";
  src = lib.fileset.toSource {
    root = ../.;
    fileset = lib.fileset.unions [
      ../go.mod
      ../go.sum
      ../main.go
      ../internal
    ];
  };
  vendorHash = "sha256-+6mVclIWaUEDywND3YbfK2qrAn+fkMkn8B8o/rJk5SI=";
  env.CGO_ENABLED = 0;
  ldflags = [
    "-s"
    "-w"
  ]
  ++ lib.optional (builtins.pathExists stamp) "-X ${variable}=${lib.fileContents stamp}";
  meta.mainProgram = "mazu";
}
