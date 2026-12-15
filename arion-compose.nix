{ pkgs, ... }:
let
  name = "plugwith";
in
{
  project = { inherit name; };
  host.uid = 1000;

  docker-compose.volumes = {
    gopath = { };
  };

  services.pi-coding-agent = {
    image = {
      enableRecommendedContents = true;

      contents = with pkgs; [
        # for pi coding agent
        herdr
        pi-coding-agent

        gitFull
        gnupg
        nodejs
        python3
        ripgrep

        # core packages
        bash
        zsh
        fish
        coreutils-full
        dnsutils
        findutils
        gawk
        gnugrep
        gnused
        iputils
        less
        ncurses
        procps
        which

        # system files
        cacert
        glibcLocales

        # development runtime
        go
        gotools

        stdenv.cc

        clap
        libjack2
        libjack2.dev
        pkg-config

        ffmpeg
        gnumake
        jack2
        sox
        weston
        xdotool
        xdpyinfo
        xvfb
        xwayland
        xwininfo

        # for editors
        neovim
      ];

      command = [
        "bash"
        "-c"
        ''
          mkdir -p ~/.local/state/nvim

          gpg --import ~/.gnupg/public-keys-v1.d/gnupg-public-keys.asc
          herdr server
        ''
      ];
    };

    service = {
      hostname = name;
      useHostStore = true;

      working_dir = "/app";

      volumes = [
        # development files
        ".:/app:Z"
        "gopath:/go:Z"

        # gnupg
        #"\${HOME}/.gnupg:/root/.gnupg"
        "\${HOME}/.gnupg/public-keys-v1.d:/root/.gnupg/public-keys-v1.d:ro"
        "\${XDG_RUNTIME_DIR}/gnupg/S.gpg-agent:/root/.gnupg/S.gpg-agent"
        "\${XDG_RUNTIME_DIR}/gnupg/S.scdaemon:/root/.gnupg/S.scdaemon"

        # herdr
        "\${HOME}/.zshrc:/root/.zshrc:ro"
        "\${HOME}/.config/starship.toml:/root/.config/starship.toml"
        "\${HOME}/.config/herdr/config.toml:/root/.config/herdr/config.toml:ro"

        # pi
        "\${HOME}/.pi/env/go:/root/.pi/agent"
        "\${HOME}/.pi/workflows:/root/.pi/workflows:ro"
        "\${HOME}/.pi/secrets/opencode.gpg:/root/.pi/secrets/opencode.gpg:ro"

        # nvim
        "\${HOME}/.config/nvim:/root/.config/nvim:ro"
        "\${HOME}/.local/share/nvim:/root/.local/share/nvim:ro"
      ];

      environment = {
        HOME = "/root";
        GNUPGHOME = "/root/.gnupg";

        LANG = "en_US.UTF-8";
        SSL_CERT_FILE = "${pkgs.cacert}/etc/ssl/certs/ca-bundle.crt";

        SHELL = "bash";
        TERM = "\${TERM}";

        LOCALE_ARCHIVE = "${pkgs.glibcLocales}/lib/locale/locale-archive";

        GOPATH = "/go";
        CPATH = "/include";
        LIBRARY_PATH = "/lib";
        PKG_CONFIG_PATH = "/lib/pkgconfig";
      };
    };
  };
}
