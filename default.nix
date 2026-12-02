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
  # vendorHash = lib.fakeHash;
  vendorHash = "sha256-eA3Eo7Z9C7YjFgLH+pHi89ywq1e9QJ7hmmGT9cBbFVY=";

  subPackages = [
    "cmd/plugwith"
    "cmd/plugwith-jack-client"
  ];

  nativeBuildInputs = [ pkg-config ];
  buildInputs = [ libjack2 libjack2.dev ];

  env = {
    CGO_ENABLED = "1";
  };

  ldflags = [
    "-s"
    "-w"
    "-linkmode=internal"
  ];

  checkPhase = "true";

  meta = {
    description = "a small VST2 plugin host";
    homepage = "https://github.com/nyarla/plugwith";
    mainProgram = "plugwith";
    platforms = lib.platforms.linux;
  };
}
