// A Svelte action: a textarea as tall as its text (CSS max-height caps it,
// then it scrolls). Pass the value, so it fits again when it changes; after
// the update, when the new value is in the element.
export const autosize = (node: HTMLTextAreaElement, _value?: string) => {
  const fit = () => {
    // Its box keeps its height while the text is measured: else the message
    // list grows for a moment, and WebKit moves it off its end.
    const box = node.parentElement;
    if (box) box.style.minHeight = `${box.getBoundingClientRect().height}px`;
    node.style.height = "auto";
    node.style.height = `${node.scrollHeight}px`;
    if (box) box.style.minHeight = "";
  };
  fit();
  return { update: () => queueMicrotask(fit) };
};
