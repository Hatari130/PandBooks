// PandBooks reader extension. Loaded only from a verified local installation.
export function activate({state,api,esc,showToast,openDrawer,closeAllDrawers,syncPluginChrome}) {
  const drawer=document.getElementById('vocab-drawer');
  drawer.innerHTML=`
      <div class="drawer-header">
        <div class="drawer-title">生词本</div>
        <div class="drawer-head-actions">
          <span id="vocab-drawer-stat" class="mono-num">0 词</span>
          <button class="drawer-close" data-close-drawer type="button">×</button>
        </div>
      </div>
      <div class="vocab-top-controls">
        <div class="vocab-add-row">
          <input id="inp-vocab-quick" type="text" placeholder="输入生词或短语，按回车收录…" />
          <button id="btn-vocab-quick-add" class="hero-pill-btn sm" type="button">收录</button>
        </div>
        <div class="vocab-filter-row">
          <div class="pill-seg compact" id="vocab-filter-seg">
            <button type="button" data-vfilter="all" class="seg-btn is-active">全部</button>
            <button type="button" data-vfilter="book" class="seg-btn">本书</button>
            <button type="button" data-vfilter="learning" class="seg-btn">未掌握</button>
            <button type="button" data-vfilter="mastered" class="seg-btn">已掌握</button>
          </div>
          <input id="inp-vocab-search" class="vocab-search-input" type="text" placeholder="搜索生词或释义…" />
        </div>
      </div>
      <div id="vocab-list" class="vocab-list"></div>
      <div class="drawer-footer">
        <button id="btn-vocab-export-anki" class="studio-pill-btn sm" type="button">导出 Anki (.tsv)</button>
        <button id="btn-vocab-export-md" class="studio-pill-btn sm" type="button">导出 Markdown</button>
      </div>`;
  drawer.querySelector('[data-close-drawer]').onclick=closeAllDrawers;
  const dock=document.getElementById('btn-plugin-vocab');
  let disposed=false;
  state.vocabFilter='all';
  state.vocabSearch='';
  const renderVocabList = () => {
    const box = document.getElementById('vocab-list');
    const stat = document.getElementById('vocab-drawer-stat');
    if (disposed || !box) return;

    const q = (state.vocabSearch || '').trim().toLowerCase();
    const filtered = (state.vocabItems || []).filter((it) => {
      if (state.vocabFilter === 'book' && state.activeBookId && it.bookId !== state.activeBookId) return false;
      if (state.vocabFilter === 'learning' && it.mastered) return false;
      if (state.vocabFilter === 'mastered' && !it.mastered) return false;
      if (q) {
        const hay = `${it.word} ${it.reading || ''} ${it.meaning || ''} ${it.note || ''} ${it.sentenceOrig || ''}`.toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });

    if (stat) stat.textContent = `${filtered.length} / ${(state.vocabItems || []).length} 词`;
    if (filtered.length === 0) {
      box.innerHTML = `<div class="empty-lib-hint">暂无匹配生词<br/>在正文划选外文词句点「生词本」即可收录，优先使用已启用的离线词库</div>`;
      return;
    }

    box.innerHTML = filtered.map((it) => `
      <div class="vocab-card ${it.mastered ? 'is-mastered' : ''}">
        <div class="vocab-card-head">
          <div class="vocab-word-group">
            <span class="vocab-word">${esc(it.word)}</span>
            ${it.reading ? `<span class="vocab-reading">${esc(it.reading)}</span>` : ''}
            ${it.pos ? `<span class="vocab-pos">${esc(it.pos)}</span>` : ''}
          </div>
          <div class="vocab-card-ops">
            <button type="button" class="vocab-op-btn ${it.mastered ? 'is-done' : ''}" data-vocab-master="${esc(it.id)}" data-next="${it.mastered ? '0' : '1'}">${it.mastered ? '✓ 已掌握' : '标记掌握'}</button>
            <button type="button" class="vocab-op-btn" data-vocab-del="${esc(it.id)}" title="删除">×</button>
          </div>
        </div>
        <div class="vocab-meaning">${esc(it.meaning)}</div>
        ${it.note ? `<div class="vocab-note">${esc(it.note)}</div>` : ''}
        ${(it.sentenceOrig || it.sentenceZh) ? `
          <div class="vocab-ctx">
            ${it.sentenceOrig ? `<div>${esc(it.sentenceOrig)}</div>` : ''}
            ${it.sentenceZh ? `<div>${esc(it.sentenceZh)}</div>` : ''}
          </div>
        ` : ''}
        ${it.bookTitle ? `<div class="vocab-source">《${esc(it.bookTitle)}》${it.chapterNum ? ` · 第 ${it.chapterNum} 章` : ''}</div>` : ''}
      </div>
    `).join('');

    box.querySelectorAll('[data-vocab-master]').forEach((btn) => {
      btn.addEventListener('click', async () => {
        const id = btn.getAttribute('data-vocab-master');
        const mastered = btn.getAttribute('data-next') === '1';
        const res = await api('/api/plugins/vocab/master', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ id, mastered })
        });
        if (disposed) return;
      state.vocabItems = res.items || [];
        renderVocabList();
      });
    });

    box.querySelectorAll('[data-vocab-del]').forEach((btn) => {
      btn.addEventListener('click', async () => {
        const id = btn.getAttribute('data-vocab-del');
        const res = await api('/api/plugins/vocab/delete', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ id })
        });
        if (disposed) return;
      state.vocabItems = res.items || [];
        state.vocabCount = res.totalCount || 0;
        syncPluginChrome();
        renderVocabList();
      });
    });
  };

  const openVocabDrawer = async () => {
    openDrawer('vocab-drawer');
    try {
      const res = await api('/api/plugins/vocab/list');
      if (disposed) return;
      state.vocabItems = res.items || [];
      state.vocabCount = res.totalCount || 0;
      syncPluginChrome();
      renderVocabList();
    } catch (err) {
      showToast(err.message);
    }
  };

  const addVocabEntry = async (word, ctx = null) => {
    const clean = (word || '').trim();
    if (!clean) return;
    showToast(state.connection?.configured ? `正在查词并收录「${clean}」…` : `正在本机收录「${clean}」…`);
    try {
      const b = state.activeBook;
      const res = await api('/api/plugins/vocab/add', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          word: clean,
          sentenceOrig: ctx?.blockOrig || '',
          sentenceZh: ctx?.blockZh || '',
          bookId: b?.id || '',
          bookTitle: b ? (b.titleZh || b.titleOrig || '') : '',
          chapterNum: state.activeChapterNum || 0,
          lang: b?.sourceLang || '',
          autoLookup: !!state.connection?.configured
        })
      });
      if (disposed) return;
      state.vocabCount = res.totalCount || (state.vocabCount + 1);
      syncPluginChrome();
      if (!document.getElementById('vocab-drawer')?.classList.contains('hidden')) {
        const listRes = await api('/api/plugins/vocab/list');
        state.vocabItems = listRes.items || [];
        renderVocabList();
      }
      const it = res.item;
      const preview = it?.meaning ? `：${it.meaning.slice(0, 28)}` : '';
      showToast(`已收录「${it?.word || clean}」${preview}`);
    } catch (err) {
      showToast(err.message);
    }
  };

  dock.onclick=openVocabDrawer;
  document.getElementById('btn-vocab-quick-add')?.addEventListener('click', async () => {
    const inp = document.getElementById('inp-vocab-quick');
    const w = inp.value.trim();
    if (!w) return;
    inp.value = '';
    await addVocabEntry(w, null);
  });
  document.getElementById('inp-vocab-quick')?.addEventListener('keydown', async (e) => {
    if (e.key === 'Enter') {
      e.preventDefault();
      const w = e.currentTarget.value.trim();
      if (!w) return;
      e.currentTarget.value = '';
      await addVocabEntry(w, null);
    }
  });
  document.querySelectorAll('#vocab-filter-seg .seg-btn').forEach((btn) => {
    btn.addEventListener('click', () => {
      state.vocabFilter = btn.getAttribute('data-vfilter') || 'all';
      document.querySelectorAll('#vocab-filter-seg .seg-btn').forEach((b) => b.classList.toggle('is-active', b === btn));
      renderVocabList();
    });
  });
  document.getElementById('inp-vocab-search')?.addEventListener('input', (e) => {
    state.vocabSearch = e.target.value;
    renderVocabList();
  });
  document.getElementById('btn-vocab-export-anki')?.addEventListener('click', async () => {
    const bookId = state.vocabFilter === 'book' ? (state.activeBookId || '') : '';
    const res = await api('/api/plugins/vocab/export', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ bookId, format: 'anki' })
    });
    showToast(`已导出 ${res.fileName}`);
  });
  document.getElementById('btn-vocab-export-md')?.addEventListener('click', async () => {
    const bookId = state.vocabFilter === 'book' ? (state.activeBookId || '') : '';
    const res = await api('/api/plugins/vocab/export', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ bookId, format: 'md' })
    });
    showToast(`已导出 ${res.fileName}`);
  });
  return {
    add:addVocabEntry,
    dispose() {
      disposed=true;
      dock.onclick=null;
      state.vocabItems=[];
      drawer.replaceChildren();
    }
  };
}
