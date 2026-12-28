// Z-Library for PandBooks. This package owns the shelf controls, presentation,
// search, detail and import interactions. The host retains all local books.
const styles = `
#zlibrary-login {height:36px;font-size:13px;padding-inline:11px;white-space:nowrap}
.catalog-check {
  display:inline-grid;
  place-items:center;
  width:16px;
  height:16px;
  border-radius:50%;
  background:#12815d;
  color:white;
  font:700 12px/1 "Segoe UI Symbol",sans-serif;
}
[data-eink=true] .catalog-check {background:var(--accent);color:var(--island)}
/* Search actions are only shown for an explicit, non-empty shelf query. */
#zlibrary-search {
  margin-bottom:clamp(20px,4vh,40px);
  padding:15px 18px;
  border:1px solid var(--rim);
  border-radius:12px;
  background:var(--island-alt);
}
.zlibrary-row,.zlibrary-actions,.zlibrary-site {display:flex;align-items:center}
.zlibrary-row {gap:12px;flex-wrap:wrap}
.zlibrary-icon {
  display:grid;
  place-items:center;
  width:38px;
  height:38px;
  border-radius:10px;
  background:var(--accent-soft);
  color:var(--accent);
}
.zlibrary-info h2 {font-size:16px;line-height:1.3;font-weight:650}
.zlibrary-info span {display:block;font-size:12px;margin-top:3px;color:var(--ui-soft)}
.zlibrary-site {position:relative}
.zlibrary-site svg {position:absolute;right:7px;pointer-events:none;color:var(--ui-soft)}
#zlibrary-site {
  color:var(--ui-soft);
  background:transparent;
  border:1px solid var(--rim-strong);
  padding:5px 25px 5px 9px;
  border-radius:7px;
  font-size:12.5px;
  appearance:none;
  cursor:pointer;
}
#zlibrary-site option {background:var(--island-elevated);color:var(--ui-ink)}
#zlibrary-site:hover {border-color:var(--ui-muted)}
.zlibrary-actions {margin-left:auto;gap:9px}
#zlibrary-backup:not([hidden]) {display:flex;gap:inherit;flex-wrap:wrap;justify-content:flex-end}
.zlibrary-actions:has(#zlibrary-more:not([hidden])) {flex-wrap:wrap;justify-content:flex-end}
.zlibrary-actions:has(#zlibrary-more[aria-expanded="true"]) #zlibrary-backup {order:2;flex-basis:100%}
#zlibrary-note {font-size:12px;line-height:1.6;color:var(--ui-soft);margin-top:10px;text-align:right}
#zlibrary-more[aria-expanded="true"] {border-color:var(--accent);color:var(--accent)}
.zlibrary-actions button {height:34px;white-space:nowrap;font-size:13px}
#zlibrary-results {margin-top:15px;border-top:1px solid var(--rim)}
.zlibrary-tools,#zlibrary-pages {display:flex;align-items:center;gap:12px;font-size:12.5px;color:var(--ui-soft)}
.zlibrary-tools {padding-block:12px;flex-wrap:wrap}
#zlibrary-removed-filter:not([hidden]) {display:inline-flex;align-items:center;gap:6px;cursor:pointer}
#zlibrary-hide-removed {width:14px;height:14px;accent-color:var(--accent);cursor:pointer}
#zlibrary-filter-empty {font-size:13px;line-height:1.6;padding:18px 12px;background:var(--island);color:var(--ui-soft);border-radius:9px;text-align:center}
#zlibrary-format {
  appearance:auto;
  border-radius:6px;
  border:1px solid var(--rim-strong);
  font-size:12px;
  background:var(--island);
  color:var(--ui-soft);
  padding:3px 6px;
  cursor:pointer;
}
#zlibrary-collapse,.catalog-book {
  color:var(--accent);
  background:none;
  margin-left:auto;
  padding:6px;
  font-size:12.5px;
  border:0;
  white-space:nowrap;
  cursor:pointer;
  border-radius:6px;
}
#zlibrary-collapse:hover,.catalog-book:hover {background:var(--island-active)}
#zlibrary-list {list-style:none;background:var(--island);border-radius:9px;box-shadow:0 0 0 1px var(--rim)}
#zlibrary-list li {
  display:grid;
  grid-template-columns:58px minmax(0,1fr) auto;
  align-items:center;
  gap:12px 17px;
  padding:16px 18px;
}
#zlibrary-list li + li {border-top:1px solid var(--rim)}
#zlibrary-list .catalog-jacket {width:100%;box-shadow:0 1px 2px #0002,0 4px 9px -5px #0004}
#zlibrary-list .catalog-jacket img {object-fit:cover}
.catalog-info {display:grid;gap:5px;min-width:0;user-select:text;line-height:1.45;overflow-wrap:anywhere}
.catalog-info strong {font-size:15px;font-weight:650}
.catalog-info > span {color:var(--ui-soft);font-size:13px}
.catalog-info small {color:var(--quiet);font-size:12px}
.catalog-type {
  display:inline-block;
  margin-left:9px;
  padding:2px 6px;
  font-size:10.5px;
  font-weight:650;
  letter-spacing:.03em;
  vertical-align:.11em;
  color:var(--ui-soft);
  background:var(--island-active);
  border-radius:4px;
}
.catalog-type[data-type=PDF] {background:color-mix(in srgb, var(--warn) 9%, transparent);color:var(--warn)}
.catalog-type[data-type=EPUB] {background:var(--accent-tint);color:var(--accent)}
.catalog-availability {font-weight:500;font-size:11px;color:var(--ui-soft);background:var(--island-active);white-space:nowrap}
.catalog-detail .catalog-availability-note {margin:0 0 12px;font-size:13px;line-height:1.6;color:var(--ui-soft)}
.catalog-book[aria-expanded=true] {color:var(--ui-soft)}
.catalog-actions {display:flex;align-items:center;gap:12px;justify-self:end}
.catalog-import {white-space:nowrap;color:var(--accent);background:var(--island);border-color:var(--rim-strong);justify-content:center;min-width:84px}
.catalog-import:hover {border-color:var(--accent);background:var(--accent-soft)}
.catalog-import[data-imported=true] {background:var(--accent);border-color:var(--accent);color:var(--island)}
.catalog-owned {display:inline-flex;align-items:center;margin-left:10px;color:var(--accent);font-size:12px;font-weight:550;white-space:nowrap}
.catalog-info .catalog-problem {color:var(--warn);line-height:1.55}
#catalog-transfer[hidden],.catalog-import[hidden],.catalog-check[hidden] {display:none}
#catalog-transfer {max-width:calc(100vw - 36px);width:max-content}
#catalog-transfer-text {overflow-wrap:anywhere;font-size:13px}
#catalog-transfer-cancel {flex:none}
.catalog-detail {
  grid-column:2/-1;
  padding:12px 0 3px;
  border-top:1px solid var(--rim);
  font-size:13px;
  color:var(--ui-soft);
  line-height:1.8;
  user-select:text;
  overflow-wrap:anywhere;
}
.catalog-detail dl {
  display:grid;
  grid-template-columns:repeat(auto-fit,minmax(min(170px,100%),1fr));
  gap:6px 14px;
  margin:0 0 12px;
  font-size:12.5px;
}
.catalog-detail dl div {display:flex;gap:10px}
.catalog-detail dt {color:var(--quiet);flex:none}
.catalog-detail dd {margin:0;color:var(--ui-ink)}
.catalog-detail p {margin:0;max-width:66em}
@media (prefers-reduced-motion:no-preference) {
  html[data-eink="false"] .catalog-detail {animation:show-book-notes .16s ease-out}
}
@keyframes show-book-notes {from{opacity:0;transform:translateY(-3px)}to{opacity:1;transform:none}}
#zlibrary-pages {justify-content:center;padding-top:14px}
#zlibrary-pages button:disabled {opacity:.5;pointer-events:none}
#zlibrary-submit:focus-visible,#zlibrary-site:focus-visible,#zlibrary-search button:focus-visible {outline:2px solid var(--accent);outline-offset:2px}
@keyframes catalog-pulse {to {opacity:.45}}
#zlibrary-status {font-size:13px;color:var(--ui-soft);overflow-wrap:anywhere}
#zlibrary-status:not(:empty) {margin-top:12px}
#zlibrary-status[data-error=true] {color:var(--warn)}
#zlibrary-link:not([hidden]) {
  display:block;
  margin-top:8px;
  font-size:13px;
  width:100%;
  background:var(--island);
  border:1px solid var(--rim-strong);
  border-radius:6px;
  color:var(--ui-ink);
  padding:7px 9px;
}
#zlibrary-return {padding-top:12px;font-size:12.5px;line-height:1.65;color:var(--ui-soft)}
#zlibrary-return > div {display:flex;gap:8px;flex-wrap:wrap;align-items:center;margin-top:9px}
#zlibrary-paste {
  flex:1 1 230px;
  min-width:0;
  background:var(--island);
  border:1px dashed var(--rim-strong);
  border-radius:7px;
  color:var(--ui-ink);
  padding:8px 12px;
  font-size:13px;
}
#zlibrary-paste:focus {outline:2px solid var(--accent)}
#zlibrary-paste::placeholder {color:var(--quiet)}
#zlibrary-search:not([hidden]) ~ #collection:has(#collection-empty:not([hidden])) .collection-bar {display:none}
#zlibrary-search:not([hidden]) ~ #collection #collection-empty {padding:15px 0;font-size:13px}
#zlibrary-search:not([hidden]) ~ #collection #collection-empty button {background:none;color:var(--accent);border:0}
#zlibrary-search:not([hidden]) ~ #collection #collection-empty button:hover {background:var(--island-active)}
@container home (max-width:800px) {
  #zlibrary-copy span {display:none}
  #zlibrary-copy {padding-inline:9px}
}
@container home (max-width:710px) {
  #zlibrary-search {padding:12px}
  .zlibrary-row {gap:9px}
  .zlibrary-icon {display:none}
  .zlibrary-actions {gap:6px}
  .zlibrary-actions button {padding-inline:10px}
}
@container home (max-width:725px) {
  .catalog-actions {flex-direction:column-reverse;gap:4px}
  .catalog-actions .catalog-book {margin:0}
}
@container home (max-width:650px) {
  .home-top:has(#zlibrary-login:not([hidden])) {flex-wrap:wrap;gap:10px}
  .home-top:has(#zlibrary-login:not([hidden])) #library-search {order:3;width:100%}
  #zlibrary-login {padding-inline:9px}
}
@container home (max-width:615px) {
  .zlibrary-site {margin-left:auto}
  .zlibrary-actions {flex-basis:100%;justify-content:flex-end}
  #zlibrary-list li {grid-template-columns:46px minmax(0,1fr) auto;padding:12px;gap:10px}
  #zlibrary-results {margin-top:10px}
}
@container home (max-width:400px) {
  #zlibrary-login svg {display:none}
  #zlibrary-login {padding-inline:7px;font-size:12px}
}
@container home (max-width:475px) {
  #zlibrary-list li {grid-template-columns:46px minmax(0,1fr);align-items:start;gap:5px 10px}
  .catalog-detail {grid-column:1/-1}
  .catalog-actions {grid-column:2;flex-direction:row;flex-wrap:wrap;gap:6px}
  .zlibrary-actions {gap:4px}
  .zlibrary-actions button {padding-inline:7px;font-size:12px}
}
@media (prefers-reduced-motion:no-preference) {
  #zlibrary-search {animation:desk-in .18s var(--ease-out)}
  html[data-eink="false"] #zlibrary-search[aria-busy="true"] .zlibrary-icon {animation:catalog-pulse 1.1s ease-in-out infinite alternate}
}
`;

