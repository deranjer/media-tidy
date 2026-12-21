# Resource audit

What Media Tidy asks of HolyArrs and of your disks, how often, and what this
audit changed. "Before" is the first build of 1.0.0, "after" is the 1.0.0
that this file ships with.

## In short

- **Idle:** about 5 calls a minute, all of them waiting for work. No file
  reads, about 0.01% of one CPU core, 20 to 40 MB of memory.
- **A page left open:** nothing more than idle. Pages only ask again while a
  change is running, and not while the browser tab is hidden.
- **Changing a file:** the file is read about once and written once.

## Before and after

| | Before | After |
|---|---|---|
| Calls a minute, idle | 4.8 | 4.8 |
| Tracks page opened and left open for a minute | 12 calls | 13 calls |
| Fix blocked imports, opened and left open for a minute, nothing to fix | 14 calls | 11 calls |
| Page calls a minute while a change runs | 170 | 72 |
| Changing a 2.5 GB file: data read | 7.4 GB | 3.2 GB |
| Changing a 2.5 GB file: CPU time | 9.8 s | 5.9 s |
| Most memory used | 45 MB | 42 MB |
| Changing a 3 GB file with small frames: data read | 11.0 GB | 5.7 GB |
| 25 fixable and 25 other refused imports: first look | 104 calls | 54 calls |
| The same, pressing Fix | 55 calls | at most 5 calls |
| The same, the next look after pressing Fix | 51 calls | 3 calls |
| Tracks page of a show with 100 files, second look | 6.6 MB read | 7 kB read |
| Applying your rules to a season of 6 episodes | 6 rescans | 1 rescan |

How these were measured:

- Idle, open pages, the 2.5 GB file and memory: on HolyArrs 1.4.12, from its
  own log of plugin calls and from Linux's counters for the plugin's process.
- The 3 GB file and CPU time: with the `mediatidy` command, in a Linux
  container, one run each with the file already in memory. Inside HolyArrs CPU
  time swung too much to compare: 7.3 s before, 3.6 to 10.2 s in three runs
  after.
- The Tracks page makes the same calls as before. The one extra is the
  waiting call falling inside that minute.
- The long Review and the 100 files: in tests against a stand-in for HolyArrs
  (`blocked/scale_test.go` is one of them), with tiny files. Covers are not
  counted. A minute after the last look, titles are asked for again.
- The rescans before are read from the code, one for each file. After is
  counted in `manual/season_test.go`.
- The new files were compared byte for byte with the ones the old code wrote,
  for four videos: they are the same.

HolyArrs allows a plugin 600 calls a minute.

## Every call to HolyArrs

| Call | When | How often |
|---|---|---|
| `GET plugin-hooks/import-check` | always | one open call, renewed every 25 s when nothing comes |
| `POST plugin-hooks/import-check` | HolyArrs asks about a download | once for each question |
| `GET plugin-hooks/pages` | always | as above, plus once for each file of a page |
| `POST plugin-hooks/pages` | a page file is asked for | once for each page, logo, cover or progress check |
| `PUT plugin-hooks/pages` | start | once |
| `GET library-folders` | a page needs a folder | at most every 5 minutes |
| `GET titles/{id}/copies` | Tracks page, Apply, Use my rules | once each |
| `GET titles/{id}` and `copies` | Fix blocked imports | once for each title shown, kept for a minute |
| `GET needs-decision`, `downloads/view` | Fix blocked imports, pressing Fix | once each |
| `GET downloads` | the same, only when an import could be fixed | once |
| `GET artwork/…` | a cover that isn't kept yet | once a week for each title |
| `POST manual-import/scan` | a fix that replaces a file | twice for each fix |
| `GET titles/{id}/copies` | a fix, before writing and before importing | twice for each fix |
| `POST manual-import` | the import at the end of a fix | once |
| `POST titles/{id}/rescan` | files of a title changed, or Undo | once a title, after its last waiting file, or every 5 minutes in a long run |

Settings and folders come with the start of the plugin, not from calls.
Progress is checked every 2 seconds while a change runs. Each check is two
calls: HolyArrs hands the question over, and the plugin answers it.

## Every use of the disk

| What | When | How much |
|---|---|---|
| Reading a file's tracks | a page shows it, a new download arrives | the start of the file, about 70 kB; pages remember it until its size or date changes |
| Changing a file | Apply, a fix, a new download | one read of the file, one write of the new one |
| Checking the new file | after each change | its frame headers; small frames are read along with them |
| Looking for a download's video | Fix blocked imports, when HolyArrs doesn't list its files | that download's folder, 5,000 entries at most |
| Kept originals | hourly | a look at the plugin's records; only the old Media Manager folder is walked |
| State files | a change starts, ends or is queued | a few kB |
| Covers | first look | about 20 kB each, deleted after a week |

Only one file is rewritten at a time, whichever part of the plugin asked.

## What was changed

1. **Source files were read twice.** The headers of each cluster were read,
   then the same part of the file again to copy it. It is now read once.
2. **Checking read the whole new file.** Large frames are now skipped.
3. **Pages read unchanged files again.** All pages now share one memory of
   what files hold.
4. **Titles were looked up that no track change can help.** Those are left
   out before anything is asked about them.
5. **Pressing Fix forgot every title.** It now forgets only its own.
6. **Progress was checked every second,** also in hidden tabs. Now it is every
   2 seconds, and only in a tab you can see.
7. **Covers all loaded at once.** They now load as you scroll to them, and a
   title without one is not asked about again for 10 minutes.
8. **A season caused a rescan for each episode.** For a show, each one also
   looks its episodes up online.
9. **Covers were kept for good.** They are now cleaned up.

Two things came along with this. A show with too many files to read in the
seconds HolyArrs gives a page now shows what it has read so far and goes on
from there on reload. The import check also no longer reads a download's
state while it is being changed.

## Left as it is

- The two waiting calls are how HolyArrs hands work to plugins, and it sets
  the 25 seconds.
- The new file is always checked. Skipping that would save reads, but a
  damaged copy could take the place of a good file.
