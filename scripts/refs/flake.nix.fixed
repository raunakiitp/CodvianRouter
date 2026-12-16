{
  description = "Codvian Router — Go toolchain, package and dev shell for the router service";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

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
        # go.mod: `go 1.26.0` with `toolchain go1.27.5` — build with Go 1.27
        # so the go directive and the pinned toolchain agree.
        go = pkgs.go_1_27;
        # go.sum pins the module graph; `nix build` downloads the modules and
        # verifies vendorHash. The first run fails with a hash mismatch and
        # prints the correct vendorHash — paste it here (replacing
        # pkgs.lib.fakeSha256). A flake whose build has not produced this
        # hash does not build.
        vendorHash = "sha256-Bx+R28hi9659PsxS6F/0nCdCeZro8oT/KMnoS+hHCc4=";
      };

      devShells.${system}.default = pkgs.mkShell {
        name = "codvian-router-dev";
        buildInputs = with pkgs; [ go_1_27 ];
        shellHook = ''
          export CODVIAN_WEBEXEC_NO_SANDBOX=1
        '';
      };
    };
}