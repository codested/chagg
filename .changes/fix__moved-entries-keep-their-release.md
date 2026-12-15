# A moved change entry keeps its release

Moving a released entry to another folder, for example `.changes/1.2.0/`, no longer makes it an unreleased change again. It also keeps its ID, so edits and translations made on chagg.dev stay with it. `chagg generate` now agrees with `chagg check`.

An entry moved to another module counts as new there. When a file name is used again after a move, the new file is a new entry.
