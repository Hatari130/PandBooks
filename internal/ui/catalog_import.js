// A delegated click handler can cancel an untrusted click, open a popup, or
// put the response in a different frame. Open exactly the live same-origin
// hyperlink in this view so WebView2 can follow the one document request.
// Never infer a file URL from metadata or send its query back to the reader.
((offer, expected) => {
  if (offer.state !== 'ready' || offer.path !== expected.path ||
      location.origin !== expected.origin || location.pathname !== expected.page) return 'changed';
  const target = new URL(offer.link.href, location.href);
  if (target.origin !== location.origin || target.username || target.password ||
      target.pathname !== expected.path) return 'changed';
  location.assign(target.href);
  return 'started';
})
