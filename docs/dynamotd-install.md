# What `dynamotd install` does

It makes dynamotd shown on login. To only see what it would change, run it with `-dry-run`.

* On Debian and Ubuntu it only creates a script, `/etc/update-motd.d/50-dynamotd`, like the one in the `.deb` package. You may want to disable the other scripts in that directory with `chmod -x` and empty the static `/etc/motd` though.

* On the other distros it adds this line to `/etc/pam.d/sshd`, after the one with `pam_motd.so`, which shows the static MOTD:
```
session    optional     pam_exec.so stdout /usr/local/bin/dynamotd -force-color
```
  It's `optional`, so you can log in even if it fails. The previous version of the file is saved in `/var/lib/dynamotd/backups/`.

It doesn't change anything if dynamotd is already shown on login, also when you have added it yourself to the files in `/etc/pam.d/` or to a script in `/etc/update-motd.d/`. `dynamotd uninstall` removes also the lines that you have added to the former, but not your own scripts, as they may do other things too. If you have replaced the `pam_motd.so` line with dynamotd, then restore it yourself.

It refuses to use a binary that users other than root can change, as it would let them run anything as root.

If you prefer plain black-and-white output, use `dynamotd install -no-color`.

To disable the script from the `.deb` package, you can also just delete it - package upgrades won't restore it. If you already run dynamotd from `/etc/pam.d/`, then the package removes that script itself, so the MOTD isn't shown twice.
