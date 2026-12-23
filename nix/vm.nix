# Disposable headless server that the end-to-end tests install projpira on.
{
  lib,
  modulesPath,
  pkgs,
  ...
}:
let
  # Containers reach this address of the VM through slirp4netns. They cannot use its loopback,
  # nor 10.0.2.15, which is inside the network that slirp4netns gives to rootless Docker.
  fixtureAddress = "198.51.100.1";
in
{
  imports = [
    (modulesPath + "/virtualisation/qemu-vm.nix")
    (modulesPath + "/profiles/minimal.nix")
    (import ./fixture-subtitles.nix {
      inherit lib;
      address = fixtureAddress;
    })
  ];

  virtualisation = {
    cores = 8;
    memorySize = 4096;
    diskSize = 20 * 1024;
    graphics = false;
    docker.rootless.enable = true;
    emptyDiskImages = [
      {
        size = 10 * 1024;
        driveConfig.deviceExtraOpts = {
          id = "media"; # Lets a test change the serial number, which hides the disk.
          serial = "media";
        };
      }
    ];
    fileSystems."/mnt/media" = {
      device = "/dev/disk/by-id/virtio-media";
      fsType = "ext4";
      autoFormat = true;
      options = [ "nofail" ]; # A server has to boot without its media disk.
    };
  };

  networking.hostName = "projpira-vm";

  # Test downloads must not join the public BitTorrent network.
  networking.nftables = {
    enable = true;
    tables.no-dht = {
      family = "inet";
      content = ''
        chain output {
          type filter hook output priority filter;
          udp dport != { 53, 67, 123 } oifname "eth0" drop
        }
      '';
    };
  };
  users.users.tester = {
    isNormalUser = true;
    linger = true;
    hashedPassword = "";
  };

  # Follows the mount, so it never writes to the empty mount point.
  systemd.services.media-folder = {
    wantedBy = [ "mnt-media.mount" ];
    after = [ "mnt-media.mount" ];
    unitConfig.ConditionPathIsMountPoint = "/mnt/media";
    serviceConfig.Type = "oneshot";
    script = "install -d -o tester -g users /mnt/media/projpira";
  };

  networking.interfaces.lo.ipv4.addresses = [
    {
      address = fixtureAddress;
      prefixLength = 32;
    }
  ];
  systemd.services.fixture = {
    description = "Test indexer, tracker, seeder and subtitle sites";
    wantedBy = [ "multi-user.target" ];
    wants = [ "network-online.target" ];
    after = [ "network-online.target" ];
    serviceConfig = {
      ExecStart = toString [
        (lib.getExe (pkgs.callPackage ./fixture.nix { }))
        "-http ${fixtureAddress}:8000"
        "-peer ${fixtureAddress}:6881"
        "-video ${pkgs.callPackage ./fixture-video.nix { }}"
      ];
      DynamicUser = true;
    };
  };

  # The VM holds nothing and SSH is forwarded to the host's loopback only.
  services.openssh = {
    enable = true;
    settings.PermitEmptyPasswords = true;
  };
  security.pam.services.sshd.allowNullPassword = true;
  users.users.root.hashedPassword = "";
  services.openssh.settings.PermitRootLogin = "yes";

  environment.localBinInPath = true;
  environment.systemPackages = [ pkgs.jq ];
  system.stateVersion = "26.05";
}
