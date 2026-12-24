---
bump: patch
---

# Changes merged after a release are in the next one

A change entry was put into a release by the date of its commit. Work committed before `1.0.1` but merged after it was listed under `1.0.1`, where it was not, and `chagg release` said there was nothing to release.

An entry now belongs to the first release whose history contains the commit that added it. Hotfix releases from older branches, tags added later and rebased pull requests are right too. So are fixes cherry-picked to a hotfix release whose branch is merged back, and changes that were reverted before a release and added again after it. Entries you move to another folder keep their release.

If your changelog has such an entry, it moves to the release that really brought it.
