// A camera's frames may say they are rotated or flipped (WebCodecs
// VideoFrame rotation and flip: a tablet's camera held another way). The
// encoder keeps only the pixels, so such a frame is drawn upright first
// (see upright in client.svelte). Not every browser has the two.
export const turned = (f: { rotation?: number; flip?: boolean }) => (f.rotation ?? 0) % 360 !== 0 || f.flip === true;

// A viewer's own turn of a picture in the call (for a sender whose browser
// does not tell): a quarter clockwise per click.
export const nextTurn = (deg: number) => (deg + 90) % 360;
