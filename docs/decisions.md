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
- Downloads are mounted through a CDI file: Compose cannot make a writable mount noexec.
- qBittorrent runs without the image's entrypoint, which falls back to a web UI without login.
- Uploading to a peer keeps qBittorrent awake, waiting for one does not; seeding ends at ratio 1.
- No VPN option for qBittorrent: containers see no host interface, so a dropped VPN would leak.
- qBittorrent publishes no peer port, so it only connects outwards and nothing faces the network.
