# 🚥 dynamotd

[MOTD](https://en.wikipedia.org/wiki/Motd_(Unix)) for your servers that shows what you need, with semantic colors

[![Latest Release](https://img.shields.io/github/v/release/gdubicki/dynamotd)](https://github.com/gdubicki/dynamotd/releases/latest)
[![Release Date](https://img.shields.io/github/release-date/gdubicki/dynamotd?display_date=published_at)](https://github.com/gdubicki/dynamotd/releases/latest)
[![Tests](https://github.com/gdubicki/dynamotd/actions/workflows/tests.yml/badge.svg)](https://github.com/gdubicki/dynamotd/actions/workflows/tests.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](./LICENSE)

[Features](#features) · [Installation](#installation) · [Configuration](#configuration) · [Privacy](#privacy-and-network-requests) · [Troubleshooting](#troubleshooting) · [Contributing](#contributing)

**Server with no issues:**

<img src="./screenshot-all-good.png" width="760" alt="Dynamotd output on a server without problems">

**Server with problems** — warnings are shown in 🟡 yellow, problems in 🔴 red, and some rows appear only when needed:

<img src="./screenshot-all-problems.png" width="885" alt="Dynamotd output on a server with multiple problems">

## Features

- **Useful default info** — CPU load and usage, memory and swap, disk and inode usage, distro EOL dates (including extra paid support), IP addresses, uptime, etc.
- **Shows problems only when there are any** — Pending security updates, required reboot, OOM kills, failed systemd units, unsynchronized clock, other logged-in users, and processes using dangerous levels of CPU/I/O/RAM.
- **Semantic colors** — 🔴 red → problem, 🟡 yellow → warning, 🟢 green → OK.
- **Fast** — Native binary that generates all rows concurrently.
- **Never blocks your login** — Each row has a 1s timeout (configurable); slow checks (e.g., due to broken DNS) are shown as `timed out` instead of hanging SSH.
- **Customizable** — Reorder or remove rows, adjust thresholds, and add rows with the output of your own commands.
- **Easy to install and remove** — Install script, static Linux binaries, and `.deb` / `.rpm` packages.

## Installation

On Linux, run:

```sh
curl -fsSL https://github.com/gdubicki/dynamotd/releases/latest/download/install.sh | sudo sh
```

[The script](./install.sh) downloads the latest binary, verifies its checksum, installs it as `/usr/local/bin/dynamotd`, and [sets it up to run on login](./docs/dynamotd-install.md).

> [!TIP]
> Test it by logging in from another terminal before closing your current session.

- **Upgrade:** run the install command again.
- **Uninstall:** run `sudo /usr/local/bin/dynamotd uninstall` to stop showing it on login (leaves the binary and config file in place).
- **Manual / packages:** prefer inspecting each step, verifying binaries with `gh attestation verify`, or installing a `.deb` / `.rpm` package? See [Manual installation](./docs/manual-installation.md).

## Configuration

Configuration is optional. By default, dynamotd reads `/etc/dynamotd.yaml` (or a file passed with `-config`). See [dynamotd.yaml](./dynamotd.yaml) for the full example config with all defaults.

Here is a small example that customizes thresholds, disables external IP lookups, and adds a custom command:

```yaml
rows:
  - fqdn
  - ip:
      external: false
  - memory:
      warning: 80
      critical: 90
  - diskspace
  - command:
      label: Containers
      run: docker ps -q | wc -l

timeout: 1s
```

If there is an issue with the config, the error is shown in red at the top of the MOTD, followed by the default rows (excluding rows that make [network requests](#privacy-and-network-requests)).

- Validate a config file (e.g., in a script): `dynamotd -check`
- List all CLI flags: `dynamotd -help`

### Date format

By default, dates are formatted as `2026-10-27 22:30:00 CET` (`iso`). To use `Oct 27, 2026, 10:30:00 PM CET` across all rows instead, add:

```yaml
date_format: en_US
```

### Per-user config

If `~/.dynamotd/dynamotd.yaml` exists, it is used instead of `/etc/dynamotd.yaml` when you run `dynamotd` manually.

It is not used for the MOTD shown by PAM on login, because dynamotd runs as root then. To see your own config on login, add `dynamotd` to your shell's login file (e.g., `~/.profile`). The global MOTD will still be shown before it unless disabled.

### Row types

Use these row types in the `rows` list. For rows with thresholds, `warning` turns the value yellow and `critical` turns it red.

| Row type | Shows | Settings (defaults) |
|---|---|---|
| `timestamp` | Current date and time | — |
| `fqdn` | Fully qualified domain name | — |
| `ip` | Local and external IPv4/IPv6 (IPv6 only if present; shown once as `Public IPv4` if identical) | `external: true` — fetch external IP ([details](#privacy-and-network-requests)) |
| `uptime` | Time since the last boot | `warning: 90`, `critical: 365` (days) |
| `distro` | Distro name, version, and support end date ([details](#distro-end-of-life)) | `warning: 90`, `critical: 0` (days of support left) |
| `updates` | Pending security updates — only if any (`apt` or `dnf`; [details](#pending-updates)) | `regular: false` — also show when only non-security updates exist |
| `users` | Other logged-in users — only if any | — |
| `reboot` | Required reboot — only if needed (package flag on Debian/Ubuntu; newer installed kernel on other distros) | — |
| `clock` | Unsynchronized clock — only if not synced (Linux only, same check as `timedatectl`) | — |
| `cores` | Number of CPU cores and clock speed | — |
| `load` | 1/5/15m load averages and CPU core count | `warning: 0.9`, `critical: 1.1` (per core) |
| `cpu` | CPU busy % (`user`/`kernel`), plus `iowait` and VM `steal` when above `show` (Linux only) | `warning: 85`, `critical: 95` (% busy, when load is high)<br>`iowait: {show: 5, warning: 10, critical: 25}` (%)<br>`steal: {show: 2, warning: 5, critical: 15}` (%) |
| `memory` | RAM usage, and swap usage if swap exists¹ | `warning: 90`, `critical: 95` (% RAM)<br>`swap: {warning: 50, critical: 80}` (% swap) |
| `temperature` | Hottest CPU and disk temperatures — only when a sensor reaches its threshold; uses sensor limits when available unless custom `warning`/`critical` are set | `warning: 80`, `critical: 90` (°C), `always: false` |
| `oomkills` | Processes killed by the OOM killer since boot — only if any² | — |
| `topprocesses` | Top CPU, disk I/O (Linux only), and RAM processes — only when there is a problem ([details](#top-processes)) | `load: 0.9` (per core)<br>`cpu: {warning: 85, critical: 95}` (%)<br>`io: {warning: 10, critical: 25}` (%)<br>`memory: 90` (%)<br>`oom: {warning: 90, critical: 95}` (%)<br>`count: 3`, `always: false` |
| `diskspace` | Space usage of `/` and any writable filesystem reaching the space or inode warning threshold (inodes shown only when ≥ warning) | `warning: 75`, `critical: 90` (% space)<br>`inodes: {warning: 75, critical: 90}` (% inodes)<br>`always: ["/"]`<br>`others: true` (include other filesystems) |
| `failedunits` | Failed systemd units — only if any | — |
| `command` | First line of a custom command's output ([details](#custom-commands)) | `label`, `run` (both required) |
| *(empty)* or `emptyLine` | Blank separator line | — |

<sup>¹ On Linux, some installed RAM is reserved at boot, so the percentage is calculated from the remaining usable RAM.</sup><br>
<sup>² Shows the last kill's timestamp and process name when the kernel log is readable (requires root); if it has rolled out of the log buffer, it shows that it happened before the oldest entry. Colored red if within the last 24h, yellow if earlier.</sup>

### Top processes

`topprocesses` only shows a row when its corresponding resource is under pressure (set `always: true` to display all three rows even when healthy). Dynamotd itself is excluded.

| Row | Shown when (defaults) | Highlighting | Notes |
|---|---|---|---|
| **Top CPU** | All cores ≥ `85%` busy (`cpu`) **and** load ≥ `0.9` per core (`load`) | Yellow if a process uses ≥ 25% of all cores; red if total busy ≥ `95%` | Per-process % is relative to a single core (like `top`), so the row ends with total capacity, e.g. `(of 400%)` for 4 cores. |
| **Top I/O** | ≥ `10%` of CPU time spent waiting for disk (`io`) | Yellow if responsible for ≥ 25% of reads/writes; red if wait ≥ `25%` | Linux only; reading other users' process I/O requires root. Processes stuck waiting without I/O are shown as `waiting`. |
| **Top RAM** | RAM usage ≥ `90%` (`memory`) or free swap is running low | Yellow at ≥ `90%`, red at ≥ `95%` (`oom`) | Calculated as `used / (used + available RAM + free swap)` where `used` is the process's RAM + swap (90% ≈ 11% headroom, 95% ≈ 5%). Service/container memory limits are not considered. |

### Distro end of life

The `distro` row shows when your distribution's support ends using data from [endoflife.date](https://endoflife.date) for: AlmaLinux, Alpine, Amazon Linux, CentOS (and Stream), Debian, Devuan, Fedora, Linux Mint, NixOS, openSUSE Leap, Oracle Linux, Pop!_OS, RHEL, Rocky Linux, SLES, and Ubuntu. Other distros show only their name and version.

If the machine has paid extended support, that end date is shown instead. Detection is supported for:
- **Ubuntu ESM (Ubuntu Pro)** — via its `esm-infra` apt source (if the Pro subscription expires earlier, that date is shown).
- **Debian ELTS (Freexian)** — via its apt source.
- **RHEL ELS** — via its enabled repository in `/etc/yum.repos.d/redhat.repo`.
- **SLES LTSS** — via its registered product in `/etc/products.d/`.

EOL data is fetched at most once a day and cached in `/var/cache/dynamotd/` (or your user cache directory when not run as root). If fetching fails, the cached data is reused even if older.

### Pending updates

The `updates` row reads only the package lists already on the machine—it does not make network requests.

- Lists are refreshed daily by default on Ubuntu and `dnf`-based distros. On Debian, this requires a package like `unattended-upgrades`; otherwise, run `apt update` manually so new updates are detected. If lists have never been downloaded, the row says so.
- Because checking updates can take a few seconds, it runs in the background and caches the result in `/var/cache/dynamotd/` until installed packages or package lists change. The first login after a change may note that updates are still being checked.
- An update counts as a security update if it (or any skipped intermediate version) comes from a security repository (`apt`), or is listed in repository security advisories (`dnf`). Some distros (e.g., CentOS Stream) don't publish security advisories—set `regular: true` there.
- To disable update checks, remove `updates` from `rows` in your config (starting from [dynamotd.yaml](./dynamotd.yaml) if you don't have one yet).

### Privacy and network requests

Dynamotd sends no telemetry. By default, it makes only two external requests, both of which can be disabled:

1. **[icanhazip.com](https://major.io/p/a-new-future-for-icanhazip/)** (run by Cloudflare), on each login — fetches the server's external IP. To disable it and show only the local IP:
   ```yaml
   rows:
     - ip:
         external: false
   ```
2. **[endoflife.date](https://endoflife.date)**, at most once a day — fetches [distro EOL dates](#distro-end-of-life). The request includes the distro name, but not its version. To disable it, remove the `distro` row.

As with any HTTP request, these services see your server's IP address. Checking [pending updates](#pending-updates) makes no network requests.

### Custom commands

Use the `command` row type to display the output of any shell command, e.g.:

```yaml
rows:
  - command:
      label: Containers
      run: docker ps -q | wc -l
```

Commands run via `/bin/sh` and the first line of stdout is displayed. Exit codes follow the [Nagios plugin guidelines](https://nagios-plugins.org/doc/guidelines.html#AEN78), so existing plugins work as-is: `0` → normal, `1` → warning (yellow), `2` or other → critical (red). Commands that exceed `timeout` are killed and shown as `timed out`.

> [!IMPORTANT]
> Because commands run as the user executing dynamotd (usually `root` on login), any config file containing `command` rows must be owned by that user and must not be writable by group or others.

## Troubleshooting

### Dynamic MOTD is not shown on login

There can be multiple reasons for this. A common one is [SSH connection multiplexing](https://blog.plover.com/Unix/sshd.html) (`ControlPath`, `ControlMaster`, `ControlPersist` in your SSH config): the MOTD is only shown when the initial connection is created, not when subsequent sessions reuse it.

### OOM kills row doesn't show when the last kill happened

The timestamp and process name come from the kernel log, which on most distros only `root` can read. They appear when dynamotd runs on login (as root) or when you run it with `sudo`.

## Contributing

**Requirements:** Go 1.26+

**Build for your current OS/arch** (an explicit output name is needed because `dynamotd` is a directory):

```sh
go build -o dynamotd-dev
```

**Build all release binaries and packages locally** (requires [GoReleaser](https://goreleaser.com) v2.6+):

```sh
goreleaser release --snapshot --clean
```

**Run tests and linter** (requires [golangci-lint](https://golangci-lint.run)):

```sh
go test ./...
golangci-lint run
```

**Add a new row type:** create a file in [plugins/](./plugins) with a function returning a `dynamotd.Row` and register its config name in `init()` (see the existing plugins for examples).

**Regenerate screenshots** (requires ImageMagick, `pngquant`, and the Monaco font included in macOS):

```sh
tools/screenshots/generate.sh
```

**Release:** push a `v*` tag—GitHub Actions builds the binaries and packages and creates a draft release.

**Pre-commit hooks (optional):** [pre-commit](https://pre-commit.com) is configured in [.pre-commit-config.yaml](./.pre-commit-config.yaml).

## License

[MIT](./LICENSE)
