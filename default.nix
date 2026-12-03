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
  vendorHash = "sha256-O6rMHxDB6LdfMMHA2yu0/TS4J+8RNkT5gkkqPCbc/5s=";

  subPackages = [
    "cmd/plugwith"
    "cmd/plugwith-jack-client"
  ];

  nativeBuildInputs = [ pkg-config ];
  buildInputs = [ libjack2 libjack2.dev ];

  env = {
    CGO_ENABLED = "1";
  };

  # The VST3 shim contains C++ objects. Go's internal linker can not handle
  # their symbol tables, so keep the default external link mode.
  ldflags = [
    "-s"
    "-w"
  ];

  checkPhase = "true";

  meta = {
    description = "a small VST2, VST3 and CLAP plugin host";
    homepage = "https://github.com/nyarla/plugwith";
    mainProgram = "plugwith";
    platforms = lib.platforms.linux;
  };
}
