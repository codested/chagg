---
bump: patch
---

# The install script works on Windows and never installs an unchecked download

`install.sh` now works in Git Bash on Windows, also for releases that are already out. It installs to `~/bin` there, so it needs no administrator rights.

On every system, the script stops when the checksum of the download is missing, can't be computed or doesn't match. Before, it only warned about a missing one. It also creates the directory given with `--dir`, and explains what to do when it can't write there and `sudo` doesn't exist.
