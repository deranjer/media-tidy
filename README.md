<img src="icon.svg" width="96" alt="">

# Media Tidy

A [HolyArrs](https://github.com/HolyArrs/HolyArrs) plugin that removes,
reorders and renames the audio and subtitle tracks in MKV, MP4, M4V and MOV files, without
re-encoding. Picture and sound stay exactly as they were, and a file takes
about as long as copying it.

- **New downloads** are cleaned before import, by the languages you list.
- **Files you already have** can be changed by hand from a title's More menu.
- **Imports blocked over language** can be fixed and imported from one page.

It is one small Go program with no other dependencies. It needs HolyArrs
1.4.2 or newer.

## Install

1. In HolyArrs, open **Add-ons**, then **Plugins**, and install Media Tidy.
2. Pick its folders. Each one is only needed for what it does:

   | Folder | Access | For |
   |---|---|---|
   | Movies, TV shows | read and write | The Tracks page, and Fix blocked imports. Either can hold any Library folder |
   | Downloads | read only | Cleaning new downloads, and Fix blocked imports. The folder your download client saves to |
   | Cleaning space | read and write | Cleaning new downloads. An empty folder, best on the same disk as your Library |

3. Approve what it asks for (see [Permissions](#permissions)).
4. Open its settings and list the languages to keep. Until you do, every
   language is kept.

## Cleaning new downloads

Each finished download is checked before HolyArrs imports it. If its supported media files
have tracks to drop, reorder or rename under your settings, Media Tidy writes a
cleaned copy to Cleaning space, reads it back to check it, and HolyArrs imports
that copy. Meanwhile Downloads shows the download as Processing.

The download itself is never changed, so it keeps seeding. A download that
needs nothing, has no supported media files, or can't be cleaned is imported as it is.

## The Tracks page

On any movie or show, choose **More**, then **Tracks**. It lists the tracks of
each file:

- Untick a track to drop it, and use the arrows to reorder.
- Pick the default audio and subtitle track, and which subtitles are forced.
- Type a name, or press **Tidy names** for clean English ones.
- Press **Use my rules** to fill it all in from your settings.

Then press **Apply**. **Apply my rules to N files** does a whole show at once.

The file is written anew beside the old one, checked, and swapped in. The
original moves to `.media-tidy-trash` at the top of its Library folder, for the
days you set. **Put the original back** restores it.

## Fix blocked imports

HolyArrs stops a download when its audio isn't in the language you asked for.
Often the language is there, but the track has no language tag or a wrong one.
This page lists those downloads. Those stopped for any other reason are left out.

1. Set the right language on each track. It is filled in already where the
   track's name says it.
2. Press **Fix**. Media Tidy writes a corrected copy into a hidden folder in
   your Library, checks that it has the languages the title needs, and has
   HolyArrs import it.

When the title already has a file, the page shows both, and the button reads
**Fix and replace**. The old file goes to HolyArrs' Recently deleted. It won't
replace a protected file, or any file when HolyArrs is set to delete replaced
files at once.

To keep the page at hand, turn on its **In the sidebar** switch in the plugin's
details.

## Settings

| Setting | At first | What it does |
|---|---|---|
| Clean new downloads | On | Off imports every download as it is |
| Audio languages to keep | empty | Comma-separated, in the order you want, such as `en, ja`. Empty keeps every language |
| Keep audio with no language | on | |
| Drop commentary audio | off | |
| Default audio track | First kept track | Or leave as is |
| Subtitle languages to keep | empty | Same as for audio |
| Keep subtitles with no language | off | Only counts when you list languages |
| Drop SDH / hearing-impaired subtitles | off | |
| Drop forced subtitles | off | |
| Default subtitle track | Leave as is | Or none, the forced track, or the first kept track |
| Track names | Leave as is | Tidy up turns `Inglés DD+ 5.1 @ 1024 kb/s` into `English DD+ 5.1` |
| Chapter names | Leave as is | Tidy up turns `Capítulo 01` into `Chapter 1`. Real chapter titles stay |
| Keep originals for (days) | 14 | How long the Tracks page keeps the file it replaced |

Tidying looks each word of a name up in lists of language names and common
terms, then writes the name again from the track's real language, codec and
channels. A name with a word it doesn't know is left alone.

## Limits

- Supported containers are Matroska (MKV, MK3D, MKA, MKS, WebM) and regular,
  self-contained MP4, M4V and MOV. Other files are left as they are.
- Fragmented MP4, encrypted tracks, external media references and unsupported
  container layouts are refused. MP4 and MOV preserve chapters, including
  QuickTime chapter tracks. Chapter name tidying is available in Matroska.
- MP4/MOV use track-enabled flags for default tracks. Whole-track forced
  subtitle editing is available for MP4 timed text (tx3g). The forced control
  is disabled for subtitle types without that flag.
- It never re-encodes, so it can't change a codec or the number of channels.
- Changing a file needs free disk space for a second copy of it.
- One file is rewritten at a time.
- A file is never left without audio: if no track matches, all audio is kept.
- Encrypted Matroska files are refused.
- If your Library file is a hard link to a download, the changed file is a new
  file, so the two no longer share space.

## Permissions

It contacts no websites, and sends nothing anywhere but to your own HolyArrs.

| Permission | Why |
|---|---|
| `sources.import-check` | To look at a finished download before import |
| `sources.import-replace` | To hand HolyArrs the cleaned copy instead |
| `pages.add` | The Tracks and Fix blocked imports pages |
| `library.read` | To list a title's files, versions and wanted languages |
| `library.change` | To ask HolyArrs to read a title's files again after a change |
| `library.artwork.read` | Covers on the Fix blocked imports page |
| `files.folders.read` | To know where your Library folders are |
| `downloads.read` | To find downloads that were refused, and their files |
| `downloads.decisions.read` | To find imports waiting in Review |
| `files.import.change` | To import the corrected copy |

## Moving from Media Manager

Early test builds had the id `media-manager`. HolyArrs sees Media Tidy as
another plugin, so stop the old one, install this one and set it up again.
Originals in `.media-manager-trash` can still be put back, and are deleted in
time.

## Building

    go vet ./... && go test ./...
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -mod=readonly -o build/amd64/plugin .

Use `GOARCH=arm64`, or `GOARCH=arm GOARM=7`, for the other processors HolyArrs
runs on. There is no `go.sum`, as nothing outside Go's standard library is
used. The media tests make sample files with ffmpeg and are skipped without it.

To try your own build in HolyArrs' developer mode, run

    go run ./cmd/devfolder -arch amd64

and copy `dev/media-tidy` to `plugins/_dev/media-tidy` in the HolyArrs config
folder. It has the logo built into the manifest, which the developer folder needs.

## Command line

The same engine works without HolyArrs:

    go build ./cmd/mediatidy
    mediatidy probe movie.mkv
    mediatidy plan  -rules rules.example.json movie.mkv      # a dry run
    mediatidy apply -rules rules.example.json -out new.mkv movie.mkv
    mediatidy apply -tracks "a1*,a0,s0!" -in-place movie.mkv

`-tracks` keeps the listed tracks in that order: `a1` is the second audio
track, `*` marks a default and `!` a forced one. Video is always kept.
`-in-place` keeps the original in `.media-tidy-trash`.

## Code

| Folder | What is in it |
|---|---|
| `ebml/`, `mkv/` | Reading and writing Matroska |
| `mp4/` | Reading and writing MP4, M4V and QuickTime |
| `media/`, `rules/` | Tracks, names, and turning settings into a plan |
| `apply/` | Replacing a file safely, with a backup |
| `holyarrs/`, `library/` | Talking to HolyArrs |
| `importcheck/`, `manual/`, `blocked/`, `page/` | New downloads, the Tracks page, Fix blocked imports, and what the pages share |
| `cmd/` | The command line tool, and the developer folder builder |

## Help

[Open an issue](https://github.com/deranjer/media-tidy/issues). Licensed under
the [MIT licence](LICENSE).
