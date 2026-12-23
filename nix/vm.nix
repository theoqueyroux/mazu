# Disposable headless server that the end-to-end tests install projpira on.
{ modulesPath, ... }:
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
  };

  networking.hostName = "projpira-vm";
  users.users.tester = {
    isNormalUser = true;
    linger = true;
    hashedPassword = "";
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
