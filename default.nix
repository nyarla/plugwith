{
  lib,

  buildGoModule,
}:
buildGoModule {
  pname = "plugwith";
  version = "2026.12.0";
  src = lib.cleanSource ./.;

  proxyVendor = true;
  # vendorHash = lib.fakeHash;
  vendorHash = "sha256-oZtN/xrp/uFtErwIlfOrieLGN0NyrYNjS4+XMaWVUNg=";

  subPackages = [ "cmd/plugwith" ];

  env = {
    CGO_ENABLE = "1";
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
