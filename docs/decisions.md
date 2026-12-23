# Decisions

- Images come from home-operations where upstream has none that runs without root and s6.
- systemd-socket-proxyd holds each public port, so nothing of projpira runs while idle.
- A service unit is a oneshot around `docker compose up --wait`; no process stays attached.
- Docker retries a crashed container three times (`on-failure`); it never starts one itself.
- `StopWhenUnneeded` stops a service, then the daemon, so systemd orders stops and new starts.
- `projpira-settle.service` holds and releases the daemon at boot, since hosts enable Docker.
- Configuration lives in named volumes: images own them as non-root without a chown on the host.
- Units reset Docker's start counter before stopping it; its unit allows three starts a minute.
- `XDG_RUNTIME_DIR` is ignored: SSH and terminal multiplexers may point it elsewhere.
- Uninstall keeps the configuration volumes; media is never touched.
- API keys reach containers through `secrets/<service>.env` (0600), named by the Compose file.
  `docker inspect` shows them, to nobody but the user, who can read the files anyway.
- Sonarr, Radarr and Bazarr run as container root, which is the host user: they own the media.
- Sonarr and Radarr get one mount for downloads and library, so that imports are hardlinks.
- A second, read-only mount of the library stops them from starting on an unmounted disk.
- A held back or blocked queue item counts as idle; a stalled download counts as busy.
