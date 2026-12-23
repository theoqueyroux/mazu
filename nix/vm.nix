# Disposable headless server that the end-to-end tests install projpira on.
{
  modulesPath,
  ...
}:
{
  imports = [
    (modulesPath + "/virtualisation/qemu-vm.nix")
    (modulesPath + "/profiles/minimal.nix")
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
        driveConfig.deviceExtraOpts.serial = "media";
      }
    ];
    fileSystems."/mnt/media" = {
      device = "/dev/disk/by-id/virtio-media";
      fsType = "ext4";
      autoFormat = true;
    };
  };

  networking.hostName = "projpira-vm";
  users.users.tester = {
    isNormalUser = true;
    linger = true;
    hashedPassword = "";
  };

  # Runs at boot, after the disk is mounted, so it never writes to the empty mount point.
  systemd.tmpfiles.settings.media."/mnt/media/projpira".d = {
    user = "tester";
    group = "users";
    mode = "0755";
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
  system.stateVersion = "26.05";
}
