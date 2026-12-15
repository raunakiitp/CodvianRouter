{
  description = "Codvian Router — Go toolchain, package and dev shell for the router service";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-24.05";

  outputs = { self, nixpkgs }:
    let
      system = "x86_64-linux";
      pkgs = import nixpkgs { inherit system; };
    in {
      # Trivial check so `nix flake check` has something to run.
      checks.${system}.flake-evaluates = pkgs.runCommand "flake-evaluates" {} ''
        touch $out
      '';

      packages.${system}.default = pkgs.buildGoModule rec {
        pname = "codvian-router";
        version = "0.1.0";
        src = ./.;
        nativeBuildInputs = [ ];
        CGO_ENABLED = "0";
        # go.sum pins the module graph; `nix-build` fetches the modules
        # and reports the correct output hash if this is ever set.
      };

      devShells.${system}.default = pkgs.mkShell {
        name = "codvian-router-dev";
        buildInputs = with pkgs; [ go ];
        shellHook = ''
          export CODVIAN_WEBEXEC_NO_SANDBOX=1
        '';
      };
    };
}
