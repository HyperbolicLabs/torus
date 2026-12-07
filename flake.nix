{
  description = "HyperbolicLabs/torus - Development Flake";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixpkgs-unstable";

  outputs = { self, nixpkgs }:
    let
      systems = [
        "aarch64-darwin"
        "aarch64-linux"
        "x86_64-darwin"
        "x86_64-linux"
      ];
    in
    {
      devShells = nixpkgs.lib.genAttrs systems (system:
        let
          pkgs = import nixpkgs { inherit system; };
        in
        {
          default = pkgs.mkShell {
            buildInputs = [
              pkgs.gnumake
              pkgs.go_1_27
              pkgs.gotools
              pkgs.golangci-lint
            ];

            shellHook = ''
              echo "~~~ HyperbolicLabs/torus development environment ~~~"
              echo ""
              echo "Go version: $(go version)"
              echo ""
              echo "Available make targets:"
              make help
            '';
          };
        });
    };
}
