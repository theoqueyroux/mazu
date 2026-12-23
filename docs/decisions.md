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
- Jellyfin's wizard runs once in a container without a network; the server refuses to start before.
- Jellyfin's official image runs unprivileged; a wrapper skips an ffmpeg probe that takes 1.5 s.
- Jellyfin scans as it wakes, so files that arrive while it sleeps need not wake it.
- Jellyfin trusts no proxy headers; a paused film keeps it up for 30 minutes.
