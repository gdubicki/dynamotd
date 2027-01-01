# Dynamotd

This app provides a [MOTD (Message Of The Day)](https://en.wikipedia.org/wiki/Motd_(Unix)) optimized to show the info you actually need.

It focuses on being easy to understand and helping you troubleshoot server issues.   

## Screenshots

Example for a server with no issues:

<img src="https://raw.githubusercontent.com/gdubicki/dynamotd/main/screenshot-all-good.png" width="760px" alt="screenshot of a server without problems">

When there are problems, they are shown in yellow and red, and some rows appear only then:

<img src="https://raw.githubusercontent.com/gdubicki/dynamotd/main/screenshot-all-problems.png" width="885px" alt="screenshot of a server with all kinds of problems">

## Features

* **Useful default info** - CPU, memory, disk, etc.
* **Shows problems only when there are any** - pending security updates, required reboot, failed systemd units, OOM kills, unsynchronized clock, etc.
* **Semantic colors** - <span style="color:red">red</span> → problem, <span style="color:yellow">yellow</span> → warning, <span style="color:green">green</span> → ok.
* **Fast** - native, generating all the rows concurrently,
* **Never blocks your login** - 1s timeout on rows (configurable), f.e. because of a broken DNS, are shown as "timed out",
* **Customizable** - reorder or remove rows, change the thresholds, add rows with the output of your own commands,
* **Easy to install and remove** - install script, static binaries, packages for Debian/Ubuntu and RedHat/Rocky/Fedora, etc.

## Installation

On Linux, run:
```
curl -fsSL https://github.com/gdubicki/dynamotd/releases/latest/download/install.sh | sudo sh
```
[The script](./install.sh) downloads the latest binary, compares its checksum, installs it as `/usr/local/bin/dynamotd` and [makes it shown on login](./docs/dynamotd-install.md). Run it again to upgrade.

Log in from another terminal to check it.

To stop showing it on login, run `sudo /usr/local/bin/dynamotd uninstall`. It doesn't remove the binary and the config.

If you prefer to check everything first, or to use the `.deb` or `.rpm` package, see [Manual installation](./docs/manual-installation.md).

## Configuration

See the example config in [dynamotd.yaml](./dynamotd.yaml).

If there is an issue with the config, then it's shown in red at the top of the MOTD, followed by the default rows, except for what requires [network requests](#network-requests). To only check the config, f.e. in a script, run `dynamotd -check`.

### Date format

By default, the dates are shown like `2026-10-27 22:30:00 CET`. To show them like `Oct 27, 2026, 10:30:00 PM CET` in all the rows, add this to your config:
```yaml
date_format: en_US
```

### Row types

These are the row types you can use in the `rows` list. Some of them have settings, which you can change like this:
```yaml
rows:
  - memory:
      warning: 80
      critical: 90
```
The `warning` and `critical` thresholds define when the value is shown in yellow or red.

| Row type             | Shows                                                                                                                                                                                                                                                                                                                                                             | Settings (defaults)                                                                                                                                                                                                 |
|----------------------|-------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| `timestamp`          | Current date and time                                                                                                                                                                                                                                                                                                                                             | -                                                                                                                                                                                                                   |
| `fqdn`               | Fully qualified domain name                                                                                                                                                                                                                                                                                                                                       | -                                                                                                                                                                                                                   |
| `ip`                 | Local and external IPv4 and IPv6 (the latter only if the machine has it), shown once if they are the same ("Public IPv4")                                                                                                                                                                                                                                         | `external: true` - whether to get the external IP, see [Network requests](#network-requests)                                                                                                                        |
| `uptime`             | Time since the last boot                                                                                                                                                                                                                                                                                                                                          | `warning: 90`, `critical: 365` - in days                                                                                                                                                                            |
| `distro`             | Distro name and version, and when its support ends - see below                                                                                                                                                                                                                                                                                                    | `warning: 90`, `critical: 0` - in days of support left                                                                                                                                                              |
| `updates`            | Number of pending security updates - only if there are any, and only on distros using apt or dnf - see below                                                                                                                                                                                                                                                      | `regular: false` - whether to show it also when there are only other updates                                                                                                                                        |
| `users`              | Who else is logged in - only if anyone is                                                                                                                                                                                                                                                                                                                         | -                                                                                                                                                                                                                   |
| `reboot`             | That a reboot is required - only if it is: on Debian and Ubuntu if any package requires it, on other distros if the most recently installed kernel is not the running one                                                                                                                                                                                         | -                                                                                                                                                                                                                   |
| `clock`              | That the clock is not synchronized - only if it isn't, and only on Linux. Determined the same way as in `timedatectl`.                                                                                                                                                                                                                                            | -                                                                                                                                                                                                                   |
| `cores`              | Number of CPU cores and their clock speed                                                                                                                                                                                                                                                                                                                         | -                                                                                                                                                                                                                   |
| `load`               | Load averages and number of CPU cores                                                                                                                                                                                                                                                                                                                             | `warning: 0.9`, `critical: 1.1` - per CPU core                                                                                                                                                                      |
| `cpu`                | How busy the CPUs are (running programs' code - "user", or the kernel's), how much time they wait for the disk, and how much time the hypervisor gives to other VMs instead of this one - "stolen" (the last two only on Linux, and only if they reach the `show` threshold)                                                                                      | `warning: 85`, `critical: 95` - busy, only if the load is high, `iowait: {show: 5, warning: 10, critical: 25}`, `steal: {show: 2, warning: 5, critical: 15}` - in %                                                 |
| `memory`             | RAM usage, and swap usage - only if there is any swap. On Linux some of the installed RAM is reserved at boot, so the % is of the rest of it.                                                                                                                                                                                                                     | `warning: 90`, `critical: 95` - in % of RAM used, `swap: {warning: 50, critical: 80}` - in % of swap used                                                                                                           |
| `oomkills`           | Number of processes killed by the OOM killer since boot - only if there were any, with when the last one was killed and its name (if the kernel log is readable, which requires root; if the kill is no longer in the kernel's log buffer, then at least that it happened before the oldest entry there) - in red if it was in the last 24h, in yellow if earlier | -                                                                                                                                                                                                                   |
| `topprocesses`       | The processes using the most CPU, the disks (only on Linux) and the most RAM, except dynamotd itself - each only if there is a problem with it, see [Top processes](#top-processes)                                                                                                                                                                               | `load: 0.9` - per core, `cpu: {warning: 85, critical: 95}`, `io: {warning: 10, critical: 25}`, `memory: 90`, `oom: {warning: 90, critical: 95}` - in %, `count: 3` - number of processes, `always: false`           |
| `diskspace`          | Disk space usage of `/`, and of any other writable filesystem that reached the warning threshold for space or inodes. Inodes usage is shown only if it reached its warning threshold.                                                                                                                                                                             | `warning: 75`, `critical: 90` - in % of space used, `inodes: {warning: 75, critical: 90}` - in % of inodes used, `always: ["/"]` - filesystems always shown, `others: true` - whether to show the other filesystems |
| `failedunits`        | Failed systemd units - only if there are any                                                                                                                                                                                                                                                                                                                      | -                                                                                                                                                                                                                   |
| `command`            | First line of the output of a custom command, see below                                                                                                                                                                                                                                                                                                           | `label` and `run` - both required                                                                                                                                                                                   |
| empty or `emptyLine` | Empty line                                                                                                                                                                                                                                                                                                                                                        | -                                                                                                                                                                                                                   |

Check out all the available command-line arguments by running `dynamotd -help`.

### Per-user config

If you have your own `~/.dynamotd/dynamotd.yaml`, then it is used instead of `/etc/dynamotd.yaml` when you run `dynamotd` yourself.

It is not used for the MOTD shown by PAM on login though, as dynamotd runs as root then. To see your own one on login, add `dynamotd` to your shell's login file, f.e. `~/.profile`. The global MOTD will still be shown before it, unless it's disabled.

### Top processes

The processes using the most CPU are shown when all the cores together are at least 85% busy (`cpu`), and the load is high too (`load`, per core), as a short spike is not a problem. The ones using at least 25% of all the cores are in yellow, or in red if the cores are at least 95% busy.

Their CPU usage is in % of a single core, like in `top`, so the row ends with how much all the cores are, f.e. "(of 400%)" for 4 of them.

The processes reading from and writing to the disks the most are shown when at least 10% of the time of all the cores is spent waiting for the disks (`io`), which is shown in the `cpu` row. The ones responsible for at least 25% of all the reads and writes are in yellow, or in red if the waiting takes at least 25% of the time. The processes that are stuck waiting without reading or writing anything are shown as "waiting". This works only on Linux, and only root can see how much the processes of the other users read and write.

The processes using the most RAM are shown when at least 90% of it is used (`memory`), or when the free swap is running out too. The ones that are close to running out of memory are in yellow, and the ones that are very close to it in red (`oom`). It's calculated as `used / (used + available RAM + free swap)`, where `used` is the RAM and swap used by the process. So 90% means that the process would run out of memory if it grew by about 11%, and 95% - by about 5%. Lower limits set for a service or a container are not taken into account.

To show all these rows also when there are no problems, use `always: true`.

### Distro end of life

The `distro` row shows when the distro's support ends using the data from [endoflife.date](https://endoflife.date), for AlmaLinux, Alpine, Amazon Linux, CentOS (and Stream), Debian, Devuan, Fedora, Linux Mint, NixOS, openSUSE Leap, Oracle Linux, Pop!_OS, RHEL, Rocky Linux, SLES and Ubuntu. For the other distros it shows only their name and version.

If the machine has the paid extended support, then the end of it is shown instead. It's detected for:
* Ubuntu ESM (Ubuntu Pro) - by its `esm-infra` apt source; if the Pro subscription ends earlier, then its end is shown,
* Debian ELTS (by Freexian) - by its apt source,
* RHEL ELS - by its repository enabled in `/etc/yum.repos.d/redhat.repo`,
* SLES LTSS - by its product registered in `/etc/products.d/`.

The data is fetched from endoflife.date at most once a day and cached in `/var/cache/dynamotd/` (or in your user's cache directory when not run as root). If it can't be fetched, the cached data is used, even if it's older.

### Pending updates

The `updates` row uses only the package lists that are already on the machine. They are refreshed daily by default on Ubuntu and on the distros using dnf. On Debian this requires f.e. the `unattended-upgrades` package - without it run `apt update` yourself, as with old lists the new updates are not shown. If the lists have never been downloaded, then the row says so.

As checking for the updates may take a few seconds, it's done in the background, and the result is cached in `/var/cache/dynamotd/` until the installed packages or the package lists change. So the first login after such a change may only show that the updates are still being checked.

An update is a security one if it, or any version that it skips, comes from a security repository (apt), or if it's listed in the repository's security advisories (dnf). Some distros, f.e. CentOS Stream, don't publish the latter - use `regular: true` there.

To disable checking for the updates, remove `updates` from the `rows` in your config. If you don't have one yet, then start with a copy of the [example config](./dynamotd.yaml).

### Network requests

By default dynamotd makes requests to:

* [icanhazip.com](https://major.io/p/a-new-future-for-icanhazip/), run by Cloudflare, on every login - to get the external IP. To disable it and show only the local IP, use:
```yaml
rows:
  - ip:
      external: false
```
* [endoflife.date](https://endoflife.date), at most once a day - to get [the EOL dates](#distro-end-of-life) of your distro. The requests contain the name of the distro, but not its version. To disable it, remove the `distro` row.

As with any request, these services can see the IP address of your server. Checking for the [pending updates](#pending-updates) doesn't make any requests.

### Custom commands

To show the output of any command, use the `command` row type, f.e.:
```yaml
rows:
  - command:
      label: Containers
      run: docker ps -q | wc -l
```
The command is run with `/bin/sh` and the first line of its output is shown. Its exit code determines the color, like for the [Nagios plugins](https://nagios-plugins.org/doc/guidelines.html#AEN78), so you can use them as is: 0 - normal, 1 - warning (yellow), 2 and other - critical (red). Commands that don't finish within the `timeout` are killed and shown as "timed out".

As the commands are run as the user running dynamotd, usually root, the config file with them must be owned by root (or that user) and not writable by group or others.

## Troubleshooting

**Problem**: dynamic MOTD is not shown during login.

**Solution(s)**: there could be multiple reason for this.

One of them is if you use SSH multiplexing (`ControlPath`, `ControlMaster`, `ControlPersist` in your SSH config) - then the MOTD will be shown only during creation of the first connection to the server. Read more about it [here](https://blog.plover.com/Unix/sshd.html).

**Problem**: the OOM kills row shows only their number, without when the last one happened.

**Solution**: that info comes from the kernel log, which on most distros only root can read. It is shown when dynamotd runs on login, as it runs as root then, and when you run it with `sudo`.

TODO: expand this section as more cases are identified.

## Contributing

Requirements:
* Go v. 1.26+

How to build for your current OS and arch (the output name is needed, as `dynamotd` is a directory):
```
go build -o dynamotd-dev
```

How to build all the release binaries and packages locally (requires [GoReleaser](https://goreleaser.com) v2.6 or newer):
```
goreleaser release --snapshot --clean
```

How to run tests and the linter (requires [golangci-lint](https://golangci-lint.run)):
```
go test ./...
golangci-lint run
```

How to add a new row type: create a file in [plugins/](./plugins) with a function returning a `dynamotd.Row` and register it under a name (to be used in the config file) in an `init()` function - see the existing plugins.

How to regenerate the screenshots above after changing the output (requires ImageMagick, pngquant and the Monaco font, included in macOS):
```
tools/screenshots/generate.sh
```

How to release: push a `v*` tag. GitHub Actions will build the binaries and packages and create a draft release.

Optional, but recommended: use [pre-commit](https://pre-commit.com) and install the apps used by our config.

## License

[MIT](./LICENSE)
