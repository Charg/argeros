{
  description = "Website for argeros.net";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-26.05";

  outputs =
    { self, nixpkgs }:
    let
      systems = [
        "x86_64-linux"
        "aarch64-linux"
        "x86_64-darwin"
        "aarch64-darwin"
      ];
      forAllSystems = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});
      # A Python app's bin/ alone. The package itself would put its python3 and PYTHONPATH into the
      # shell, ahead of a project's own interpreter.
      pythonApp =
        pkgs: app:
        pkgs.symlinkJoin {
          inherit (app) pname version;
          paths = [ app ];
          postBuild = "find $out -mindepth 1 -maxdepth 1 ! -name bin -exec rm -r {} +";
        };
    in
    {
      devShells = forAllSystems (pkgs: {
        default = pkgs.mkShellNoCC {
          packages = [
            # Task runner and git hooks.
            pkgs.just
            pkgs.prek
            # Lint (hack/lint.sh).
            pkgs.actionlint
            pkgs.nixfmt
            pkgs.shellcheck
            (pythonApp pkgs pkgs.yamllint)
            pkgs.zizmor
            # go flavour (hack/lint.d/go.sh). The Go golangci-lint is built with, which can be newer than
            # pkgs.go: golangci-lint refuses a module whose go line is newer than its own Go.
            pkgs.golangci-lint.go
            pkgs.golangci-lint
            # container-images flavour: builds through the host's docker daemon with buildx, so
            # multi-arch builds work the same everywhere; lint in hack/lint.d/container-images.sh.
            pkgs.docker-client
            pkgs.docker-buildx
            pkgs.hadolint
            # Used by the scripts directly.
            pkgs.git
          ];
          # go flavour: the shell has no C compiler (mkShellNoCC), so Go builds without cgo, as static
          # binaries for containers usually are. A project that needs cgo adds pkgs.gcc and drops this.
          CGO_ENABLED = "0";
        };
      });

      formatter = forAllSystems (pkgs: pkgs.nixfmt);
    };
}