const accountMarkup = `<button type="button" id="zlibrary-login" class="studio-pill-btn" hidden aria-label="在 PandBooks 内登录 Z-Library 或查看账户">
  <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" aria-hidden="true"><circle cx="12" cy="12" r="9"/><path d="M3 12h18"/><ellipse cx="12" cy="12" rx="4" ry="9"/></svg>
  <span>Z-Library<span class="catalog-login-label"> 登录</span></span>
  <span class="catalog-check" aria-hidden="true" hidden>✓</span>
</button>`;
const searchMarkup = `<section id="zlibrary-search" aria-labelledby="zlibrary-title" hidden>
  <div class="zlibrary-row">
    <span class="zlibrary-icon" aria-hidden="true">
      <svg width="21" height="21" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round"><circle cx="12" cy="12" r="9"/><ellipse cx="12" cy="12" rx="4" ry="9"/><path d="M3 12h18"/></svg>
    </span>
    <div class="zlibrary-info">
      <h2 id="zlibrary-title">Z-Library</h2>
      <span id="zlibrary-hint">支持书名、作者或 ISBN</span>
    </div>
    <label class="zlibrary-site">
      <select id="zlibrary-site" data-shelf-preference aria-label="Z-Library 搜索站点" title="更换搜索站点"></select>
      <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m6 9 6 6 6-6"/></svg>
    </label>
    <div class="zlibrary-actions">
      <button type="button" id="zlibrary-more" class="studio-pill-btn" aria-expanded="false" aria-controls="zlibrary-backup" hidden>其他方式</button>
      <div id="zlibrary-backup">
        <button type="button" id="zlibrary-quick" class="studio-pill-btn" title="只使用公开搜索，不使用内置窗口的登录信息" hidden>公开预览</button>
        <button type="button" id="zlibrary-copy" class="studio-pill-btn" title="复制搜索链接" aria-label="复制搜索链接">
          <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linejoin="round" aria-hidden="true"><rect x="8" y="8" width="12" height="13" rx="2"/><path d="M15 5V4a1 1 0 0 0-1-1H5a2 2 0 0 0-2 2v10a1 1 0 0 0 1 1h1"/></svg>
          <span>复制链接</span>
        </button>
        <button type="button" id="zlibrary-open" class="studio-pill-btn" title="在默认浏览器中搜索 Z-Library">
          浏览器
          <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linejoin="round" stroke-linecap="round" aria-hidden="true"><path d="M6 18 18 6M6 6h12v12"/></svg>
        </button>
      </div>
      <button type="button" id="zlibrary-submit" class="hero-pill-btn" aria-keyshortcuts="Control+Enter" title="在 PandBooks 中搜索 Z-Library（Ctrl + Enter）">
        <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true"><circle cx="10" cy="10" r="6.5"/><path d="m15 15 5.5 5.5"/></svg>
        搜索书目
      </button>
      <button type="button" id="zlibrary-cancel" class="studio-pill-btn" hidden>取消搜索</button>
    </div>
  </div>
  <p id="zlibrary-note" hidden>公开预览和系统浏览器各自独立。「搜索书目」会使用 PandBooks 的登录状态。</p>
  <p id="zlibrary-status" role="status"></p>
  <input type="text" id="zlibrary-link" readonly hidden aria-label="手动复制搜索链接" />
  <div id="zlibrary-return" hidden>
    <p>在浏览器中选中并复制书目列表，回到这里粘贴。网页内容只在本机解析。</p>
    <div>
      <input id="zlibrary-paste" type="text" autocomplete="off" spellcheck="false" aria-label="粘贴网页书目" placeholder="点这里，按 Ctrl + V 粘贴网页书目" />
      <button type="button" id="zlibrary-file" class="studio-pill-btn" title="从已保存的 Z-Library 搜索结果网页读取书目">读取 HTML</button>
      <input type="file" id="zlibrary-html" accept=".html,.htm,text/html" hidden />
    </div>
  </div>
  <div id="zlibrary-results" hidden>
    <div class="zlibrary-tools">
      <span id="zlibrary-count" aria-live="polite"></span>
      <select id="zlibrary-format" aria-label="按本页电子书格式筛选"></select>
      <label id="zlibrary-removed-filter" hidden>
        <input id="zlibrary-hide-removed" type="checkbox" />
        <span id="zlibrary-removed-label">隐藏已下架</span>
      </label>
      <button type="button" id="zlibrary-collapse">收起结果</button>
    </div>
    <ol id="zlibrary-list" aria-label="Z-Library 搜索结果"></ol>
    <p id="zlibrary-filter-empty" role="status" hidden>符合当前筛选的版本均已下架。取消隐藏即可查看书目信息。</p>
    <nav id="zlibrary-pages" aria-label="Z-Library 翻页" hidden>
      <button type="button" id="zlibrary-prev" class="studio-pill-btn">上一页</button>
      <span id="zlibrary-page"></span>
      <button type="button" id="zlibrary-next" class="studio-pill-btn">下一页</button>
    </nav>
  </div>
</section>`;
const transferMarkup = `<section class="scan-status" id="catalog-transfer" role="status" hidden>
  <span id="catalog-transfer-text">正在连接书目…</span>
  <button id="catalog-transfer-cancel" type="button" class="studio-pill-btn sm">取消导入</button>
</section>`;

