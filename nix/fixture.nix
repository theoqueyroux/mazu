# Test-only indexer, tracker, seeder and subtitle sites; see test/fixture.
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
  # The fixture only imports the standard library, so nothing that projpira requires.
  postPatch = "sed -i '/^require/,$d' go.mod";
  vendorHash = null;
  env.CGO_ENABLED = 0;
  meta.mainProgram = "fixture";
}
