# Test-only indexer, tracker and seeder; see test/fixture.
{ buildGoModule, lib }:
buildGoModule {
  pname = "projpira-fixture";
  version = "0.1.0";
  src = lib.fileset.toSource {
    root = ../.;
    fileset = lib.fileset.unions [
      ../go.mod
      ../test/fixture
    ];
  };
  vendorHash = null;
  env.CGO_ENABLED = 0;
  meta.mainProgram = "fixture";
}
