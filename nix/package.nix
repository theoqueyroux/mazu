{ buildGoModule, lib }:
buildGoModule {
  pname = "projpira";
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
  vendorHash = "sha256-c/GwMk0biLP+wvLZIEvJvolhJ0DN33mAySPwAd5p73I=";
  env.CGO_ENABLED = 0;
  ldflags = [
    "-s"
    "-w"
  ];
  meta.mainProgram = "projpira";
}
