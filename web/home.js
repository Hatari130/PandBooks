import { progressPercent, resolveChapter } from './reader-state.js';

const $ = id => document.getElementById(id);
const collator = new Intl.Collator('zh-CN', {numeric:true, sensitivity:'base'});
const stages = {
  ocr_running: '云端识别中', parsing_local: '正在解析', uploading: '正在添加', error: '解析未完成'
};
const nameOf = b => b.titleOrig?.trim() || b.titleZh?.trim() || '未命名书籍';
const matches = (book, query) => !query || [book.titleOrig, book.titleZh, book.author]
  .some(text => text?.toLocaleLowerCase().includes(query));

function binding(book) {
  const title=book.titleOrig || book.id || '';
  let hash=5381;
  for (const char of title.slice(0,64)) hash=(hash*33+char.codePointAt(0))>>>0;
  return hash%5;
}

// Reading order uses the saved position, never a translation job or an edit.
export function shelfEntry(book, record) {
  const ready = book.parseStatus === 'ready' && !!book.chapters?.length;
  const pos = ready && record?.position;
  const percent = progressPercent(pos?.progress);
  const status = !ready ? 'pending' : !pos ? 'unread' : percent === 100 ? 'finished' : 'reading';
  const label = !ready ? stages[book.parseStatus] || '暂无正文' : !pos ? '未读' :
    percent === 100 ? '已读完' : percent ? '已读 ' + percent + '%' : '刚开始';
  return {
    book, title:nameOf(book), status, label, percent,
    marked:!!record?.bookmarks?.length,
    added:Date.parse(book.createdAt) || 0,
    updated:pos ? record.updated || 0 : 0,
    position:pos || null
  };
}

const newest = (a,b) => b.added - a.added;
const recent = (a,b) => b.updated - a.updated || newest(a,b);
const sortBy = {added:newest, read:recent, title:(a,b) => collator.compare(a.title,b.title)};

export function shelfSelection(entries, category, query, order) {
  const term = query.trim().toLocaleLowerCase();
  return entries.filter(item => (category === 'all' || item.status === category ||
    (category === 'marked' && item.marked)) && matches(item.book, term)).sort(sortBy[order] || newest);
}

