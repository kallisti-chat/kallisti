# Video call quality

## Summary

Lain (2026-12-06), feedback from a 3-person call in a video call room (meta/issues/video-call-rooms.md): a tablet's picture was upside down, the picture was far behind the voice, and a quiet speaker sometimes did not come through. Voice stays on the Mumble path (decided with Lain); the fixes are tuning.

## Requirements

1. Measure: a script on demand (not in CI) with two headless Chromiums and fake devices that flash and beep together; it prints the voice delay, the picture delay and the picture minus voice (median, p95), optionally with netem jitter and loss.
2. Call playout: cameras play with a small lead (about 0.1-0.15 s) in place of the 0.5 s lead of screen shares. Screen shares keep theirs.
3. Open mic: joined from a room link, the microphone sends all the time (noise suppression on, no voice activity gate). Mute works; the mode can be changed in the settings.
4. Rotation: the sender draws a frame with rotation or flip upright before it encodes it (where the browser tells it). A rotate button per tile turns a picture locally in 90 degree steps.

## Acceptance Criteria

- Before and after numbers from the script in the DEVLOG, clean and with jitter.
- Unit tests for the playout settings, the transmit mode and the orientation math.
