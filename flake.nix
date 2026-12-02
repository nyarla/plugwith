{
  description = "infolista";

  inputs = {
    nixpkgs.url = "github:nixos/nixpkgs?ref=nixpkgs-unstable";

    systems.url = "github:nix-systems/x86_64-linux";
    flake-utils.url = "github:numtide/flake-utils";
  };

  outputs =
    {
      nixpkgs,
      flake-utils,
      ...
    }:
    flake-utils.lib.eachDefaultSystem (
      system:
      let
        pkgs = import nixpkgs {
          inherit system;
          config.allowUnfree = true;
        };
      in
      {
        arion-pkgs = pkgs;

        packages.default = pkgs.callPackage (import ./default.nix) { };

        apps = {
          pi = {
            type = "app";
            program =
              let
                shell = pkgs.writeShellApplication {
                  name = "shell";
                  text = ''
                    export DOCKER_HOST
                    DOCKER_HOST=unix:///run/user/$(id -u)/podman/podman.sock

                    arion up -d
                    arion exec pi-coding-agent herdr
                  '';
                };
              in
              "${pkgs.lib.getExe shell}";
          };

          down = {
            type = "app";
            program =
              let
                down = pkgs.writeShellApplication {
                  name = "down";
                  text = ''
                    export DOCKER_HOST
                    DOCKER_HOST=unix:///run/user/$(id -u)/podman/podman.sock

                    arion down
                  '';
                };
              in
              "${pkgs.lib.getExe down}";
          };
        };
      }
    );

}
