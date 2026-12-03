{
  lib,

  buildGoModule,
  pkg-config,
  libjack2,
  symlinkJoin,
}:
let
  version = "2026.12.0";
  src = lib.cleanSource ./.;

  common = {
    inherit version src;

    proxyVendor = true;
    # vendorHash = lib.fakeHash;
    vendorHash = "sha256-O6rMHxDB6LdfMMHA2yu0/TS4J+8RNkT5gkkqPCbc/5s=";

    nativeBuildInputs = [ pkg-config ];
    buildInputs = [ libjack2 libjack2.dev ];

    env = {
      CGO_ENABLED = "1";
    };

    checkPhase = "true";
  };

  cli = buildGoModule (
    common
    // {
      pname = "plugwith";
      subPackages = [
        "cmd/plugwith"
        "cmd/plugwith-jack-client"
      ];

      # The VST3 shim contains C++ objects. Go's internal linker can not handle
      # their symbol tables, so keep the default external link mode.
      ldflags = [
        "-s"
        "-w"
      ];

      meta = {
        description = "a small VST2, VST3 and CLAP plugin host";
        homepage = "https://github.com/nyarla/plugwith";
        mainProgram = "plugwith";
        platforms = lib.platforms.linux;
      };
    }
  );

  vst2 = buildGoModule (
    common
    // {
      pname = "plugwith-vst2";

      # This package is a VST2 shared library rather than a normal Go
      # executable. Build it with c-shared and install it under lib/vst so a
      # host can be pointed at it directly.
      buildPhase = ''
        runHook preBuild
        mkdir -p $out/lib/vst
        go build -trimpath -buildmode=c-shared -ldflags '-s -w' \
          -o $out/lib/vst/plugwith-vst2.so ./cmd/plugwith-vst2
        runHook postBuild
      '';
      installPhase = "true";

      meta = {
        description = "a VST2 plugin that hosts VST2, VST3 and CLAP plugins";
        homepage = "https://github.com/nyarla/plugwith";
        mainProgram = "plugwith-vst2";
        platforms = lib.platforms.linux;
      };
    }
  );

  vst3 = buildGoModule (
    common
    // {
      pname = "plugwith-vst3";

      # VST3 plugins are bundles. Install the shared library inside a
      # minimal Linux bundle so a host can scan $out/lib/vst3 directly.
      buildPhase = ''
        runHook preBuild
        mkdir -p $out/lib/vst3/plugwith-vst3.vst3/Contents/x86_64-linux
        go build -trimpath -buildmode=c-shared -ldflags '-s -w' \
          -o $out/lib/vst3/plugwith-vst3.vst3/Contents/x86_64-linux/plugwith-vst3.so \
          ./cmd/plugwith-vst3
        runHook postBuild
      '';
      installPhase = "true";

      meta = {
        description = "a VST3 plugin that hosts VST2, VST3 and CLAP plugins";
        homepage = "https://github.com/nyarla/plugwith";
        mainProgram = "plugwith-vst3";
        platforms = lib.platforms.linux;
      };
    }
  );
in
symlinkJoin {
  name = "plugwith-${version}";
  paths = [
    cli
    vst2
    vst3
  ];

  meta = {
    description = "a small VST2, VST3 and CLAP plugin host";
    homepage = "https://github.com/nyarla/plugwith";
    mainProgram = "plugwith";
    platforms = lib.platforms.linux;
  };
}
