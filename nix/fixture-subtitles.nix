# Sends the subtitle sites that projpira enables in Bazarr to the fixture, so that no test
# reaches the real ones. Bazarr rejects their certificate until a test turns that check off.
{ address, lib }:
let
  sites = [
    "api.subvault.tv"
    "yifysubtitles.ch"
  ];
in
{
  services.dnsmasq = {
    enable = true;
    settings = {
      address = map (site: "/${site}/${address}") sites;
      local = map (site: "/${site}/") sites; # Or it would forward the query for IPv6.
    };
  };
  services.caddy = {
    enable = true;
    globalConfig = "skip_install_trust";
    virtualHosts = lib.genAttrs sites (_: {
      listenAddresses = [ address ];
      extraConfig = ''
        tls internal
        reverse_proxy ${address}:8000
      '';
    });
  };
}
