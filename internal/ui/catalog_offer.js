// Inspect the rendered detail page without triggering any action. This runs
// entirely in the website view, never in the reader or on the results page.
(format => {
  const legacy = /^\/book\/(\d{1,24})\/[A-Za-z0-9_-]{1,80}(?:\/|$)/.exec(location.pathname);
  const coded = /^\/book\/[A-Za-z0-9]{10}\/[^/?#\\]+\.html$/.test(location.pathname);
  if (!legacy && !coded) return {state:'missing'};
  const usable = el => el.getClientRects().length && getComputedStyle(el).visibility !== 'hidden' &&
    getComputedStyle(el).opacity !== '0' && getComputedStyle(el).pointerEvents !== 'none' &&
    !el.closest('[disabled],[aria-disabled=true],.disabled,[hidden],.recommendations,.similarBooks,z-bookcard');
  let login = false;
  let chosen;
  for (const a of document.querySelectorAll('a[href]')) {
    if (!usable(a)) continue;
    let u;
    try { u = new URL(a.href,location.href); } catch { continue; }
    if (u.origin !== location.origin || u.username || u.password) continue;
    const label = (a.innerText || a.title || '').trim().slice(0,180);
    if (/^(?:sign in|log in|login) to download|登录后下载|登录以下载|登录后可下载/i.test(label)) {
      login = true;
      continue;
    }
    if (/premium|donat|subscrib|payment|request|付费|捐赠|订阅|申请/i.test(label)) continue;
    if (coded) {
      // The primary button and the book have independent public codes.
      // Only accept the selected format in the main detail action area.
      if (!a.matches('.book-details-button a.dlButton') || !/^\/dl\/[A-Za-z0-9]{10}$/.test(u.pathname)) continue;
      const types = label.match(/\b(?:pdf|epub|mobi|azw3|fb2|djvu)\b/ig) || [];
      if (!types.length || types.some(t => t.toLowerCase() !== format)) continue;
    } else {
      const match = /^\/(?:dl|download)\/(\d+)(?:\/|$)/.exec(u.pathname);
      if (match?.[1] !== legacy[1]) continue;
    }
    if (chosen && chosen.path !== u.pathname) return {state:'ambiguous'};
    chosen = {state:'ready',path:u.pathname,link:a};
  }
  return chosen || {state:login ? 'login' : 'missing'};
})
