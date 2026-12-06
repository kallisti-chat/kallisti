# Stateful URLs

## Summary

shibao (#kallisti-dev 14847): a refresh should keep the server and channel. #77 keeps the open server per tab; Lain wants the address to show the view too (14853). The links `/channels/<chat>[/<message>]`, `/voice/<id>` and `/dm/<user>` exist already, but the client reads them once and sets the address back to `/`.

## Requirements

- The address follows the view of the home server: `/channels/<chat>` for a text channel (or thread), `/dm/<user>` for a direct chat with a registered user. The voice view has no address of its own (`/`); `/voice/<id>` keeps asking before it joins.
- An added server's view: `/s/<host>/channels/<chat>` and `/s/<host>/dm/<user>` on the home site. Opening such an address shows that server and view, if it is in the rail.
- Each switch the user makes adds a history entry: Back and Forward move between views. Automatic changes (a deleted channel, the first channel at start) replace the entry.
- A refresh opens what the address says; the saved place (#77, `lib/place`) is the fallback.
- The server answers `/s/...` with the app.
- The desktop app has no address bar: nothing changes there.

## Acceptance Criteria

- Switching channels changes the address; Back returns to the previous channel; a refresh stays.
- The same for an added server, with `/s/<host>/...`.
- Existing message, voice, DM and invite links work as before.
- Client tests for the address of a view and its parsing; a server test for `/s/...`.
