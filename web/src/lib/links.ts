// Links of the app are real links (a middle click or Ctrl+click opens a new
// tab, a screen reader calls them links), but a plain click changes the
// screen in place instead of loading the page again.

/** Whether a click should be handled by the page itself. */
export function plainClick(event: MouseEvent): boolean {
  return (
    event.button === 0 &&
    !event.ctrlKey &&
    !event.metaKey &&
    !event.shiftKey &&
    !event.altKey &&
    !event.defaultPrevented
  );
}

/** A click handler for a link that runs `go` on a plain click. */
export function inApp(go: () => void): (event: MouseEvent) => void {
  return (event) => {
    if (!plainClick(event)) return;
    event.preventDefault();
    go();
  };
}
