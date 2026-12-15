{
  lib,

  buildGoModule,
  pkg-config,
  libjack2,
}:
buildGoModule {
  pname = "plugwith";
  version = "2026.12.0";
  src = lib.cleanSource ./.;

  proxyVendor = true;
  vendorHash = "sha256-O6rMHxDB6LdfMMHA2yu0/TS4J+8RNkT5gkkqPCbc/5s=";

  nativeBuildInputs = [
    pkg-config
  ];

  buildInputs = [
    libjack2
    libjack2.dev
  ];

  env.CGO_ENABLED = "1";

  ldflags = [
    "-s"
    "-w"
  ];

  subPackages = [
    "cmd/plugwith"
    "cmd/plugwith-jack-client"
  ];

  checkPhase = "true";

  postBuild = ''
    go build -trimpath -buildmode=c-shared -ldflags="-s -w" \
      -o $out/lib/vst/plugwith-vst2.so ./cmd/plugwith-vst2

    GOOS=linux GOARCH=amd64 go build -trimpath -buildmode=c-shared -ldflags="-s -w" \
      -o $out/lib/vst3/plugwith-vst3.vst3/Contents/x86_64-linux/plugwith-vst3.so \
        ./cmd/plugwith-vst3
  '';

  meta = {
    description = "a small VST2, VST3 and CLAP plugin host";
    homepage = "https://github.com/nyarla/plugwith";
    mainProgram = "plugwith";
    platforms = lib.platforms.linux;
  };
}
