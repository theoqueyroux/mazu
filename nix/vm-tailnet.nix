# The test VM with a tailnet of its own: a control server, the VM as a node, and a second node
# in user space whose SOCKS proxy lets tests connect as another machine.
{ config, pkgs, ... }:
let
  controlURL = "http://198.51.100.1:8085";
  tailscale = config.services.tailscale.package;
  relayOverHTTP.TS_DEBUG_USE_DERP_HTTP = "1";
in
{
  services.headscale = {
    enable = true;
    address = "198.51.100.1";
    port = 8085;
    settings = {
      server_url = controlURL;
      dns = {
        base_domain = "tailnet.test";
        override_local_dns = false;
      };
      # Its relay lets the nodes find each other again after a silence. It speaks plain HTTP.
      derp = {
        server = {
          enabled = true;
          region_id = 900;
          stun_listen_addr = "198.51.100.1:3478";
          automatically_add_embedded_derp_region = false;
        };
        urls = [ ];
        paths = [
          (pkgs.writeText "derp.yaml" ''
            regions:
              900:
                regionid: 900
                regioncode: test
                regionname: test
                nodes:
                  - name: test
                    regionid: 900
                    hostname: 198.51.100.1
                    ipv4: 198.51.100.1
                    derpport: 8085
          '')
        ];
      };
    };
  };

  # A second Docker, as on a machine that ran containers before. mazu must leave it alone.
  virtualisation.docker.enable = true;

  services.tailscale.enable = true;
  systemd.services.tailscaled.environment = relayOverHTTP;

  systemd.services.tailscaled-client = {
    description = "Second tailnet node, for tests";
    wantedBy = [ "multi-user.target" ];
    after = [ "network.target" ];
    environment = relayOverHTTP;
    serviceConfig = {
      ExecStart = toString [
        "${tailscale}/bin/tailscaled"
        "--tun=userspace-networking"
        "--socks5-server=127.0.0.1:1055"
        "--socket=%t/tailscaled-client/tailscaled.sock"
        "--statedir=%S/tailscaled-client"
        "--port=41642"
      ];
      RuntimeDirectory = "tailscaled-client";
      StateDirectory = "tailscaled-client";
    };
  };

  # Joins both nodes once headscale answers. Logging the first one out stays possible in tests.
  environment.systemPackages = [
    (pkgs.writeShellScriptBin "join-tailnet" ''
      set -euo pipefail
      headscale users list -o json | grep -q '"name"' || headscale users create test
      key=$(headscale preauthkeys create --user 1 --reusable --expiration 1h)
      tailscale up --login-server ${controlURL} --auth-key "$key" --hostname server
      tailscale --socket /run/tailscaled-client/tailscaled.sock up \
        --login-server ${controlURL} --auth-key "$key" --hostname client
    '')
  ];
}