export function createHome({state, reader, esc, openBook, openSettings, savePreferences}) {
  let shelfSearch;
  const dockQuery = $('shelf-query');
  const search = $('library-query');
  const grid = $('shelf-books');
  const sort = $('shelf-sort');
  const filters = [...$('shelf-filters').querySelectorAll('button')];
  let category = 'all', entries = [], current;

  function cover({book, title}, small = false) {
    const image = book.hasCover
      ? `<img alt="" loading="lazy" decoding="async" src="/api/books/cover?id=${encodeURIComponent(book.id)}&v=${encodeURIComponent(book.parseRevision || '')}">` : '';
    const print = small
      ? '<span>'+esc(([...title.trim()][0] || '书').toUpperCase())+'</span>'
      : `<span class="cover-name">${esc(title)}</span><span class="cover-by">${esc(book.author || '')}</span><span class="cover-art"></span>`;
    return `<span aria-hidden="true" class="${small ? 'mini-cover' : 'shelf-cover'}" data-binding="${binding(book)}">${image}${print}</span>`;
  }

  function tile(item) {
    const {book, title, label, percent, status} = item;
    const by = book.author?.trim() || '';
    const info = [book.sourceFormat?.toUpperCase(), book.chapters?.length ? book.chapters.length+' 章' : ''].filter(Boolean).join(' · ');
    const hint = [title, by, info, label].filter(Boolean).join(' · ');
    return `<button type="button" class="shelf-card" data-shelf-id="${esc(book.id)}" title="${esc(hint)}">
      ${cover(item)}
      <span class="shelf-info">
        <strong>${esc(title)}</strong>
        <span class="shelf-by">${esc(by || info)}</span>
      </span>
      <span class="shelf-status" data-status="${status}">
        <span class="progress-track"><span class="progress-fill" style="width:${percent}%"></span></span>
        <span>${label}</span>
      </span>
    </button>`;
  }

  function renderRecent() {
    const books = entries.filter(item => item.position).sort(recent);
    current = books.find(item => item.status === 'reading');
    $('recent-section').hidden = !books.length;
    $('recent-books').innerHTML = books.slice(0,3).map(item =>
      `<button type="button" class="recent-link" data-resume="${esc(item.book.id)}" title="${esc(item.title+' · '+item.label)}">
        ${cover(item,true)}
        <span class="recent-text"><strong>${esc(item.title)}</strong><small>${item.label}</small></span>
      </button>`).join('');
    const button = $('continue-book');
    button.hidden = !current;
    if (!current) return;
    const {book, title, position, percent} = current;
    const number = resolveChapter(book, position);
    const chapter = book.chapters.find(ch => ch.number === number);
    const chapterTitle = (chapter?.titleOrig || chapter?.titleZh || '第 ' + number + ' 章').replace(/\*\*/g,'');
    const page = book.pageCount && position.page ? '第 '+position.page+' 页' : '';
    const location = [book.author?.trim(), chapterTitle, page].filter(Boolean).join('  ·  ');
    button.title = '继续阅读《'+title+'》 · '+location;
    $('continue-title').textContent = title;
    $('continue-meta').textContent = location;
    $('continue-percent').textContent = percent ? percent+'%' : '开篇';
    button.querySelector('.progress-fill').style.width = percent+'%';
  }

  function showCollection() {
    const all = category === 'all';
    const searching = !!search.value.trim();
    $('reading-feature').hidden = searching || (!!entries.length && (!all || !current));
    $('library-empty').hidden = searching || !!entries.length;
    $('collection').hidden = !entries.length && !searching;
    for (const button of filters) {
      const selected = category === button.dataset.filter;
      button.setAttribute('aria-pressed',String(selected));
      if (selected) $('collection-title').textContent = searching && all ? '本地书架' : button.querySelector('span').textContent;
    }
    const visible = shelfSelection(entries,category,search.value,sort.value);
    $('collection-count').textContent = visible.length+' 本';
    $('collection-empty').hidden = !!visible.length;
    $('collection-empty').querySelector('p').textContent = searching ?
      (all ? '本地书架没有找到相关书籍' : '当前分类没有找到相关书籍') : '这个分类还没有书';
    grid.innerHTML = visible.map(tile).join('');
  }

  // Extensions augment the live query without taking ownership of local
  // results, selection or reading position. Unmount keeps the query intact.
  function setShelfSearch(extension) {
    shelfSearch=extension;
    if (!extension) return;
    extension.applyOptions(state.settings);
    extension.syncShelf(state.books);
    extension.update();
  }

  function render() {
    shelfSearch?.syncShelf(state.books);
    entries = state.books.map(book => shelfEntry(book, reader.recordFor(book)));
    for (const button of filters) {
      const key = button.dataset.filter;
      button.querySelector('small').textContent = key === 'all' ? entries.length :
        entries.filter(item => key === 'marked' ? item.marked : item.status === key).length;
    }
    renderRecent();
    showCollection();
  }

  // The compact reader switcher has its own query. Collapsing it always
  // exposes all the spines, including ones hidden by a previous search.
  function filter() {
    if (!state.activeBookId) return;
    $('shelf-search').hidden = state.books.length < 4;
    if ($('shelf-search').hidden) dockQuery.value = '';
    const term = $('dock-island').classList.contains('is-collapsed') ? '' : dockQuery.value.trim().toLocaleLowerCase();
    const items = $('book-list').querySelectorAll('[data-book-id]');
    items.forEach((el,i) => { el.hidden = !matches(state.books[i], term); });
    const empty = !!items.length && !$('book-list').querySelector('[data-book-id]:not([hidden])');
    $('book-list').hidden = empty;
    $('shelf-no-match').hidden = !empty;
  }

  function leave() {
    // Drop full-size jacket nodes and old book references while reading.
    shelfSearch?.reset();
    grid.replaceChildren();
    $('recent-books').replaceChildren();
    entries = [];
    current = null;
  }

  function reset() {
    category = 'all';
    search.value = dockQuery.value = '';
    shelfSearch?.update();
  }

  function selectCategory(key) {
    category = key;
    search.value = '';
    shelfSearch?.update();
    $('view-import').scrollTop = 0;
    showCollection();
  }

  function setView(view) {
    grid.dataset.view = view === 'list' ? 'list' : 'covers';
    for (const button of $('shelf-views').querySelectorAll('button')) {
      button.setAttribute('aria-pressed',String(button.dataset.view === grid.dataset.view));
    }
  }

  function applyOptions(options) {
    const {shelfView, shelfSort}=options;
    shelfSearch?.applyOptions(options);
    setView(shelfView);
    const order = Object.hasOwn(sortBy, shelfSort) ? shelfSort : 'added';
    if (sort.value !== order) {
      sort.value = order;
      if (entries.length) showCollection();
    }
  }

  function bind() {
    // Missing artwork in an older library still gets a readable jacket.
    document.addEventListener('error', e => {
      if (e.target.matches?.('.shelf-cover img,.mini-cover img')) e.target.remove();
    },true);
    $('home-ai-settings').onclick = () => openSettings('engine');
    $('continue-book').onclick = () => { if (current) openBook(current.book.id); };
    $('recent-books').onclick = e => {
      const link = e.target.closest('[data-resume]');
      if (link) openBook(link.dataset.resume);
    };
    grid.onclick = e => {
      const link = e.target.closest('[data-shelf-id]');
      if (link) openBook(link.dataset.shelfId);
    };
    filters.forEach(button => button.onclick = () => selectCategory(button.dataset.filter));
    $('collection-empty').querySelector('button').onclick = () => selectCategory('all');
    dockQuery.oninput = filter;
    search.oninput = () => {
      shelfSearch?.update();
      showCollection();
    };
    window.addEventListener('keydown', e => {
      if (state.activeBookId || e.isComposing ||
          !(e.ctrlKey || e.metaKey) || e.shiftKey || e.altKey || e.key.toLowerCase() !== 'f' ||
          e.target.closest('#ai-side-panel') || document.querySelector('dialog[open],.drawer:not(.hidden)')) return;
      e.preventDefault();
      search.focus();
      search.select();
    });
    for (const input of [dockQuery, search]) input.onkeydown = e => {
      if (e.key !== 'Enter' || e.isComposing || e.keyCode === 229 || e.repeat) return;
      if (e.ctrlKey || e.altKey || e.metaKey || e.shiftKey) return;
      const first = input === search ? grid.firstElementChild : $('book-list').querySelector('.book-item:not([hidden])');
      first?.click();
    };
    $('shelf-views').onclick = e => {
      const button = e.target.closest('button[data-view]');
      if (button && button.dataset.view !== grid.dataset.view) savePreferences({shelfView:button.dataset.view});
    };
    sort.onchange = () => {
      showCollection();
      savePreferences({shelfSort:sort.value});
    };
  }
  return {bind, setShelfSearch, applyOptions, render, filter, reset, leave, miniCover:(book,title) => cover({book,title},true)};
}
