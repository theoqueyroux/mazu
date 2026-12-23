{
  description = "Jellyfin and its companion services, installed and run as one thing";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/23bf3288d87fd6d46b0f2ef6e7050b770839f5d6";

  outputs =
    { self, nixpkgs }:
    let
      systems = [
        "x86_64-linux"
        "aarch64-linux"
      ];
      forAllSystems = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});
    in
    {
      packages = forAllSystems (pkgs: {
        default = pkgs.callPackage ./nix/package.nix { };
        fixture = pkgs.callPackage ./nix/fixture.nix { };
        fixture-video = pkgs.callPackage ./nix/fixture-video.nix { };
      });

      nixosConfigurations.vm = nixpkgs.lib.nixosSystem {
        modules = [
          ./nix/vm.nix
          { nixpkgs.hostPlatform = "x86_64-linux"; }
        ];
      };

      nixosConfigurations.vm-tailnet = self.nixosConfigurations.vm.extendModules {
        modules = [ ./nix/vm-tailnet.nix ];
      };

      devShells = forAllSystems (pkgs: {
        default = pkgs.mkShell {
          packages = with pkgs; [
            go
            go-tools
            nixfmt
            shellcheck
          ];
        };
      });
    };
}
