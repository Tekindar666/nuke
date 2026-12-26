# screentime

Shows where Ed's time goes across his Mac and Windows PC, at `/screentime` in dash: total, apps and websites, for today or the last 7 days, for all devices or one.

[ActivityWatch](https://activitywatch.net) records activity on each machine. A small Go program, the collector (`collector/`), runs next to it, reads its local API and sends per-day totals to dash. Only app names, domains, names of programs run in Rex, and seconds leave the machine. Window titles, full URLs and paths are never sent or logged. Titles are read for one app only, Rex, on the machine itself, to get the program name.

- [Set up a Mac](#mac)
- [Set up a Windows PC](#windows)

## How it works

- Stored data: seconds per device, local day, app and detail. `detail` is a domain for browser time, a program for Rex time, or empty. An app's total is the sum of its rows, so time with no known domain or program is in the empty one; the page shows it under "other".
- API: `PUT /api/screentime/{device}/{day}` with `[{"app": "Google Chrome", "detail": "github.com", "seconds": 300}]` replaces everything for that device and day in one transaction. 204 on success, 400 on bad input: day not `YYYY-MM-DD`, empty device or app, repeated app and detail, seconds outside 0 to 90000 (25 hours), unknown fields, over 1 MB. `[]` clears the day.
- No login: tailnet only, like the rest of dash.
- SQLite in its own file at `SCREENTIME_DB_PATH`.
- The dot next to a device is green if it sent data in the last 15 minutes, yellow otherwise: asleep, off, or the collector stopped.

### Collector

- Runs at start and every 5 minutes. Each run resends the last 7 local days, so time spent offline is caught up. A failed run is logged and tried again.
- Skips days without ActivityWatch data, so they never wipe what dash has.
- Uses the buckets (ActivityWatch's event lists) whose hostname is this machine's, compared up to the first dot. Browser buckets with the hostname `unknown` also count: the browser extension writes that when it can't look the name up. Buckets synced from other machines are ignored.
- Time counts for the focused window while you're active (keyboard or mouse used in the last 3 minutes, ActivityWatch's default), or while the focused browser's current tab plays sound.
- Browser time is split by the current tab's domain. Incognito tabs and non-web pages count without a domain.
- Rex time (Ed's terminal multiplexer) is split by program. Rex's window title is the focused pane's title, and two forms are known; any other title counts without a program:
  - `nvim · folder`, set by the zsh config in Ed's dotfiles. The split needs that config on the machine. The part before the ` · ` is the program if it's 1 to 32 letters, digits or `._+-`, so arguments, paths and URLs never match.
  - `π - folder` or `π - session - folder`, set by the pi coding agent, maybe with a status symbol in front: `pi`.
- Overlapping events count once: the one that started last wins. Holes of up to 5 seconds between two events count for the first one, because ActivityWatch only checks the window every second.
- `.exe` is stripped from app names. Nothing else is renamed, so Chrome is "Google Chrome" on the Mac and "chrome" on Windows.

| flag | default | |
| --- | --- | --- |
| `-device` | the hostname | name shown in dash |
| `-dash` | `https://tekindar.tail14cac9.ts.net:10000` | dash URL |
| `-aw` | `http://localhost:5600` | ActivityWatch URL |
| `-once` | | collect once and exit, non-zero on failure |
| `-dry-run` | | print what would be sent, send nothing |
| `-log` | stderr | append logs to this file |

## Setup

**Not tested on a real Mac or Windows PC: every step under [Mac](#mac) and [Windows](#windows), and sending the files there.** Tested on Linux only: the collector against a real ActivityWatch 0.14.5 server with made-up events, and that it builds for both systems.

### Build the collector

First deploy dash with this page. Then on the homelab:

```bash
cd ~/projects/nuke/apps/dash
export CGO_ENABLED=0
GOOS=darwin GOARCH=arm64 go build -o /tmp/screentime/screentime-collector ./screentime/collector
GOOS=windows GOARCH=amd64 go build -o /tmp/screentime/screentime-collector.exe ./screentime/collector
GOOS=windows GOARCH=amd64 go build -ldflags=-H=windowsgui -o /tmp/screentime/screentime-collector-bg.exe ./screentime/collector
```

For an Intel Mac use `GOARCH=amd64` in the first build. The two Windows files are the same program; `-bg` has no console window, so it can run in the background, but prints nothing in a terminal.

### Mac

1. Fix the hostname. macOS otherwise changes it with the network, and the collector finds its data by hostname. Do this before starting ActivityWatch (if it's already running, quit and reopen it; earlier data keeps the old name and isn't collected):

   ```bash
   sudo scutil --set HostName macbook
   ```

2. Install and open ActivityWatch. Allow Accessibility when asked. In its menu bar icon, tick "Start at login".

   ```bash
   brew install --cask activitywatch
   open -a ActivityWatch
   ```

3. Install the browser extension in each browser you use: [Chrome, Edge, Brave, Arc](https://chromewebstore.google.com/detail/activitywatch-web-watcher/nglaklhklhcoonedhgnpgddginnjdadi) or [Firefox](https://addons.mozilla.org/en-US/firefox/addon/aw-watcher-web/) (accept its data prompt).

4. Send the collector from the homelab. It lands in Downloads:

   ```bash
   sudo tailscale file cp /tmp/screentime/screentime-collector eds-macbook-air:
   ```

5. Install it on the Mac and check it, a few minutes after step 2. It should print today's apps and domains:

   ```bash
   mkdir -p ~/.local/bin ~/Library/LaunchAgents
   mv ~/Downloads/screentime-collector ~/.local/bin/
   chmod +x ~/.local/bin/screentime-collector
   xattr -c ~/.local/bin/screentime-collector
   ~/.local/bin/screentime-collector -device macbook -once -dry-run
   ```

6. Start it now and at every login:

   ```bash
   cat > ~/Library/LaunchAgents/dash.screentime.plist <<END
   <?xml version="1.0" encoding="UTF-8"?>
   <!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
   <plist version="1.0">
   <dict>
     <key>Label</key><string>dash.screentime</string>
     <key>ProgramArguments</key>
     <array>
       <string>$HOME/.local/bin/screentime-collector</string>
       <string>-device</string><string>macbook</string>
     </array>
     <key>RunAtLoad</key><true/>
     <key>KeepAlive</key><true/>
     <key>StandardErrorPath</key><string>$HOME/Library/Logs/screentime-collector.log</string>
   </dict>
   </plist>
   END
   launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/dash.screentime.plist
   sleep 5; cat ~/Library/Logs/screentime-collector.log
   ```

   The log should say `sent 1 days to https://tekindar…`. After replacing the program, restart it with `launchctl kickstart -k gui/$(id -u)/dash.screentime`. To remove it, run `launchctl bootout gui/$(id -u)/dash.screentime` and delete the plist.

### Windows

Run the PowerShell steps in one window, opened as administrator from your own account (registering a login task may need it).

1. Install Tailscale and sign in: Windows can't reach dash without it. The second command should then print `200`:

   ```powershell
   winget install Tailscale.Tailscale
   curl.exe -s -o NUL -w "%{http_code}" https://tekindar.tail14cac9.ts.net:10000/screentime
   ```

2. Install ActivityWatch, then open it from the Start menu. In its tray icon, check that "Start at login" is ticked.

   ```powershell
   winget install ActivityWatch.ActivityWatch
   ```

3. Install the browser extension, as in step 3 for the Mac.

4. Send both files from the homelab, using the PC's name from `tailscale status`. They land in Downloads:

   ```bash
   sudo tailscale file cp /tmp/screentime/screentime-collector.exe /tmp/screentime/screentime-collector-bg.exe <pc-name>:
   ```

5. Install and check, a few minutes after step 2. It should print today's apps and domains:

   ```powershell
   $dir = "$env:LOCALAPPDATA\screentime"
   New-Item -ItemType Directory -Force $dir
   Move-Item -Force "$HOME\Downloads\screentime-collector*.exe" $dir
   Get-ChildItem "$dir\*.exe" | Unblock-File
   & "$dir\screentime-collector.exe" -device pc -once -dry-run
   ```

6. Start it now and at every login:

   ```powershell
   $action = New-ScheduledTaskAction -Execute "$dir\screentime-collector-bg.exe" -Argument "-device pc -log `"$dir\collector.log`""
   $trigger = New-ScheduledTaskTrigger -AtLogOn -User "$env:USERDOMAIN\$env:USERNAME"
   $settings = New-ScheduledTaskSettingsSet -ExecutionTimeLimit ([TimeSpan]::Zero) -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries
   Register-ScheduledTask -TaskName "dash screentime" -Action $action -Trigger $trigger -Settings $settings
   Start-ScheduledTask -TaskName "dash screentime"
   Start-Sleep 5; Get-Content "$dir\collector.log"
   ```

   The log should say `sent 1 days to https://tekindar…`. Before replacing the program, run `Stop-ScheduledTask -TaskName "dash screentime"`, and start it again after. To remove it, stop it and run `Unregister-ScheduledTask -TaskName "dash screentime"`.

### If it fails

- `ActivityWatch has no window data for host …`: the error lists the other hostnames ActivityWatch knows. Right after installing, wait a minute. On the Mac, redo step 1.
- `connection refused` on port 5600: ActivityWatch isn't running.
- `0 days`: nothing recorded yet, wait a few minutes.
- Apps but no domains: open the extension's popup and check it's enabled and connected.

## Limitations

- Playing with only a controller counts as away after 3 minutes, since ActivityWatch only sees keyboard and mouse. So does watching video outside a browser (e.g. VLC).
- Whether a tab plays sound is only noted about once a minute and on tab changes.
- Rex time only knows the focused pane, and only programs that set a known title. Without the zsh config, everything but pi is "other". A program that sets its own title is "other" too, unless that title looks like `word · text`: then the word is taken as the program and sent.
- The page names an app's 5 longest details; the rest are part of "other".
- More than 7 days offline loses the older days. If ActivityWatch's own data for a recent day is deleted or incomplete, the next run replaces dash's copy with what's left.
- Changing a device's name (`-device`) starts a new device; the old one stays in the list, and the last 7 days are then counted under both.
- The collector reads the time zone at start, so restart it after moving to another one.

## Files

- `store.go`: schema, validation, queries
- `api.go`: the `PUT` endpoint
- `web.go`, `templates/screentime.html`: `Register`, the page and its htmx fragment (styles are in dash's `static/style.css`, screen time section)
- `collector/main.go`: flags and the loop; `client.go`: ActivityWatch and dash requests, bucket choice; `activity.go`: days, overlaps, active time, domains, Rex programs, browser names
