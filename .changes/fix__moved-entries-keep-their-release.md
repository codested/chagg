# A moved change entry keeps its release

Moving a released entry to another folder, for example `.changes/1.2.0/`, no longer makes it an unreleased change again. It also keeps its ID, so edits and translations made on chagg.dev stay with it. `chagg generate` now agrees with `chagg check`.

An entry counts as moved when it keeps its file name and most of its text and stays in its module, or when the whole module moved. An entry with another name or in another module is new. When Git takes too long to read the history, chagg now stops with an error instead of listing every entry as unreleased.
