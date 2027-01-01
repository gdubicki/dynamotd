# Manual installation

Use this if you prefer to check everything first, or to use the `.deb` or `.rpm` package. Otherwise, see the [simpler way](../README.md#installation).

1. Download the latest binary for your OS and arch and make it executable, f.e. for Linux on AMD64:
```
sudo curl -fL https://github.com/gdubicki/dynamotd/releases/latest/download/dynamotd-linux-amd64 -o /usr/local/bin/dynamotd && sudo chmod 755 /usr/local/bin/dynamotd
```
As it will run as root on every login, it's worth verifying that the binary was built by this repo's GitHub Actions from its source code, using the [GitHub CLI](https://cli.github.com/):
```
gh attestation verify /usr/local/bin/dynamotd --repo gdubicki/dynamotd
```
Or at least compare its checksum with the `checksums.txt` file from the same release.

The Linux binaries are static, so they work on any distro. Alternatively, install the `.deb` or `.rpm` package from the [latest release](https://github.com/gdubicki/dynamotd/releases/latest) - it installs the binary as `/usr/bin/dynamotd` and the example config as `/etc/dynamotd.yaml`.

2. (Optionally) Configure with `/etc/dynamotd.yaml` file, or any file passed with `-config`. See the example config in [dynamotd.yaml](../dynamotd.yaml). For a config of a single user see [Per-user config](../README.md#per-user-config).

3. Make it shown on login. If you installed the `.deb` package on Debian or Ubuntu, then there is nothing to do. Otherwise, see what would be changed:
```
dynamotd install -dry-run
```
and do it:
```
sudo "$(command -v dynamotd)" install
```
(with just `sudo dynamotd` some distros, f.e. RHEL, don't find the commands in `/usr/local/bin`). See [what it does](./dynamotd-install.md).

Then log in from another terminal to check it, before you close the current session.

To stop showing it on login, run `sudo "$(command -v dynamotd)" uninstall`, which also has the `-dry-run` option. It doesn't remove the binary and the config.
