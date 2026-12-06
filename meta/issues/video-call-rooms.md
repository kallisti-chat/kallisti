# Video call rooms

## Summary

Lain (2026-12-06): Hanna wants Kallisti in place of Google Meet, on hanna.kallisti.chat, for calls of 2-3 people. She sends one link; whoever opens it joins the call without an account and everyone sees and hears each other. Discord has nothing like it (accounts and a server join first); the model is Meet or Jitsi.

The parts exist: guests, voice channels, voice links (`/voice/<id>`, asks before joining, `Client.svelte` askJoin), invite links to private channels (also for guest accounts), and cameras through Go Live. What is missing is the path: a new visitor goes through the login screen, "Join as guest", the join question, starts the camera as a stream, and clicks each other camera to watch it.

## Requirements

- Join screen: a voice link (or an invite link to a private voice channel) opened by someone not logged in shows one screen: a name, a camera and microphone preview with on/off, and "Join". It makes a guest account, joins the voice channel and starts the camera if it is on. Logged-in users get the same screen without the name.
- Room view: in a voice channel, the cameras of the people in it show by themselves in a grid with their names and who speaks; no click per camera. Screen shares stay as they are (watched on click).
- Room link: "Copy room link" on a voice channel gives the link for the join screen. One fixed link per channel (APPROXIMATION: assumed; a new room per call is not asked for).
- Phones (browser and the installed web app) work: front camera, the grid fits a narrow screen.

## Acceptance Criteria

- On hanna.kallisti.chat, a person without an account opens the room link, types a name, clicks Join, and sees and hears the other two; they see and hear the new person, with no further clicks.
- Microphone and camera can be turned off and on in the call.
- Leaving the call stops the camera and the microphone.
- Client tests for the join screen and the grid; a headless check with fake devices (no real microphone).

## Notes

- Load: the server relays each camera to each viewer; for 2-3 people this is small.
- Private calls: a private voice channel and its invite link keep strangers out; the join screen works with both kinds of link.
- Mumble clients are not part of this (voice only there).
