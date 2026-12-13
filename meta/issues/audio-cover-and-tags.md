# Audio: cover and title

## Summary

lain: an uploaded MP3 with an ID3 title, artist and cover shows only the generic card ("MP3" box, file name, size, player). Show the embedded cover and "Artist – Title".

## Requirements

- Audio uploads with an embedded picture get a preview (ffmpeg, about 480 px, as video posters); without one they get none (NoPreview, not tried again).
- Title and artist are read at upload from the file's tags, in Go, with bounded reads: ID3v2.2-2.4 (MP3) and the iTunes tags of MP4 audio. Lengths capped, control characters removed.
- They are stored with the upload and sent in the attachment JSON (`title`, `artist`) only when not empty; old clients and servers keep working.
- The web audio card shows the cover in place of the extension box and "Artist – Title" above the file name.

## Acceptance Criteria

- Unit tests for the tag reader, the preview job of audio and the card's text.
- Existing audio uploads get their cover at the next start (once each).
