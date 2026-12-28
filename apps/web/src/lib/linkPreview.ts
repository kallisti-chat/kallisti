import { withoutSpoilers } from "./markdown";
import type { TextMessage, TextState } from "./textChannels";

// Link previews: the server fetches the first link of a message and sends a
// card (image served by the server). null: the page has none.
export type LinkPreview = { url: string; title: string; description?: string; site?: string; image?: string; imageWidth?: number; imageHeight?: number };

// The same rule as the server's (sidecar firstLink).
// Links in spoilers do not count: the card would show them.
const LINK = /https?:\/\/[^\s<>"|]+[^\s<>".,:;!?)\]'*_~|]/;

export const firstLink = (text: string): string | null => LINK.exec(withoutSpoilers(text))?.[0] ?? null;

// A message's preview is asked once per link (an edit can change it).
export const previewKey = (m: TextMessage) => `${m.id} ${firstLink(m.text)}`;

// Messages with a link whose preview is neither known nor asked for;
// skip: links with no card (links to messages here).
export const previewsToAsk = (
  msgs: readonly TextMessage[],
  known: Readonly<Record<number, LinkPreview | null>>,
  asked: ReadonlySet<string>,
  skip: (url: string) => boolean = () => false,
): TextMessage[] =>
  msgs.filter((m) => {
    const link = firstLink(m.text);
    return !(m.id in known) && link && !skip(link) && !asked.has(previewKey(m));
  });

// After a reconnect: the cards the old connection had, for messages with the
// same text (else each card goes and comes back, and the list jumps).
export type PreviewSource = Pick<TextState, "messages" | "previews">;
export const keepPreviews = <T extends PreviewSource>(next: T, old: PreviewSource): T => {
  const texts = new Map(Object.values(old.messages).flatMap((msgs) => msgs.map((m) => [m.id, m.text] as const)));
  const kept = Object.values(next.messages).flatMap((msgs) =>
    msgs.filter((m) => old.previews[m.id] && texts.get(m.id) === m.text).map((m) => [m.id, old.previews[m.id]] as const),
  );
  return { ...next, previews: { ...Object.fromEntries(kept), ...next.previews } };
};

export const previewsRequest = (messages: number[]) => JSON.stringify({ type: "previews", messages });
