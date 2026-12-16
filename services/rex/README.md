# rex

Terminal multiplexer server ([Superlogical Rex](https://www.superlogical.com/rex/docs/linux/installation)).
Runs on the host as a systemd user service, not in Docker. It's how you get into the homelab, so set it up first.

Install and start at boot:

```bash
curl -fsSL https://pkgs.superlogical.com/rex/install.sh | sh
rex server install    # enables rex.socket and lingering for your user
```

Check:

```bash
systemctl --user is-enabled rex.socket   # enabled
loginctl show-user "$USER" -p Linger     # Linger=yes
rex server status
```

No custom config. If one is added later, keep it here.