// One explicit click imports one edition. Filtering, switching views or
// opening a local book must not create another request or steal focus.
const $ = id => document.getElementById(id);
// Keep this shelf key in sync with catalog.Edition.Key. A title can change
// across mirrors or languages. The opaque public code is case-sensitive.
export function catalogEdition(path = '') {
  if (path.length > 3072 || /%(?:2f|5c|00|3f|23)/i.test(path)) return;
  const code = /^\/book\/([A-Za-z0-9]{10})\/[^/?#\\]+\.html$/.exec(path);
  if (code) return 'code-' + code[1];
  return /^\/book\/([0-9]{1,24})\/[A-Za-z0-9_-]{1,80}(?:\/[^/?#\\]*)?$/.exec(path)?.[1];
}
const edition = book => catalogEdition(book.path);
const extension = book => (book.format || book.detail?.format || '').trim().toLowerCase().split(/[,\s]/)[0];

function updateAvailability(book, row, local = false) {
  const removed = book.availability === 'removed';
  const blocked = !local && (removed || book.availability === 'unavailable');
  let tag = row.querySelector('.catalog-availability');
  if (!blocked) {
    tag?.remove();
    return false;
  }
  if (!tag) {
    tag = document.createElement('span');
    tag.className = 'catalog-type catalog-availability';
    row.querySelector('.catalog-info strong').append(tag);
  }
  tag.textContent = removed ? '已下架' : '暂无下载';
  tag.title = removed ? '网站已将此版本下架，仍可查看书目信息。' : '网站已停用此版本的下载入口。';
  return true;
}

function createCatalogImport({openBook, importCatalogBook, showToast, resolvePath, changeBusy, onAvailability}) {
  const toast = $('catalog-transfer');
  const cancel = $('catalog-transfer-cancel');
  const progress = $('catalog-transfer-text');
  const list = $('zlibrary-list');
  const records = new WeakMap();
  let shelf = new Map();
  let pending;

  function refresh(button) {
    const book = records.get(button);
    const id = edition(book);
    const local = shelf.get(id);
    const active = pending?.book === book;
    const format = extension(book);
    const row = button.closest('li');
    const blocked = updateAvailability(book, row, local);
    button.hidden = blocked || (!local && !['pdf','epub'].includes(format));
    const issue = local?.parseStatus === 'error';
    button.dataset.imported = String(!!local);
    button.disabled = blocked || !!pending || !!button.closest('[aria-busy=true]');
    button.textContent = active ? pending.label :
      local ? (issue ? '查看原书' : '开始阅读') : (book.problem ? '重新导入' : '导入书架');
    button.title = local ? '打开已入库的版本' : format === 'pdf' ?
      '导入 PDF 并在本机自动识别，可能计入网站下载额度' : '直接导入 EPUB，可能计入网站下载额度';
    const info = row.querySelector('.catalog-info');
    let mark = info.querySelector('.catalog-owned');
    if (local && !mark) {
      mark = document.createElement('span');
      mark.className = 'catalog-owned';
      info.querySelector('strong').append(mark);
    }
    if (mark) {
      if (local) mark.textContent = issue ? '已入库 · 待识别' : '✓ 已入库';
      else mark.remove();
    }
    const note = info.querySelector('.catalog-problem');
    note.textContent = book.problem || '';
    note.hidden = !book.problem;
  }

  function update() {
    for (const button of list.querySelectorAll('.catalog-import')) refresh(button);
  }

  function syncShelf(books) {
    shelf = new Map(books.filter(b => b.zLibraryId).map(b => [b.zLibraryId,b]));
    update();
  }

  function notify(message) {
    if (!pending || pending.parsing) return;
    progress.textContent = message;
  }

  async function activate(book,button) {
    if (pending || button.disabled) return;
    const id = edition(book);
    const local = shelf.get(id);
    if (local) return openBook(local.id);
    if (book.availability === 'removed' || book.availability === 'unavailable') return;
    const format = extension(book);
    if (!['pdf','epub'].includes(format)) return;
    const site = $('zlibrary-site').value;
    const task = pending = {book, controller:new AbortController(), label:id ? '导入中…' : '定位中…'};
    const signal = task.controller.signal;
    const title = book.title.length > 26 ? book.title.slice(0,25) + '…' : book.title;
    book.problem = '';
    changeBusy(true);
    toast.hidden = false;
    cancel.disabled = false;
    notify((id ? '正在获取《' : '正在定位《') + title + '》');
    cancel.onclick = () => {
      cancel.disabled = true;
      task.controller.abort();
    };
    try {
      if (!id) {
        await resolvePath(book,signal);
        if (shelf.has(edition(book))) return showToast('此版本已在书架');
        task.label = '导入中…';
        notify('正在获取《' + title + '》');
        update();
      }
      const result = await importCatalogBook({site,path:book.path,format}, signal, (_,pct) => {
        task.parsing = true;
        toast.hidden = true;
        task.label = '解析 ' + Math.round(pct) + '%';
        if (button.isConnected) refresh(button);
      });
      if (!result) return;
      if (result.emptyScan) book.problem = '原书已保存，打开后可重新识别正文。';
      showToast(result.alreadyImported ? '此版本已在书架' : '《' + title + '》已入库');
    } catch (error) {
      if (signal.aborted) showToast('已取消导入');
      else if (['catalog_removed','catalog_unavailable'].includes(error.code)) {
        onAvailability(book,error.code === 'catalog_removed' ? 'removed' : 'unavailable');
        showToast(error.message);
      } else {
        book.problem = error.message || '导入失败，请稍后重试。';
        if (!button.isConnected) showToast(book.problem);
      }
    } finally {
      toast.hidden = true;
      cancel.onclick = null;
      pending = null;
      changeBusy(false);
    }
  }

  function attach(book,row,actions) {
    const button = document.createElement('button');
    button.type = 'button';
    button.className = 'catalog-import studio-pill-btn sm';
    button.onclick = () => activate(book,button);
    const note = document.createElement('small');
    note.className = 'catalog-problem';
    note.setAttribute('role','status');
    row.querySelector('.catalog-info').append(note);
    records.set(button,book);
    actions.append(button);
    refresh(button);
  }

  return {attach, update, syncShelf, notify, owned:book => shelf.has(edition(book)), get active() {return !!pending;}};
}

// Only explicit actions may leave the local shelf. Never put remote HTML,
// links or cover URLs in the reader's document.

function textNode(tag, text, className) {
  const el = document.createElement(tag);
  el.textContent = text;
  if (className) el.className = className;
  return el;
}

// Only JPEG data already validated by the local service is allowed.
// Never fetch a thumbnail from an address supplied by a catalog page.
function bookCover(book) {
  const frame = textNode('span', '', 'shelf-cover catalog-jacket');
  frame.setAttribute('aria-hidden','true');
  const identifier = book.isbn || book.title + (book.format || '');
  let hash = 5381;
  for (const char of identifier.slice(0,64)) hash = (hash * 33 + char.codePointAt(0)) >>> 0;
  frame.dataset.binding = String(hash % 5);
  frame.append(textNode('span',book.title.slice(0,34),'cover-name'),
    textNode('span',book.author || '','cover-by'), textNode('span','','cover-art'));
  if (book.cover?.startsWith('data:image/jpeg;base64,') && book.cover.length <= 32800) {
    const image = document.createElement('img');
    image.alt = '';
    image.loading = 'lazy';
    image.decoding = 'async';
    image.onerror = () => image.remove();
    image.src = book.cover;
    frame.append(image);
  }
  return frame;
}

function bookRow(book, onOpen, desktop, importer) {
  const row = document.createElement('li');
  const info = document.createElement('div');
  info.className = 'catalog-info';
  const name = textNode('strong',book.title);
  if (book.format) {
    const format = textNode('span',book.format,'catalog-type');
    if (['PDF','EPUB'].includes(book.format)) format.dataset.type = book.format;
    name.append(format);
  }
  info.append(name);
  const byline = [book.author, book.publisher, book.year].filter(Boolean).join(' · ');
  if (byline) info.append(textNode('span', byline));
  const details = [book.language,book.size,book.isbn && 'ISBN '+book.isbn].filter(Boolean).join(' · ');
  if (details) info.append(textNode('small',details));
  row.append(bookCover(book),info);
  updateAvailability(book, row, importer?.owned(book));
  if (desktop || book.path) {
    const button = textNode('button',desktop ? '查看详情' : '网页详情 ↗','catalog-book');
    button.type = 'button';
    button.title = desktop ? '在书架展开书目简介' : '在浏览器中查看书目详情';
    if (desktop) button.setAttribute('aria-expanded','false');
    button.onclick = () => onOpen(book,row,button);
    const actions = textNode('div','','catalog-actions');
    actions.append(button);
    row.append(actions);
    importer?.attach(book,row,actions);
  }
  return row;
}

function detailBody(book, detail, area, local) {
  area.replaceChildren();
  if (!local && ['removed','unavailable'].includes(book.availability)) {
    const reason = book.availability === 'removed' ? '网站已将此版本下架。' : '网站暂未提供此版本的下载。';
    area.append(textNode('p', reason + '已有本地 PDF 或 EPUB 时，可用「添加书籍」导入。','catalog-availability-note'));
  }
  const fields = [
    ['作者',detail.author || book.author],['出版社',detail.publisher || book.publisher],
    ['出版年',detail.year || book.year],['语言',detail.language || book.language],
    ['ISBN',detail.isbn || book.isbn],['文件',[detail.format || book.format,detail.size || book.size].filter(Boolean).join(' · ')]
  ].filter(([,value]) => value);
  if (fields.length) {
    const grid = document.createElement('dl');
    for (const [label,value] of fields) {
      const pair = document.createElement('div');
      pair.append(textNode('dt',label),textNode('dd',value));
      grid.append(pair);
    }
    area.append(grid);
  }
  area.append(textNode('p',detail.description || '此版本暂无内容简介。'));
}

function createZLibrary({api, savePreferences, showToast, openBook, receiveBook}, lifetime) {
  function importCatalogBook({site, path, format}, signal, onParse) {
    return receiveBook(() => api('/api/zlibrary/import', {
      method:'POST', signal,
      headers:{'Content-Type':'application/json','X-PandBooks-Action':'zlibrary-import'},
      body:JSON.stringify({site,path,format})
    }), onParse);
  }
  const panel = $('zlibrary-search');
  const login = $('zlibrary-login');
  const more = $('zlibrary-more');
  const quick = $('zlibrary-quick');
  let desktop = false;
  let importer;
  const site = $('zlibrary-site');
  const input = $('library-query');
  const submit = $('zlibrary-submit');
  const cancel = $('zlibrary-cancel');
  const link = $('zlibrary-link');
  const status = $('zlibrary-status');
  const handoff = $('zlibrary-return');
  const paste = $('zlibrary-paste');
  const file = $('zlibrary-html');
  const results = $('zlibrary-results');
  const format = $('zlibrary-format');
  const hideRemoved = $('zlibrary-hide-removed');
  const list = $('zlibrary-list');
  let hasMore = false;
  let preview = false;
  let source = 'search';
  let detailView;
  let page = 1;
  let targetPage = 1;
  let books = [];
  let controller;
  let generation = 0;
  let sending = false;
  const signedIn = new Set();
  const confirmed = new Set();

  function showAccount() {
    const host = site.value;
    const connected = signedIn.has(host);
    login.dataset.signedIn = String(connected);
    login.querySelector('.catalog-login-label').hidden = connected;
    login.querySelector('.catalog-check').hidden = !connected;
    const label = connected ? (confirmed.has(host) ? '已登录' : '上次确认已登录') : '登录';
    login.title = host + ' · ' + label + (connected ? '，点击查看或切换账户' : '，在内置窗口打开');
    login.setAttribute('aria-label','Z-Library ' + label + (connected ? '，查看账户' : ''));
  }

  function message(text = '', error = false) {
    status.dataset.error = String(error);
    status.textContent = text;
    link.hidden = true;
    link.value = '';
  }

  function busy(value) {
    submit.hidden = value;
    const working = value || !!importer?.active;
    quick.disabled = submit.disabled = working;
    login.disabled = !!importer?.active;
    for (const button of list.querySelectorAll('.catalog-book')) button.disabled = working;
    cancel.hidden = !value;
    panel.setAttribute('aria-busy', String(working));
    $('zlibrary-prev').disabled = working || page < 2;
    $('zlibrary-next').disabled = working || !hasMore;
    importer?.update();
  }

  function stop() {
    closeDetail();
    controller?.abort();
    controller = null;
    busy(false);
    message();
  }

  function alternatives(expanded) {
    if (!desktop) return;
    more.setAttribute('aria-expanded',String(expanded));
    $('zlibrary-backup').hidden = $('zlibrary-note').hidden = !expanded;
    if (!expanded) handoff.hidden = link.hidden = true;
  }

  function reset() {
    alternatives(false);
    showAccount();
    generation++;
    hasMore = false;
    preview = false;
    handoff.hidden = true;
    stop();
    books = [];
    hideRemoved.checked = false;
    page = targetPage = 1;
    list.replaceChildren();
    results.hidden = true;
  }

  function setSite(name) {
    if (site.value === name) return;
    site.value = name;
    if (site.selectedIndex < 0) site.selectedIndex = 0;
    reset();
  }

  function update() {
    reset();
    panel.hidden = !input.value.trim();
  }

  function request(data, signal) {
    return api('/api/zlibrary/search', {
      method:'POST', signal,
      headers:{'Content-Type':'application/json', 'X-PandBooks-Action':'zlibrary-search'},
      body:JSON.stringify({...data, site:site.value})
    });
  }

  async function resolvePath(book,signal) {
    if (catalogEdition(book.path)) return book.path;
    const {title,author,year,publisher,language,format,size,isbn} = book;
    const selection = {title,author,year,publisher,language,format,size,isbn};
    const result = await request({action:'resolve',query:input.value.trim(),page,selection},signal);
    signal.throwIfAborted();
    if (!catalogEdition(result.path)) {
      throw new Error('网站没有给出这个版本的详情链接，请刷新书目或换一个版本。');
    }
    book.path = result.path;
    book.problem = '';
    importer?.update();
    return book.path;
  }

  // A single in-flight lookup uses the website profile. Closing a row,
  // changing filters or leaving the shelf cancels it, including verification.
  function closeDetail() {
    if (!detailView) return;
    const {abort,area,button} = detailView;
    detailView = null;
    abort.abort();
    area.remove();
    button.setAttribute('aria-expanded','false');
    button.textContent = '查看详情';
  }

  async function expand(book,row,button) {
    if (!desktop) return send('book',book.path);
    if (controller || importer?.active) return;
    alternatives(false);
    const closing = detailView?.button === button;
    closeDetail();
    if (closing) return;
    const area = textNode('div','正在读取书目简介…','catalog-detail');
    area.setAttribute('role','status');
    const abort = new AbortController();
    detailView = {abort,area,button};
    button.setAttribute('aria-expanded','true');
    button.textContent = '收起详情';
    row.append(area);
    try {
      if (!book.detail) {
        area.setAttribute('aria-busy','true');
        if (!book.path) {
          area.textContent = '正在定位这个版本…';
          await resolvePath(book,abort.signal);
        }
        const data = await request({action:'detail',path:book.path},abort.signal);
        if (abort.signal.aborted) return;
        if (!data.items?.length) throw new Error('未能读取书目简介，请稍后重试。');
        book.detail = data.items[0];
        if (book.detail.availability) {
          updateBookAvailability(book, book.detail.availability);
          if (abort.signal.aborted || !row.isConnected) return;
          updateAvailability(book, row, importer?.owned(book));
        }
      }
      if (book.detail.cover && !book.cover) {
        book.cover = book.detail.cover;
        row.firstElementChild.replaceWith(bookCover(book));
      }
      detailBody(book, book.detail, area, importer?.owned(book));
      importer?.update();
    } catch (error) {
      if (!abort.signal.aborted) {
        // Retain the bibliographic data even on pages with no direct link.
        detailBody(book,{description:error.message},area,importer?.owned(book));
      }
    } finally {
      area.removeAttribute('aria-busy');
    }
  }

  const isRemoved = book => book.availability === 'removed' && !importer?.owned(book);

  const visibleBooks = () => books.filter(book => (!format.value || book.format === format.value) &&
    (!hideRemoved.checked || !isRemoved(book)));

  function updateFilter() {
    const count = books.filter(isRemoved).length;
    $('zlibrary-removed-filter').hidden = !count;
    $('zlibrary-removed-label').textContent = '隐藏已下架（' + count + '）';
  }

  function updateBookAvailability(book, availability) {
    if (book.availability !== 'removed' && ['removed','unavailable'].includes(availability)) {
      book.availability = availability;
      book.problem = '';
    }
    if (!books.includes(book)) return;
    updateFilter();
    if (hideRemoved.checked && isRemoved(book)) render();
  }

  function render() {
    closeDetail();
    updateFilter();
    const shown = visibleBooks();
    $('zlibrary-filter-empty').hidden = shown.length > 0 || books.length === 0;
    $('zlibrary-count').textContent = (preview ? '网页书目 · ' : '本页 ') + shown.length + ' 本';
    list.replaceChildren(...shown.map(book => bookRow(book, expand, desktop, importer)));
    busy(!!controller);
  }

  function showPage(data, local, action) {
    source = action;
    preview = local;
    handoff.hidden = true;
    books = data.items;
    page = local ? 1 : targetPage;
    const formats = [...new Set(books.map(book => book.format).filter(Boolean))].sort();
    format.replaceChildren(new Option('全部格式',''), ...formats.map(name => new Option(name,name)));
    format.hidden = !formats.length || (formats.length === 1 && books.every(book => book.format));
    $('zlibrary-page').textContent = '第 ' + page + ' 页';
    hasMore = data.next;
    $('zlibrary-pages').hidden = page === 1 && !data.next;
    results.hidden = !books.length && page === 1;
    message(books.length ? '' : 'Z-Library 未找到匹配书目，试试作者或 ISBN。');
    render();
  }

  function search() {
    return previewPage(1,null,desktop ? 'browse' : 'search');
  }

  async function previewPage(number = 1, html = null, action = 'search') {
    const query = input.value.trim();
    if (!query || panel.hidden || !site.value || controller || importer?.active) return;
    if (!html && ([...query].length > 160 || /[\u0000-\u001f\u007f-\u009f]/.test(query))) {
      return message('请输入 1 到 160 个字符的书名、作者或 ISBN。', true);
    }
    closeDetail();
    if (action === 'browse') alternatives(false);
    const task = controller = new AbortController();
    if (!html) targetPage = number;
    busy(true);
    message(html ? '正在读取网页书目…' : '正在搜索 Z-Library…');
    try {
      const data = html
        ? await api('/api/zlibrary/preview?site='+encodeURIComponent(site.value), {
            method:'POST', signal:task.signal, body:html,
            headers:{'Content-Type':'text/html; charset=utf-8','X-PandBooks-Action':'zlibrary-preview'}
          })
        : await request({action,query,page:number}, task.signal);
      if (task.signal.aborted) return;
      showPage(data, !!html, action);
      $('view-import').scrollTop = 0;
    } catch (err) {
      if (!task.signal.aborted) {
        handoff.hidden = action === 'browse';
        if (action === 'browse') alternatives(true);
        message(desktop && action === 'search' ? err.message + ' 可点「搜索书目」使用已保存的登录。' : err.message, true);
      }
    } finally {
      if (controller === task) {
        controller = null;
        busy(false);
      }
    }
  }

  async function send(action, path) {
    const query = input.value.trim();
    if (sending || !site.value || (action !== 'login' && (!query || panel.hidden))) return;
    const current = generation;
    sending = true;
    if (action === 'open' || action === 'login') stop();
    if (action === 'open' || action === 'link') handoff.hidden = false;
    try {
      const payload = action === 'login' ? {action} :
        path ? {action,path} : {action,query,page:targetPage};
      const data = await request(payload, lifetime.signal);
      if (current === generation && action === 'login') {
        message();
        handoff.hidden = true;
        alternatives(false);
      }
      if (current !== generation || action !== 'link') return;
      try {
        await navigator.clipboard.writeText(data.url);
        if (current === generation) showToast('已复制 Z-Library 搜索链接');
      } catch {
        if (current !== generation) return;
        message('请按 Ctrl + C 复制下方链接');
        link.value = data.url;
        link.hidden = false;
        link.select();
      }
    } catch (err) {
      if (current !== generation) return;
      if (panel.hidden) showToast(err.message);
      else {
        alternatives(true);
        message(err.message, true);
      }
    } finally {
      sending = false;
    }
  }

  function bind(sites, hasWindow, previous, canDownload) {
    for (const host of sites) if (previous?.includes(host)) signedIn.add(host);
    desktop = !!hasWindow;
    login.hidden = more.hidden = quick.hidden = !desktop;
    if (desktop) {
      if (canDownload) importer = createCatalogImport({
        openBook, importCatalogBook, showToast, resolvePath, onAvailability:updateBookAvailability,
        changeBusy(starting) {
          if (starting && detailView?.area.hasAttribute('aria-busy')) closeDetail();
          busy(!!controller);
        }
      });
      $('zlibrary-hint').textContent = '书名、作者或 ISBN';
      submit.title = '在书架查看搜索结果（Ctrl + Enter）';
      login.onclick = () => send('login');
      const webview = window.chrome?.webview;
      const receive = event => {
        if (event.data === 'catalog-account:clear') {
          signedIn.clear();
          confirmed.clear();
          showAccount();
          return;
        }
        if (typeof event.data === 'string' && event.data.startsWith('catalog-account:')) {
          const [,state,host] = event.data.split(':');
          if (!sites.includes(host) || !['in','guest'].includes(state)) return;
          if (state === 'in') signedIn.add(host);
          else signedIn.delete(host);
          confirmed.add(host);
          showAccount();
          return;
        }
        const download = /^catalog-download:(\d{1,2})$/.exec(event.data);
        if (download) {
          importer?.notify('正在下载' + (Number(download[1]) ? ' · ' + download[1] + '%' : '…'));
          return;
        }
        if (event.data === 'catalog-progress:retry-detail') {
          importer?.notify('详情页连接中断，正在重新连接…');
          return;
        }
        if (event.data === 'catalog-progress:file' || event.data === 'catalog-progress:delivery') {
          importer?.notify(event.data === 'catalog-progress:file' ? '已请求文件，等待网站响应…' : '正在连接文件服务器…');
          return;
        }
        if (event.data === 'catalog-progress:verify') {
          const note = '请在弹出的网页完成登录或验证，完成后将自动继续。';
          if (importer?.active) importer.notify(note);
          else if (controller) message(note);
          else if (detailView) detailView.area.textContent = note;
          return;
        }
        const host = sites.find(name => event.data === 'catalog-site:' + name);
        if (!host || host === site.value) return;
        site.value = host;
        site.dispatchEvent(new Event('change'));
      };
      webview?.addEventListener('message',receive);
      lifetime.signal.addEventListener('abort',()=>webview?.removeEventListener?.('message',receive),{once:true});
      quick.onclick = () => previewPage();
      more.onclick = () => alternatives(more.getAttribute('aria-expanded') !== 'true');
      alternatives(false);
    }
    for (const host of sites) site.add(new Option(host, host));
    reset();
    site.onchange = () => {
      reset();
      savePreferences({zLibrarySite:site.value});
    };
    format.onchange = hideRemoved.onchange = render;
    submit.onclick = () => search();
    cancel.onclick = () => { stop(); targetPage = page; submit.focus(); };
    // Clipboard access is limited to a user-initiated paste in this field.
    paste.onbeforeinput = e => e.preventDefault();
    paste.onpaste = e => {
      e.preventDefault();
      const html = e.clipboardData?.getData('text/html');
      if (!html) return message('请从浏览器复制书目列表，或选择保存的 HTML 网页。',true);
      if (new Blob([html]).size > 3*1024*1024) return message('请只复制搜索结果部分，网页不能超过 3 MB',true);
      previewPage(1,html);
    };
    $('zlibrary-file').onclick = () => file.click();
    file.onchange = () => {
      const bookList = file.files[0];
      file.value = '';
      if (!bookList) return;
      if (!/\.html?$/i.test(bookList.name) || !bookList.size || bookList.size > 3*1024*1024) {
        return message('请选择不超过 3 MB 的 HTML 网页。',true);
      }
      previewPage(1,bookList);
    };
    $('zlibrary-copy').onclick = () => send('link');
    $('zlibrary-open').onclick = () => send('open');
    $('zlibrary-collapse').onclick = () => { reset(); input.focus(); };
    $('zlibrary-prev').onclick = () => previewPage(page-1,null,source);
    $('zlibrary-next').onclick = () => previewPage(page+1,null,source);
  }

  input.addEventListener('keydown', e => {
    if (e.key !== 'Enter' || !e.ctrlKey || e.shiftKey || e.altKey || e.metaKey ||
        e.isComposing || e.keyCode === 229 || e.repeat) return;
    e.preventDefault();
    search();
  }, {signal:lifetime.signal});

  return {
    bind, update, reset, applyOptions: options => setSite(options.zLibrarySite),
    get importing() {return !!importer?.active;},
    syncShelf(localBooks) {
      importer?.syncShelf(localBooks);
      if (!books.length) return;
      if (hideRemoved.checked && visibleBooks().length !== list.childElementCount) render();
      else updateFilter();
    }
  };
}

// Only fixed package markup is mounted here. All website data is rendered
// with textContent or the local cover renderer, never as remote HTML.
export function activate(host, config) {
  const sites=config.zLibrarySites;
  if (!Array.isArray(sites) || !sites.length) throw new Error('书目插件不可用');
  const lifecycle=new AbortController();
  const input=$('library-query'), label=$('library-search');
  const original={title:label.title, placeholder:input.placeholder, aria:input.getAttribute('aria-label')};
  const style=document.createElement('style');
  style.textContent=styles;
  const owned=[style];
  let view;
  function mount(before, markup) {
    const template=document.createElement('template');
    template.innerHTML=markup;
    const node=template.content.firstElementChild;
    $(before).before(node);
    owned.push(node);
  }
  function dispose() {
    host.setShelfSearch(null);
    view?.reset();
    lifecycle.abort();
    owned.forEach(node=>node.remove());
    label.title=original.title;
    input.placeholder=original.placeholder;
    input.setAttribute('aria-label',original.aria);
  }
  try {
    document.head.append(style);
    mount('dropzone',accountMarkup);
    mount('reading-feature',searchMarkup);
    mount('scan-status',transferMarkup);
    label.title='输入时只查本地书架，按 Ctrl + Enter 搜索 Z-Library';
    input.placeholder='搜索书架或 Z-Library';
    input.setAttribute('aria-label',input.placeholder);
    view=createZLibrary(host,lifecycle);
    view.bind(sites,config.zLibraryDesktop,config.zLibrarySignedIn,config.zLibraryImport);
    host.setShelfSearch(view);
    return {
      dispose,
      beforeDisable() {
        if (view.importing) return '请等待当前书籍导入完成，或先取消导入。';
      }
    };
  } catch (err) {
    dispose();
    throw err;
  }
}
