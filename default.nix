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
  vendorHash = "sha256-NEXcFDNtxxxGVEHgxtxrzKiv80JnHk8/ZdzMxU20MUE=";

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

    "cmd/pwnet-agent"
    "cmd/pwnet-daemon"
    "cmd/pwnet-jack"
    "cmd/pwnet-plugin-host"
    "cmd/pwnetctl"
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
