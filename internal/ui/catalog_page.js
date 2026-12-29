// Evaluated only in the separate catalog view. No page HTML, credentials,
// form values, arbitrary links or scripts are returned to the shelf.
(() => {
  const doc = document;
  const pick = (el, query) => el?.querySelector(query);
  const clean = (v, n = 300) => (v || '').replace(/\s+/g, ' ').trim().slice(0, n);
  const text = (el, query, n) => clean(pick(el, query)?.textContent, n);
  const attr = (el, key) => clean(el?.getAttribute?.(key));
  const shown = el => el?.getClientRects().length > 0 &&
    getComputedStyle(el).visibility !== 'hidden' && getComputedStyle(el).opacity !== '0';
  const route = location.pathname;
  const heading = clean(doc.title, 140) + ' ' + text(doc,'h1',140);
  const hasBooks = !!pick(doc,'#searchResultBox z-bookcard, #searchResultBox a[href*="/book/"], .resItemBoxBooks z-bookcard, .book-item z-bookcard, #bookTitle');
  const challenge = [...doc.querySelectorAll('#challenge-form,#challenge-running,#cf-challenge-running,#challenge-stage,#captcha-form,form[action*="/challenge/"]')].some(shown);
  const prompt = [...doc.querySelectorAll('input[type=password],iframe[src*="challenges.cloudflare.com"],iframe[title*="captcha" i],iframe[src*="captcha" i],#loginForm,.login-form')].some(shown);
  // A book title can itself contain "captcha" or "安全验证". Do not
  // treat a normal result page or a sign-in link in its header as a gate.
  if (challenge || (prompt && /^\/book\//.test(route) && [...doc.querySelectorAll('input[type=password],#loginForm,.login-form')].some(shown)) || (!hasBooks && (prompt ||
      /^\/(?:login|signin|sign-in|auth|captcha|verify)(?:[./]|$)/i.test(route) ||
      /^(?:just a moment|checking your browser|security verification|please wait while we verify)|verify (?:that )?you are human|人机验证|浏览器验证|安全验证|请稍候[.…]/i.test(heading) ||
      /(?:sign in to z-library|please (?:sign in|log in) to continue|z-library\s*[|·-]\s*(?:login|sign in)|登录\s*[|·-]\s*Z-Library|请先登录)/i.test(heading)))) {
    return { state:'verify' };
  }
  if (!hasBooks && /access denied|request blocked|拒绝访问|访问受限/i.test(heading)) return {state:'denied'};

  const notices = [...doc.querySelectorAll('.alert,.notification,[role="alert"],.modal-body,.download-limit,.error-message')].filter(shown)
    .map(el => clean(el.innerText,400)).join(' ');
  const quota = /download limit (?:has been )?reached|daily download limit (?:exceeded|has been reached)|quota (?:exceeded|reached)|reached (?:your |the )?(?:daily )?download limit|下载(?:次数|额度|数量)(?:已)?(?:用完|达到上限|耗尽)|达到(?:每日|今日)?下载上限/i.test(notices || (!hasBooks ? heading : ''));

  const value = (root, query) => {
    const el = pick(root, query);
    return attr(el, 'content') || clean(el?.textContent);
  };
  // A result may be a link, a custom element, or a card inside a link.
  // Keep only a public edition path. Never keep the host, query or fragment.
  // The newer page uses a ten-character public code and a filename.
  // The filename is not a hash and is not part of the edition identity.
  const shortDetail = /^\/book\/[A-Za-z0-9]{10}\/[^/?#\\]+\.html$/;
  const bookLink = raw => {
    if (!raw || raw.length > 8192 || /[\\\u0000-\u001f]/.test(raw)) return '';
    try {
      const u = new URL(raw.startsWith('book/') ? '/'+raw : raw,location.href);
      const lang = u.hostname.slice(0,-location.hostname.length-1);
      const translated = u.protocol === location.protocol && u.port === location.port &&
        u.hostname.endsWith('.'+location.hostname) && /^(?:www|[a-z]{2}(?:-[a-z]{2,4})?)$/i.test(lang);
      if ((u.origin !== location.origin && !translated) || u.username || u.password) return '';
      const path = u.pathname.replace(/^\/(?:[a-z]{2}(?:-[a-z]{2,4})?)\/(?=book\/)/i,'/');
      if (shortDetail.test(path)) {
        return path.length <= 3072 && !/[\x00-\x1f\x7f\\/?#]/.test(decodeURIComponent(path.split('/')[3])) ? path : '';
      }
      const m = /^(\/book\/[0-9]{1,24}\/[A-Za-z0-9_-]{1,80})(?:\/[^/]*\/?)?$/.exec(path);
      if (!m) return '';
      if (path.length > 1200 || /%(?:2f|5c|00|3f|23)/i.test(path)) return m[1];
      return path.endsWith('/') && path !== m[1]+'/' ? path.slice(0,-1) : path;
    } catch { return ''; }
  };
  function directPath(el) {
    if (!el) return '';
    for (const name of ['href','data-href','book-url','data-book-url','data-url','url','data-link','book-link','link']) {
      const path = bookLink(el.getAttribute(name));
      if (path) return path;
    }
    if (el.matches('z-bookcard')) {
      // Some upgraded custom elements expose a URL property without a
      // reflected HTML attribute. Use string values only.
      for (const key of ['href','bookURL','bookUrl','url']) {
        try {
          const value = el[key];
          const path = typeof value === 'string' && bookLink(value);
          if (path) return path;
        } catch { /* continue with the other public fields */ }
      }
    }
    return '';
  }
  function cardPath(card) {
    const own = directPath(card) || directPath(card.closest('a[href]'));
    if (own) return own;
    const box = card.closest('.resItemBoxBooks,.book-item');
    const single = box && box !== card && box.querySelectorAll('z-bookcard').length === 1 ? box : null;
    const roots = [card,card.shadowRoot,single].filter(Boolean);
    for (const root of roots) {
      if (root === single && directPath(root)) return directPath(root);
      const paths = new Set();
      for (const a of root.querySelectorAll('a[href],[data-href],[book-url],[data-book-url],[data-url],[data-link],[book-link]')) {
        const path = directPath(a);
        if (!path) continue;
        if (a.closest('[slot=title],.book-title,.bookTitle,[itemprop=name]')) return path;
        paths.add(path);
      }
      if (paths.size === 1) return paths.values().next().value;
    }
    for (const el of [card,single,...card.querySelectorAll('z-cover,[slot=title]')]) {
      if (!el) continue;
      const field = names => names.map(key => attr(el,key)).find(Boolean) || '';
      const id = /^(?:book(?:card)?[-_]?)?([0-9]{1,24})$/i.exec(field(['book-id','data-book-id','data-bookid','bookid','book_id','data-id','id']));
      const hash = field(['book-hash','data-book-hash','data-bookhash','bookhash','book_hash','data-hash','hash']);
      if (id && /^[A-Za-z0-9_-]{1,80}$/.test(hash)) return '/book/'+id[1]+'/'+hash;
    }
    return '';
  }
  // Use only already decoded cover pixels that the browser permits us to
  // read. A missing, cross-origin or oversized image gets a local jacket.
  function cover(root) {
    const img = pick(root,'z-cover img, img[slot="cover"], img[itemprop="image"], .book-cover img, .cover img, img.cover, .bookCover img, [slot=cover] img, .book-img img') ||
      (root.matches?.('z-bookcard') && pick(root,'img'));
    if (!img?.complete || img.naturalWidth < 20 || img.naturalHeight < 28) return '';
    try {
      const scale = Math.min(1, 144 / img.naturalWidth, 210 / img.naturalHeight);
      const tile = doc.createElement('canvas');
      tile.width = Math.round(scale * img.naturalWidth);
      tile.height = Math.round(scale * img.naturalHeight);
      const paint = tile.getContext('2d', {alpha: false});
      paint.drawImage(img,0,0,tile.width,tile.height);
      const data = tile.toDataURL('image/jpeg',0.72);
      return data.length < 32000 && data.startsWith('data:image/jpeg;base64,') ? data : '';
    } catch { return ''; }
  }
  // A withdrawn edition may still expose a code or a download attribute.
  // Only a positive removal flag or a disabled primary action with an
  // explicit notice indicates unavailability. Never match the book's prose.
  const removed = el => /^(?:1|true)$/i.test(attr(el,'deleted')) ||
    /^(?:1|true)$/i.test(attr(el,'data-deleted'));
  const resultAvailability = el => (removed(el) || removed(el.closest('.resItemBoxBooks,.book-item')) ||
    removed(el.closest('a'))) ? 'removed' : '';
  function detailAvailability(root) {
    if (removed(root)) return 'removed';
    for (const box of doc.querySelectorAll('.book-details-button,.book-actions-buttons')) {
      if (box.closest('z-bookcard,.recommendations,.similarBooks')) continue;
      const disabled = pick(box,'.dlButton[disabled],.dlButton[aria-disabled=true],.dlButton.disabled,.disabled .dlButton');
      if (!disabled) continue;
      const note = clean(box.innerText,600);
      if (/removed|deleted|withdrawn|已下架|已被删除|已删除/i.test(note)) return 'removed';
      if (/unavailable|not available|不可用|无法下载|不能下载|不可下载|暂不提供下载/i.test(note)) return 'unavailable';
    }
    return '';
  }
  const fields = el => ({
    author: text(el,'[slot=author],.authors,.book-author,.bookAuthors,[itemprop=author]') || attr(el,'author'),
    publisher: attr(el,'publisher') || value(el,'.publisher,[itemprop=publisher],.bookProperty_publisher .property_value,.property_publisher .property_value'),
    year: attr(el,'year') || value(el,'.year,[itemprop=datePublished],.bookProperty_year .property_value,.property_year .property_value'),
    language: attr(el,'language') || value(el,'.language,[itemprop=inLanguage],.bookProperty_language .property_value,.property_language .property_value'),
    format: attr(el,'extension') || value(el,'.extension,.bookProperty_extension .property_value'),
    size: attr(el,'filesize') || value(el,'.filesize,.bookProperty_filesize .property_value'),
    isbn: attr(el,'isbn') || value(el,'.isbn,[itemprop=isbn],.bookProperty_isbn .property_value,.property_isbn .property_value,.property_isbn13 .property_value'),
    cover: cover(el)
  });

  if (/^\/book\/\d+\//.test(route) || shortDetail.test(route)) {
    const root = pick(doc,'[itemtype$="/Book"],.book-details,.bookDetailBox') || doc;
    const title = text(doc, '#bookTitle,h1',350) || text(root,'[itemprop="name"]',350);
    const description = text(doc,'#bookDescriptionBox,#bookDescription,.book-description,[itemprop=description]',2200);
    if (!title || (!description && !pick(doc,'#bookTitle,.bookProperty,.book-cover,.authors,[itemprop=isbn],[itemtype$="/Book"],z-cover'))) return {state:'unknown',quota};
    const book = {...fields(root),title,description,availability:detailAvailability(root)};
    const file = value(doc,'.bookProperty.property_file .property_value');
    if (file) {
      const type = /\b(epub|pdf|mobi|azw3|djvu|fb2)\b/i.exec(file);
      if (type) book.format = type[1].toUpperCase();
      book.size ||= /\d+(?:[.,]\d+)?\s*(?:[KMGT]i?B|[KMG]Б)\b/i.exec(file)?.[0] || '';
    }
    return {state:'ready',quota,items:[book]};
  }
  if (!/^\/s(?:\/|$)/.test(route)) return {state:'other',quota};

  const scope = pick(doc,'#searchResultBox,[data-testid="search-results"],.search-results');
  const rows = (scope || doc).querySelectorAll('z-bookcard,.resItemBoxBooks,.book-item');
  const items = [];
  const seen = new Set();
  const matches = [];
  const limits = {title:350,author:220,year:20,publisher:180,language:45,format:15,size:36,isbn:80};
  function sameEdition(book) {
    return Object.entries(limits).every(([key,limit]) => {
      if (!wanted[key]) return true;
      const value = [...(book[key] || '').replace(/[\u0000-\u001f\u007f-\u009f\u202a-\u202e\u2066-\u2069]/g,'')].slice(0,limit).join('');
      return (key === 'format' ? value.toUpperCase() : value) === wanted[key];
    });
  }
  const add = (book,card) => {
    if (!book.title || items.length >= 100) return;
    if (wanted && sameEdition(book)) matches.push({book,card});
    const key = book.path || [book.title,book.author,book.format,book.year,book.isbn,book.size,book.publisher,book.language].join('\n');
    if (seen.has(key)) return;
    seen.add(key);
    items.push(book);
  };
  for (const row of rows) {
    if (items.length >= 100) break;
    if (!row.matches('z-bookcard') && pick(row,'z-bookcard')) continue;
    if (!scope && !row.closest('.resItemBoxBooks,.book-item')) continue;
    const card = row;
    const anchor = pick(card,'a[href*="/book/"]');
    const title = text(card,'[slot=title],.book-title,.bookTitle,h3 a,[itemprop=name]',350)
      || attr(card,'title') || clean(anchor?.textContent);
    if (!title) continue;
    add({title, path:cardPath(card), availability:resultAvailability(card), ...fields(card)},card);
  }
  if (!items.length && scope) {
    for (const anchor of scope.querySelectorAll('a[href*="/book/"]')) {
      const path = directPath(anchor);
      if (path) add({title:clean(anchor.textContent),path,availability:resultAvailability(anchor)},anchor);
      if (items.length>=100) break;
    }
  }
  // Only an explicit detail/import action supplies a selection. Match
  // against the refreshed page, never against a stale list position.
  if (wanted) {
    if (!matches.length) return {state:'pending'};
    if (matches.length !== 1) return {state:'ambiguous'};
    const {book,card} = matches[0];
    if (book.path) return {state:'located',items:[{path:book.path}]};
    // Some cards are custom elements with a delegated click and no URL.
    // Invoke only the title, never arbitrary links, forms or action buttons.
    const title = pick(card,'[slot=title],.book-title,.bookTitle,[itemprop=name]') ||
      pick(card.shadowRoot,'.book-title,.bookTitle,[part=title]') || card;
    const link = title.closest('a[href]') || card.closest('a[href]');
    if ((link && link.getAttribute('href') && !link.getAttribute('href').startsWith('#')) ||
        title.closest('button,form,[download],[disabled],[aria-disabled=true]') ||
        (!card.matches('z-bookcard') && title === card) || typeof title.click !== 'function') return {state:'unavailable'};
    if (allowTitleClick) title.click();
    return {state:'opening'};
  }
  if (!items.length) {
    const message = clean((scope || pick(doc,'.notFound,.no-results,[data-testid="no-results"],main'))?.innerText,500);
    const empty = /(?:^|\s)(?:nothing found|no books found|no results found|your search did not match any documents|未找到相关书籍|没有找到相关书籍|未找到结果|没有找到结果|未找到任何书籍)(?:[.!。！\s]|$)/i.test(message);
    return {state:empty?'empty':'unknown'};
  }
  const page = Number(new URL(location.href).searchParams.get('page') || 1);
  const next = [...doc.querySelectorAll('a[href*="page="],link[rel=next],a[rel=next]')].some(link => {
    try {
      const u = new URL(link.getAttribute('href'),location.href);
      return location.origin === u.origin && /^\/s(?:\/|$)/.test(u.pathname) &&
        Number(u.searchParams.get('page')) === page + 1;
    } catch { return false; }
  });
  return {state:'ready',items,next};
})()
