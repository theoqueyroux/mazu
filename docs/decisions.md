# Decisions

- Images come from home-operations where upstream has none that runs without root and s6.
- systemd-socket-proxyd holds each public port, so nothing of projpira runs while idle.
- `projpira run <service>` calls `docker compose up --wait` and stays while the container runs,
  about 10 MB, so that systemd sees a crash and restarts it.
- Containers use `restart: "no"`: with `on-failure` Docker restarted one by itself after an
  unclean shutdown.
- `StopWhenUnneeded` stops a service, then the daemon, so systemd orders stops and new starts.
- `projpira-settle.service` holds and releases the daemon at boot, since hosts enable Docker.
- Configuration lives in named volumes: images own them as non-root without a chown on the host.
- Units reset Docker's start counter before stopping it; its unit allows three starts a minute.
- `XDG_RUNTIME_DIR` is ignored: SSH and terminal multiplexers may point it elsewhere.
- Uninstall keeps the configuration volumes; media is never touched.
