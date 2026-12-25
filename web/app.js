let pdfjsLibPromise = null;
async function getPdfJs() {
  if (!pdfjsLibPromise) {
    pdfjsLibPromise = import('/vendor/pdf.min.mjs').then((mod) => {
      mod.GlobalWorkerOptions.workerSrc = '/vendor/pdf.worker.min.mjs';
      return mod;
    });
  }
  return pdfjsLibPromise;
}

function postHostDiag(payload) {
  try {
    if (window.chrome && window.chrome.webview) {
      window.chrome.webview.postMessage(JSON.stringify(payload));
    }
  } catch {
    // ignore outside WebView2
  }
}

window.addEventListener('error', (e) => {
  postHostDiag({ type: 'js_error', message: String(e.message || e.error || 'unknown') });
});
window.addEventListener('unhandledrejection', (e) => {
  postHostDiag({ type: 'js_rejection', message: String(e.reason || 'unknown') });
});

const state = {
  settings: null,
  storage: null,
  presets: [],
  clis: [],
  books: [],
  activeBookId: null,
  activeBook: null,
  activeChapterNum: 1,
  activeChapter: null,
  readerMode: 'bilingual', // 'bilingual' | 'zh_focus' | 'orig_only'
  extractMode: 'pdf_local', // 'pdf_local' | 'paddle_ocr'
  editingBlockId: null,
  openInlineOrigIds: new Set(),
  jobStatus: { running: false },
  pollTimer: null
};

/* ==================== Helpers ==================== */
function esc(s = '') {
  return String(s).replace(/[&<>"']/g, (c) => ({
    '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;'
  })[c]);
}

function renderRichText(raw = '') {
  const stash = [];
  let s = String(raw);
  s = s.replace(/<sup>([^<]{1,24})<\/sup>/gi, (_, inner) => {
    const token = `\u0000S${stash.length}\u0000`;
    stash.push(`<sup class="mono-label accent">${esc(inner)}</sup>`);
    return token;
  });
  s = esc(s);
  s = s.replace(/\*\*([^*\n]+)\*\*/g, '<strong>$1</strong>');
  s = s.replace(/(?<!\*)\*([^*\n]+)\*(?!\*)/g, '<em>$1</em>');
  s = s.replace(/\n/g, '<br/>');
  stash.forEach((html, i) => {
    s = s.split(`\u0000S${i}\u0000`).join(html);
  });
  return s;
}

let toastTimer = null;
function showToast(msg) {
  const el = document.getElementById('toast');
  if (!el) return;
  el.textContent = msg;
  el.classList.add('is-visible');
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => el.classList.remove('is-visible'), 2400);
}

async function api(path, opts = {}) {
  const res = await fetch(path, opts);
  const data = await res.json().catch(() => ({}));
  if (!res.ok || data.error) {
    throw new Error(data.message || `请求失败 (${res.status})`);
  }
  return data;
}

/* ==================== Theme & Settings ==================== */
function applyTheme(theme) {
  const next = theme === 'dark' ? 'dark' : 'light';
  document.documentElement.setAttribute('data-theme', next);
  if (state.settings) state.settings.theme = next;
}

const CLI_BRAND_ICONS = {
  claude: `<img src="/icons/claude.svg" alt="Claude" class="cli-brand-img" />`,
  codex: `<svg viewBox="0 0 24 24" fill="currentColor" fill-rule="evenodd" aria-hidden="true"><path d="M9.205 8.658v-2.26c0-.19.072-.333.238-.428l4.543-2.616c.619-.357 1.356-.523 2.117-.523 2.854 0 4.662 2.212 4.662 4.566 0 .167 0 .357-.024.547l-4.71-2.759a.797.797 0 00-.856 0l-5.97 3.473zm10.609 8.8V12.06c0-.333-.143-.57-.429-.737l-5.97-3.473 1.95-1.118a.433.433 0 01.476 0l4.543 2.617c1.309.76 2.189 2.378 2.189 3.948 0 1.808-1.07 3.473-2.76 4.163zM7.802 12.703l-1.95-1.142c-.167-.095-.239-.238-.239-.428V5.899c0-2.545 1.95-4.472 4.591-4.472 1 0 1.927.333 2.712.928L8.23 5.067c-.285.166-.428.404-.428.737v6.898zM12 15.128l-2.795-1.57v-3.33L12 8.658l2.795 1.57v3.33L12 15.128zm1.796 7.23c-1 0-1.927-.332-2.712-.927l4.686-2.712c.285-.166.428-.404.428-.737v-6.898l1.974 1.142c.167.095.238.238.238.428v5.233c0 2.545-1.974 4.472-4.614 4.472zm-5.637-5.303l-4.544-2.617c-1.308-.761-2.188-2.378-2.188-3.948A4.482 4.482 0 014.21 6.327v5.423c0 .333.143.571.428.738l5.947 3.449-1.95 1.118a.432.432 0 01-.476 0zm-.262 3.9c-2.688 0-4.662-2.021-4.662-4.519 0-.19.024-.38.047-.57l4.686 2.71c.286.167.571.167.856 0l5.97-3.448v2.26c0 .19-.07.333-.237.428l-4.543 2.616c-.619.357-1.356.523-2.117.523zm5.899 2.83a5.947 5.947 0 005.827-4.756C22.287 18.339 24 15.84 24 13.296c0-1.665-.713-3.282-1.998-4.448.119-.5.19-.999.19-1.498 0-3.401-2.759-5.947-5.946-5.947-.642 0-1.26.095-1.88.31A5.962 5.962 0 0010.205 0a5.947 5.947 0 00-5.827 4.757C1.713 5.447 0 7.945 0 10.49c0 1.666.713 3.283 1.998 4.448-.119.5-.19 1-.19 1.499 0 3.401 2.759 5.946 5.946 5.946.642 0 1.26-.095 1.88-.309a5.96 5.96 0 004.162 1.713z"/></svg>`,
  gemini: `<img src="/icons/gemini.svg" alt="Gemini" class="cli-brand-img" />`,
  opencode: `<svg viewBox="0 0 24 24" fill="currentColor" fill-rule="evenodd" aria-hidden="true"><path d="M16 6H8v12h8V6zm4 16H4V2h16v20z"/></svg>`,
  qwen: `<img src="/icons/qwen.svg" alt="Qwen" class="cli-brand-img" />`,
  custom: `<svg viewBox="0 0 24 24" fill="none" aria-hidden="true"><rect x="3" y="4.5" width="18" height="15" rx="3" stroke="currentColor" stroke-width="1.8"/><path d="M7.5 10l2.8 2.2-2.8 2.2M12.5 14.5h4" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"/></svg>`
};

const CLI_SHORT_NAMES = {
  claude: 'Claude',
  codex: 'Codex',
  gemini: 'Gemini',
  opencode: 'OpenCode',
  qwen: 'Qwen',
  custom: '自定义'
};

function updateApiIndicator() {
  const dot = document.getElementById('api-ready-dot');
  const label = document.getElementById('engine-badge-text');
  const iconSlot = document.getElementById('dock-cli-icon');
  if (!dot || !state.settings) return;

  if (state.settings.engineMode === 'cli') {
    const prov = state.settings.cliProvider || 'claude';
    const cli = state.clis.find((c) => c.key === prov);
    const ready = Boolean(
      (prov === 'custom' && state.settings.cliCommand?.trim()) ||
      (cli && cli.installed)
    );
    dot.classList.toggle('is-warn', !ready);
    if (iconSlot) iconSlot.innerHTML = CLI_BRAND_ICONS[prov] || '';
    if (label) {
      label.textContent = CLI_SHORT_NAMES[prov] || 'CLI';
    }
    return;
  }

  if (iconSlot) iconSlot.innerHTML = '';
  const local = (state.settings.baseUrl || '').includes('127.0.0.1') || (state.settings.baseUrl || '').includes('localhost');
  const ready = Boolean((state.settings.apiKey && state.settings.apiKey.trim()) || local);
  dot.classList.toggle('is-warn', !ready);
  if (label) label.textContent = ready ? 'API' : '模型';
}

function switchSettingsTab(tab) {
  const next = tab === 'engine' ? 'engine' : 'general';
  document.getElementById('settings-tab-general')?.classList.toggle('hidden', next !== 'general');
  document.getElementById('settings-tab-engine')?.classList.toggle('hidden', next !== 'engine');
  document.querySelectorAll('#settings-tab-bar .drawer-tab').forEach((btn) => {
    btn.classList.toggle('is-active', btn.getAttribute('data-stab') === next);
  });
}

function openDrawer(id) {
  closeAllDrawers();
  document.getElementById('drawer-backdrop')?.classList.remove('hidden');
  document.getElementById(id)?.classList.remove('hidden');
}

function closeAllDrawers() {
  document.getElementById('drawer-backdrop')?.classList.add('hidden');
  document.querySelectorAll('.drawer').forEach((d) => d.classList.add('hidden'));
  document.getElementById('export-dropdown-panel')?.classList.add('hidden');
}

function syncSettingsEngineMode(mode) {
  const isCli = mode !== 'api';
  document.getElementById('panel-engine-cli')?.classList.toggle('hidden', !isCli);
  document.getElementById('panel-engine-api')?.classList.toggle('hidden', isCli);
  document.querySelectorAll('#engine-mode-seg .seg-btn').forEach((b) => {
    b.classList.toggle('is-active', b.getAttribute('data-emode') === (isCli ? 'cli' : 'api'));
  });
}

function populateSettingsDrawer() {
  const st = state.settings;
  if (!st) return;

  const engineMode = st.engineMode === 'api' ? 'api' : 'cli';
  syncSettingsEngineMode(engineMode);

  const syncCustomCmdVisibility = (prov) => {
    const isCustom = prov === 'custom';
    document.getElementById('custom-cli-wrap')?.classList.toggle('hidden', !isCustom);
    document.getElementById('cli-path-override-wrap')?.classList.toggle('hidden', isCustom);
  };

  // Render compact icon CLI tiles
  const cliBox = document.getElementById('cli-cards');
  if (cliBox) {
    cliBox.innerHTML = state.clis.map((c) => {
      const active = (st.cliProvider || 'claude') === c.key;
      const missing = c.key !== 'custom' && !c.installed;
      const icon = CLI_BRAND_ICONS[c.key] || CLI_BRAND_ICONS.custom;
      const titleTip = c.key === 'custom'
        ? c.hint
        : (c.installed ? `${c.name} · 已检测到 (${c.path || c.command})` : `${c.name} · 未在 PATH 中检测到`);
      return `
        <button type="button" class="cli-card ${active ? 'is-active' : ''} ${missing ? 'is-missing' : ''}" data-cli-key="${esc(c.key)}" title="${esc(titleTip)}">
          <span class="cli-icon-box">${icon}</span>
          <span class="cli-card-meta">
            <span class="cli-card-name">${esc(CLI_SHORT_NAMES[c.key] || c.name)}</span>
            ${c.key === 'custom' ? '' : `<span class="cli-dot ${c.installed ? 'ok' : ''}"></span>`}
          </span>
        </button>
      `;
    }).join('');

    cliBox.querySelectorAll('[data-cli-key]').forEach((btn) => {
      btn.addEventListener('click', () => {
        const key = btn.getAttribute('data-cli-key');
        st.cliProvider = key;
        cliBox.querySelectorAll('.cli-card').forEach((c) => c.classList.toggle('is-active', c === btn));
        syncCustomCmdVisibility(key);
      });
    });
  }

  const curProv = st.cliProvider || 'claude';
  syncCustomCmdVisibility(curProv);
  document.getElementById('set-cli-model').value = st.cliModel || '';
  document.getElementById('set-cli-command').value = curProv === 'custom' ? (st.cliCommand || '') : '';
  const overrideInp = document.getElementById('set-cli-path-override');
  if (overrideInp) overrideInp.value = curProv === 'custom' ? '' : (st.cliCommand || '');

  const chips = document.getElementById('preset-chips');
  chips.innerHTML = state.presets.map((p) => `
    <button type="button" class="preset-chip ${st.provider === p.key ? 'is-active' : ''}" data-preset="${esc(p.key)}">
      ${esc(p.name.replace(/\s*\(.*?\)/g, ''))}
    </button>
  `).join('');

  chips.querySelectorAll('[data-preset]').forEach((btn) => {
    btn.addEventListener('click', () => {
      const key = btn.getAttribute('data-preset');
      const preset = state.presets.find((x) => x.key === key);
      if (!preset) return;
      st.provider = preset.key;
      document.getElementById('set-base-url').value = preset.baseUrl;
      document.getElementById('set-model').value = preset.model;
      chips.querySelectorAll('.preset-chip').forEach((c) => c.classList.toggle('is-active', c === btn));
    });
  });

  document.getElementById('set-base-url').value = st.baseUrl || '';
  document.getElementById('set-api-key').value = st.apiKey || '';
  document.getElementById('set-model').value = st.model || '';
  document.getElementById('set-target-lang').value = st.targetLang || '简体中文';
  document.getElementById('set-style').value = st.stylePreset || 'academic';
  document.getElementById('set-custom-prompt').value = st.customPrompt || '';
  document.getElementById('set-concurrency').value = st.concurrency || 3;
  document.getElementById('set-batch-chars').value = st.batchMaxChars || 2000;
  document.getElementById('set-temp').value = st.temperature || 0.25;
  document.getElementById('set-paddle-token').value = st.paddleToken || '';
  const expInp = document.getElementById('set-exports-dir');
  if (expInp) {
    expInp.value = st.exportsDir || '';
    expInp.placeholder = state.storage?.exportsDir || '默认随书库目录（exports）';
  }
  document.getElementById('set-min-tray').checked = st.minimizeToTray !== false;
  document.getElementById('custom-prompt-wrap').classList.toggle('hidden', st.stylePreset !== 'custom');
  document.getElementById('test-api-result').textContent = '';
  renderStorageInfo();
  api('/api/storage/info').then((res) => {
    if (res.storage) {
      state.storage = res.storage;
      renderStorageInfo();
    }
  }).catch(() => {});
}

function fmtMB(bytes = 0) {
  const mb = bytes / (1024 * 1024);
  if (mb < 0.1 && bytes > 0) return `${Math.max(1, Math.round(bytes / 1024))} KB`;
  return `${mb.toFixed(1)} MB`;
}

function renderStorageInfo() {
  const info = state.storage;
  if (!info) return;
  const badge = document.getElementById('storage-mode-badge');
  const pathEl = document.getElementById('storage-path-text');
  const sizeEl = document.getElementById('storage-size-text');
  const btnPortable = document.getElementById('btn-storage-portable');
  if (badge) {
    const modeLabels = { portable: '便携模式', custom: '自定义目录', default: '默认 C 盘' };
    badge.textContent = modeLabels[info.mode] || '自定义';
    badge.classList.toggle('is-portable', info.mode === 'portable');
  }
  if (pathEl) {
    pathEl.textContent = info.dataDir || '—';
    pathEl.title = info.dataDir || '';
  }
  if (sizeEl) {
    sizeEl.textContent = `书库 ${fmtMB(info.booksBytes)}（含源文件 ${fmtMB(info.sourcesBytes)}）· 浏览器缓存 ${fmtMB(info.webViewBytes)}`;
  }
  if (btnPortable) {
    btnPortable.classList.toggle('hidden', info.mode === 'portable');
  }
  const expInp = document.getElementById('set-exports-dir');
  if (expInp && !expInp.value) {
    expInp.placeholder = info.exportsDir || '默认随书库目录（exports）';
  }
}

function collectSettingsForm() {
  const activeModeBtn = document.querySelector('#engine-mode-seg .seg-btn.is-active');
  const engineMode = activeModeBtn ? activeModeBtn.getAttribute('data-emode') : (state.settings?.engineMode || 'cli');
  const cliProv = state.settings?.cliProvider || 'claude';
  const cliCommand = cliProv === 'custom'
    ? document.getElementById('set-cli-command').value.trim()
    : (document.getElementById('set-cli-path-override')?.value.trim() || '');
  return {
    engineMode,
    cliProvider: cliProv,
    cliCommand,
    cliModel: document.getElementById('set-cli-model').value.trim(),
    provider: state.settings?.provider || 'deepseek',
    baseUrl: document.getElementById('set-base-url').value.trim(),
    apiKey: document.getElementById('set-api-key').value.trim(),
    model: document.getElementById('set-model').value.trim(),
    targetLang: document.getElementById('set-target-lang').value.trim() || '简体中文',
    stylePreset: document.getElementById('set-style').value,
    customPrompt: document.getElementById('set-custom-prompt').value.trim(),
    concurrency: parseInt(document.getElementById('set-concurrency').value, 10) || 3,
    batchMaxChars: parseInt(document.getElementById('set-batch-chars').value, 10) || 2000,
    temperature: parseFloat(document.getElementById('set-temp').value) || 0.25,
    paddleToken: document.getElementById('set-paddle-token').value.trim(),
    paddleModel: 'PaddleOCR-VL-1.8',
    exportsDir: document.getElementById('set-exports-dir')?.value.trim() || '',
    theme: state.settings?.theme || 'dark',
    minimizeToTray: document.getElementById('set-min-tray').checked
  };
}

/* ==================== Bookshelf Rendering ==================== */
function renderSidebar() {
  document.getElementById('library-count').textContent = String(state.books.length);
  const box = document.getElementById('book-list');
  if (state.books.length === 0) {
    box.innerHTML = `<div class="empty-lib-hint">书架尚无藏书<br/>拖入 PDF / EPUB 即刻开卷</div>`;
    return;
  }

  box.innerHTML = state.books.map((b) => {
    const active = b.id === state.activeBookId;
    const title = b.titleZh || b.titleOrig || '未命名书籍';
    const pct = b.totalBlocks > 0 ? Math.round((b.translatedCount / b.totalBlocks) * 100) : 0;
    const monogram = (title.trim()[0] || '书').toUpperCase();
    const coverHTML = b.hasCover
      ? `<img src="/api/books/cover?id=${encodeURIComponent(b.id)}&t=${b.hasCover ? 1 : 0}" alt="" />`
      : esc(monogram);

    let sub = `${b.chapters?.length || 0} 章`;
    if (b.parseStatus === 'ocr_running') sub = '云端 OCR 识别中…';
    else if (b.parseStatus === 'parsing_local') sub = '正在解析文本…';
    else if (b.parseStatus === 'error') sub = '待处理扫描件';
    else if (pct >= 100 && b.totalBlocks > 0) sub += ' · 已译完';
    else sub += ` · 已译 ${pct}%`;

    return `
      <div class="book-item ${active ? 'is-active' : ''}" data-book-id="${esc(b.id)}">
        <div class="mini-cover">${coverHTML}</div>
        <div class="book-item-body">
          <div class="book-item-title">${esc(title)}</div>
          <div class="book-item-sub">${esc(sub)}</div>
          <div class="book-item-prog">
            <div class="progress-track slim"><div class="progress-fill" style="width:${pct}%"></div></div>
          </div>
        </div>
      </div>
    `;
  }).join('');

  box.querySelectorAll('[data-book-id]').forEach((el) => {
    el.addEventListener('click', () => selectBook(el.getAttribute('data-book-id')));
  });
}

function showImportStage() {
  state.activeBookId = null;
  state.activeBook = null;
  document.getElementById('view-import').classList.remove('hidden');
  document.getElementById('view-book').classList.add('hidden');
  renderSidebar();
}

async function selectBook(bookId, keepChapter = false) {
  try {
    const data = await api(`/api/books/detail?id=${encodeURIComponent(bookId)}`);
    state.activeBookId = bookId;
    state.activeBook = data.book;
    state.jobStatus = data.jobStatus || { running: false };

    const idx = state.books.findIndex((x) => x.id === bookId);
    if (idx >= 0) state.books[idx] = data.book;
    else state.books.unshift(data.book);

    document.getElementById('view-import').classList.add('hidden');
    document.getElementById('view-book').classList.remove('hidden');

    renderSidebar();
    renderBookHeader();
    renderChapterList();
    syncJobPill();

    if (data.book.chapters && data.book.chapters.length > 0) {
      const targetChap = keepChapter && data.book.chapters.some((c) => c.number === state.activeChapterNum)
        ? state.activeChapterNum
        : data.book.chapters[0].number;
      await loadChapter(targetChap);
    } else {
      state.activeChapter = null;
      const sheet = document.getElementById('paper-sheet');
      if (sheet) {
        sheet.innerHTML = `<div class="empty-lib-hint">${esc(data.book.parseMessage || '正在准备章节内容…')}</div>`;
      }
    }
  } catch (err) {
    showToast(err.message);
  }
}

function renderBookHeader() {
  const b = state.activeBook;
  if (!b) return;

  const coverBox = document.getElementById('book-cover-box');
  if (b.hasCover) {
    coverBox.innerHTML = `<img src="/api/books/cover?id=${encodeURIComponent(b.id)}" alt="" />`;
  } else {
    coverBox.textContent = ((b.titleZh || b.titleOrig || 'B')[0] || 'B').toUpperCase();
  }

  document.getElementById('book-format-badge').textContent = (b.sourceFormat || 'PDF').toUpperCase();
  document.getElementById('book-lang-badge').textContent = `${(b.sourceLang || 'EN').toUpperCase()}→ZH`;
  const zhChars = b.zhChars || 0;
  const zhPart = zhChars >= 10000
    ? ` · ${(zhChars / 10000).toFixed(1)}万字`
    : (zhChars > 0 ? ` · ${zhChars.toLocaleString()}字` : '');
  document.getElementById('book-stats-line').textContent =
    `${b.chapters?.length || 0}章 · ${b.translatedCount || 0}/${b.totalBlocks || 0}段${zhPart}`;

  const titleInput = document.getElementById('inp-book-title-zh');
  titleInput.placeholder = b.titleOrig || '点击拟定中文书名…';
  if (document.activeElement !== titleInput) {
    titleInput.value = b.titleZh || '';
  }
  const showOrigSub = Boolean(b.titleZh && b.titleOrig && b.titleZh.trim() !== b.titleOrig.trim());
  const origEl = document.getElementById('book-title-orig');
  origEl.textContent = showOrigSub ? b.titleOrig : '';
  origEl.classList.toggle('hidden', !showOrigSub);
  const authorEl = document.getElementById('book-author-label');
  authorEl.textContent = b.author ? (showOrigSub ? `· ${b.author}` : b.author) : '';
  authorEl.classList.toggle('hidden', !b.author);
  const sepEl = document.getElementById('book-meta-sep');
  if (sepEl) sepEl.classList.toggle('hidden', !showOrigSub && !b.author);

  const pct = b.totalBlocks > 0 ? Math.round((b.translatedCount / b.totalBlocks) * 100) : 0;
  document.getElementById('book-total-bar').style.width = `${pct}%`;
  const progEl = document.getElementById('book-prog-text');
  progEl.textContent = `${pct}%`;
  progEl.classList.toggle('is-active', pct > 0);
  document.getElementById('glossary-badge').textContent = String((b.glossary || []).length);

  const btnTr = document.getElementById('btn-translate-book');
  const isThisRunning = state.jobStatus?.running && state.jobStatus?.bookId === b.id;
  if (isThisRunning) {
    btnTr.innerHTML = `<span>❚❚ 暂停翻译</span>`;
  } else if (b.translatedCount > 0 && b.translatedCount < b.totalBlocks) {
    btnTr.innerHTML = `<span>▶ 继续断点续译</span>`;
  } else if (b.totalBlocks > 0 && b.translatedCount >= b.totalBlocks) {
    btnTr.innerHTML = `<span>↻ 全书重新校译</span>`;
  } else {
    btnTr.innerHTML = `<span>▶ 开始全书翻译</span>`;
  }

  const alertBox = document.getElementById('book-parse-alert');
  const alertMsg = document.getElementById('book-parse-msg');
  const btnOcr = document.getElementById('btn-switch-ocr');
  if (b.parseStatus && b.parseStatus !== 'ready') {
    alertBox.classList.remove('hidden');
    alertMsg.textContent = b.parseMessage || '正在解析…';
    btnOcr.classList.toggle('hidden', !(b.sourceFormat === 'pdf' && b.parseStatus === 'error'));
  } else {
    alertBox.classList.add('hidden');
  }
}

function renderChapterList() {
  const b = state.activeBook;
  const box = document.getElementById('chapter-list');
  if (!b || !b.chapters || b.chapters.length === 0) {
    box.innerHTML = '';
    return;
  }
  box.innerHTML = b.chapters.map((c) => {
    const active = c.number === state.activeChapterNum;
    const pct = c.totalBlocks > 0 ? Math.round((c.translatedCount / c.totalBlocks) * 100) : 0;
    const rawLabel = c.titleZh || c.titleOrig || `第 ${c.number} 章`;
    const label = rawLabel.replace(/\*\*/g, '').trim();
    return `
      <div class="chap-item ${active ? 'is-active' : ''}" data-chap-num="${c.number}">
        <div class="chap-item-top">
          <span>${String(c.number).padStart(2, '0')}</span>
          <span>${pct}%</span>
        </div>
        <div class="chap-item-title">${esc(label)}</div>
      </div>
    `;
  }).join('');

  box.querySelectorAll('[data-chap-num]').forEach((el) => {
    el.addEventListener('click', () => loadChapter(parseInt(el.getAttribute('data-chap-num'), 10)));
  });
}

async function loadChapter(chapNum, preserveScroll = false) {
  if (!state.activeBookId) return;
  state.activeChapterNum = chapNum;
  renderChapterList();
  try {
    const scrollBox = document.getElementById('blocks-scroll');
    const prevTop = scrollBox.scrollTop;
    const data = await api(`/api/chapters/get?bookId=${encodeURIComponent(state.activeBookId)}&num=${chapNum}`);
    state.activeChapter = data.chapter;

    document.getElementById('chap-num-tag').textContent = String(chapNum).padStart(2, '0');
    const chapInput = document.getElementById('inp-chap-title-zh');
    if (document.activeElement !== chapInput) {
      chapInput.value = (data.chapter.titleZh || data.chapter.titleOrig || '').replace(/\*\*/g, '').trim();
    }
    renderBlocks();
    scrollBox.scrollTop = preserveScroll ? prevTop : 0;
  } catch (err) {
    showToast(err.message);
  }
}

function buildZhInnerHTML(blk) {
  const isHeading = blk.type === 'heading';
  const isQuote = blk.type === 'blockquote';
  const js = state.jobStatus;
  const isThisBookRunning = Boolean(js && js.running && js.bookId === state.activeBookId);
  const liveDraft = isThisBookRunning && js.liveDrafts ? js.liveDrafts[blk.id] : '';
  const isActive = isThisBookRunning && Array.isArray(js.activeBlockIds) && js.activeBlockIds.includes(blk.id);

  if (blk.zh && blk.zh.trim()) {
    return `<div class="block-zh ${isHeading ? 'is-heading' : ''} ${isQuote ? 'block-quote' : ''}">${renderRichText(blk.zh)}</div>`;
  }
  if (liveDraft && liveDraft.trim()) {
    return `<div class="block-zh is-streaming ${isHeading ? 'is-heading' : ''} ${isQuote ? 'block-quote' : ''}">${renderRichText(liveDraft)}<span class="stream-caret"></span></div>`;
  }
  if (isActive) {
    return `<div class="block-streaming-badge"><span class="pulse-dot sm"></span><span>正在译制中…</span></div>`;
  }
  if (blk.status === 'error') {
    return `<div class="block-error">⚠ 翻译失败：${esc(blk.error || '请点击重译')}</div>`;
  }
  return `<div class="block-placeholder"><span class="block-placeholder-dot"></span><span>待译 · 悬停可单段译制</span></div>`;
}

function patchLiveBlocks() {
  if (!state.activeChapter || !state.activeChapter.blocks) return;
  for (const blk of state.activeChapter.blocks) {
    if (blk.id === state.editingBlockId) continue;
    if (blk.zh && blk.zh.trim()) continue;
    const slot = document.querySelector(`[data-live-zh="${CSS.escape(blk.id)}"]`);
    if (!slot) continue;
    const nextHTML = buildZhInnerHTML(blk);
    if (slot.innerHTML !== nextHTML) {
      slot.innerHTML = nextHTML;
    }
  }
}

function autoResizeEditor(ta) {
  if (!ta) return;
  ta.style.height = 'auto';
  ta.style.height = `${Math.max(ta.scrollHeight + 6, 120)}px`;
}

function renderBlocks() {
  const ch = state.activeChapter;
  const box = document.getElementById('paper-sheet') || document.getElementById('blocks-scroll');
  if (!ch || !ch.blocks) {
    box.innerHTML = '';
    return;
  }

  const mode = state.readerMode;
  box.classList.toggle('is-single-sheet', mode !== 'bilingual');

  const chNumStr = String(ch.number || state.activeChapterNum || 1).padStart(2, '0');
  const chTitleMain = (ch.titleZh || ch.titleOrig || `Chapter ${chNumStr}`).replace(/\*\*/g, '').trim();
  const chTitleSub = (ch.titleZh && ch.titleOrig && ch.titleZh.trim() !== ch.titleOrig.trim())
    ? ch.titleOrig.replace(/\*\*/g, '').trim()
    : '';
  const mastheadHTML = `
    <header class="sheet-masthead">
      <h2 class="sheet-chapter-title">${esc(chTitleMain)}</h2>
      ${chTitleSub ? `<div class="sheet-chapter-sub">${esc(chTitleSub)}</div>` : ''}
    </header>
  `;

  box.innerHTML = mastheadHTML + ch.blocks.map((blk) => {
    if (blk.type === 'hr') {
      return `<hr class="paper-hr" />`;
    }
    if (blk.type === 'image') {
      const imgURL = `/api/books/img?id=${encodeURIComponent(state.activeBookId)}&file=${encodeURIComponent(blk.imgFile)}`;
      const cap = blk.captionZh || blk.captionOrig || '';
      return `
        <figure class="block-figure">
          <img src="${imgURL}" data-zoom-img="${imgURL}" alt="" loading="lazy" />
          ${cap ? `<figcaption class="block-figcaption">${esc(cap)}</figcaption>` : ''}
        </figure>
      `;
    }

    const isHeading = blk.type === 'heading';
    const isQuote = blk.type === 'blockquote';
    const isEditing = state.editingBlockId === blk.id;

    let zhContent = '';
    if (isEditing) {
      zhContent = `
        <textarea id="editor-${esc(blk.id)}" class="block-editor">${esc(blk.zh || blk.orig)}</textarea>
        <div class="block-actions" style="opacity:1;">
          <button type="button" class="micro-btn" data-cancel-edit="${esc(blk.id)}">取消</button>
          <button type="button" class="hero-pill-btn sm" data-save-edit="${esc(blk.id)}">保存译文 (Ctrl+Enter)</button>
        </div>
      `;
    } else {
      zhContent = `<div class="block-zh-body" data-live-zh="${esc(blk.id)}">${buildZhInnerHTML(blk)}</div>`;
    }

    const actionsHTML = isEditing ? '' : `
      <div class="block-actions">
        ${mode === 'zh_focus' ? `<button type="button" class="micro-btn" data-toggle-orig="${esc(blk.id)}">原文对照</button>` : ''}
        <button type="button" class="micro-btn" data-edit-block="${esc(blk.id)}">✎ 编辑</button>
        <button type="button" class="micro-btn" data-retrans-block="${esc(blk.id)}">↻ ${blk.zh ? '重译' : '译此段'}</button>
      </div>
    `;

    if (mode === 'orig_only') {
      return `
        <div class="block-row is-single" id="blk-${esc(blk.id)}">
          <div class="block-orig ${isHeading ? 'is-heading' : ''} ${isQuote ? 'block-quote' : ''}">${renderRichText(blk.orig)}</div>
        </div>
      `;
    }

    if (mode === 'zh_focus') {
      const showOrig = state.openInlineOrigIds.has(blk.id);
      return `
        <div class="block-row is-single" id="blk-${esc(blk.id)}">
          <div class="block-zh-wrap">
            ${zhContent}
            ${actionsHTML}
            ${showOrig ? `<div class="inline-orig-drawer">${renderRichText(blk.orig)}</div>` : ''}
          </div>
        </div>
      `;
    }

    // Default: bilingual side-by-side
    return `
      <div class="block-row is-bilingual" id="blk-${esc(blk.id)}">
        <div class="block-orig ${isHeading ? 'is-heading' : ''} ${isQuote ? 'block-quote' : ''}">${renderRichText(blk.orig)}</div>
        <div class="block-zh-wrap">
          ${zhContent}
          ${actionsHTML}
        </div>
      </div>
    `;
  }).join('');

  bindBlockEvents(box);
}

function bindBlockEvents(box) {
  box.querySelectorAll('[data-zoom-img]').forEach((img) => {
    img.addEventListener('click', () => {
      document.getElementById('lightbox-img').src = img.getAttribute('data-zoom-img');
      document.getElementById('img-lightbox').classList.remove('hidden');
    });
  });

  box.querySelectorAll('[data-toggle-orig]').forEach((btn) => {
    btn.addEventListener('click', () => {
      const id = btn.getAttribute('data-toggle-orig');
      if (state.openInlineOrigIds.has(id)) state.openInlineOrigIds.delete(id);
      else state.openInlineOrigIds.add(id);
      renderBlocks();
    });
  });

  box.querySelectorAll('[data-edit-block]').forEach((btn) => {
    btn.addEventListener('click', () => {
      state.editingBlockId = btn.getAttribute('data-edit-block');
      renderBlocks();
      const ta = document.getElementById(`editor-${state.editingBlockId}`);
      if (ta) {
        autoResizeEditor(ta);
        ta.focus();
        ta.setSelectionRange(ta.value.length, ta.value.length);
        ta.addEventListener('input', () => autoResizeEditor(ta));
        ta.addEventListener('keydown', (e) => {
          if ((e.ctrlKey || e.metaKey) && e.key === 'Enter') {
            saveBlockEdit(state.editingBlockId, ta.value);
          } else if (e.key === 'Escape') {
            state.editingBlockId = null;
            renderBlocks();
          }
        });
      }
    });
  });

  box.querySelectorAll('[data-cancel-edit]').forEach((btn) => {
    btn.addEventListener('click', () => {
      state.editingBlockId = null;
      renderBlocks();
    });
  });

  box.querySelectorAll('[data-save-edit]').forEach((btn) => {
    btn.addEventListener('click', () => {
      const id = btn.getAttribute('data-save-edit');
      const ta = document.getElementById(`editor-${id}`);
      if (ta) saveBlockEdit(id, ta.value);
    });
  });

  box.querySelectorAll('[data-retrans-block]').forEach((btn) => {
    btn.addEventListener('click', async () => {
      const id = btn.getAttribute('data-retrans-block');
      const origText = btn.textContent;
      btn.textContent = '译制中…';
      btn.disabled = true;
      try {
        const res = await api('/api/blocks/retranslate', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({
            bookId: state.activeBookId,
            chapterNum: state.activeChapterNum,
            blockId: id
          })
        });
        state.activeBook = res.book;
        const idx = state.books.findIndex((b) => b.id === res.book.id);
        if (idx >= 0) state.books[idx] = res.book;
        const blkIdx = state.activeChapter.blocks.findIndex((b) => b.id === id);
        if (blkIdx >= 0 && res.block) state.activeChapter.blocks[blkIdx] = res.block;
        renderBookHeader();
        renderChapterList();
        renderSidebar();
        renderBlocks();
        showToast('单段译制完成');
      } catch (err) {
        showToast(err.message);
        btn.textContent = origText;
        btn.disabled = false;
      }
    });
  });
}

async function saveBlockEdit(blockId, newZh) {
  try {
    const res = await api('/api/blocks/save', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        bookId: state.activeBookId,
        chapterNum: state.activeChapterNum,
        blockId,
        zh: newZh
      })
    });
    state.editingBlockId = null;
    state.activeBook = res.book;
    state.activeChapter = res.chapter;
    const idx = state.books.findIndex((b) => b.id === res.book.id);
    if (idx >= 0) state.books[idx] = res.book;
    renderBookHeader();
    renderChapterList();
    renderSidebar();
    renderBlocks();
    showToast('已保存人工校订');
  } catch (err) {
    showToast(err.message);
  }
}

/* ==================== Offline PDF.js Geometry & TOC Extractor ==================== */
async function handleFileSelected(file) {
  if (!file) return;
  const ext = file.name.split('.').pop().toLowerCase();
  if (ext !== 'pdf' && ext !== 'epub') {
    showToast('请选择 .pdf 或 .epub 格式的书籍文件');
    return;
  }

  const progBox = document.getElementById('upload-progress-box');
  const statusLbl = document.getElementById('upload-status-label');
  const pctLbl = document.getElementById('upload-pct-label');
  const bar = document.getElementById('upload-progress-bar');

  const setProg = (msg, pct) => {
    progBox.classList.remove('hidden');
    statusLbl.textContent = msg;
    pctLbl.textContent = `${Math.round(pct)}%`;
    bar.style.width = `${Math.min(100, Math.max(0, pct))}%`;
  };

  try {
    setProg(`正在导入《${file.name}》…`, 8);
    const fd = new FormData();
    fd.append('file', file);
    fd.append('extractMode', state.extractMode);
    fd.append('spreadSplit', document.getElementById('chk-spread-split').checked ? 'true' : 'false');

    const up = await api('/api/books/upload', { method: 'POST', body: fd });
    const book = up.book;

    if (up.needsLocalPdfParse) {
      await parsePdfInWebView(book, setProg);
    }

    progBox.classList.add('hidden');
    const boot = await api('/api/bootstrap');
    state.books = boot.books || [];
    await selectBook(book.id);
    startLivePolling();
    showToast('书籍导入完成');
  } catch (err) {
    progBox.classList.add('hidden');
    showToast(err.message);
  }
}

async function parsePdfInWebView(book, setProg) {
  setProg('正在加载 PDF 几何引擎与书签目录…', 14);
  const pdfjsLib = await getPdfJs();
  const url = `/api/books/source?id=${encodeURIComponent(book.id)}`;
  const loadingTask = pdfjsLib.getDocument({ url });
  const pdf = await loadingTask.promise;
  const numPages = pdf.numPages;

  // 1. Render Page 1 Cover Thumbnail
  let coverDataUrl = '';
  try {
    const p1 = await pdf.getPage(1);
    const vp1 = p1.getViewport({ scale: 1 });
    const scale = Math.min(1.5, 560 / Math.max(1, vp1.height));
    const vp = p1.getViewport({ scale });
    const canvas = document.createElement('canvas');
    canvas.width = Math.round(vp.width);
    canvas.height = Math.round(vp.height);
    const ctx = canvas.getContext('2d');
    await p1.render({ canvasContext: ctx, viewport: vp }).promise;
    coverDataUrl = canvas.toDataURL('image/jpeg', 0.82);
  } catch {
    // ignore cover render failure
  }

  // 2. Metadata & Outline Bookmarks
  let metaTitle = '';
  let metaAuthor = '';
  try {
    const meta = await pdf.getMetadata();
    metaTitle = meta?.info?.Title || '';
    metaAuthor = meta?.info?.Author || '';
  } catch {
    // ignore
  }

  const tocEntries = [];
  try {
    const outline = await pdf.getOutline();
    if (Array.isArray(outline) && outline.length > 0) {
      for (const item of outline) {
        const title = (item.title || '').replace(/\s+/g, ' ').trim();
        if (!title) continue;
        let dest = item.dest;
        if (typeof dest === 'string') {
          dest = await pdf.getDestination(dest);
        }
        if (Array.isArray(dest) && dest[0]) {
          const pIdx = await pdf.getPageIndex(dest[0]);
          tocEntries.push({ title, pdfPage: pIdx + 1 });
        }
      }
    }
  } catch {
    // ignore outline error
  }

  // 3. Auto-detect 2-page spread PDFs (even if user didn't check spreadSplit)
  let autoSpread = Boolean(book.spreadSplit);
  if (!autoSpread && numPages >= 4) {
    let wideCount = 0;
    const samplePages = [2, 3, Math.min(numPages, 6), Math.min(numPages, 12)];
    for (const sp of samplePages) {
      if (sp < 1 || sp > numPages) continue;
      const pg = await pdf.getPage(sp);
      const vp = pg.getViewport({ scale: 1 });
      if (vp.width > vp.height * 1.18) wideCount++;
    }
    if (wideCount >= Math.ceil(samplePages.length * 0.6)) {
      autoSpread = true;
    }
  }

  // Extract Geometric Text Layer Page by Page
  const logicalPages = [];
  let totalChars = 0;

  for (let pno = 1; pno <= numPages; pno++) {
    if (pno === 1 || pno % 5 === 0 || pno === numPages) {
      setProg(`正在离线提取版面文本 (${pno} / ${numPages} 页)…`, 16 + (pno / numPages) * 76);
    }
    const page = await pdf.getPage(pno);
    const vp = page.getViewport({ scale: 1 });
    const tc = await page.getTextContent();
    const items = tc.items || [];

    const isSpread = autoSpread && vp.width > vp.height * 1.12;
    if (isSpread) {
      const midX = vp.width / 2;
      const leftItems = items.filter((it) => it.transform && it.transform[4] < midX);
      const rightItems = items.filter((it) => it.transform && it.transform[4] >= midX);
      const leftRes = reconstructPageStructured(leftItems, vp.height, midX);
      const rightRes = reconstructPageStructured(rightItems, vp.height, midX);
      totalChars += leftRes.markdown.length + rightRes.markdown.length;
      logicalPages.push({ pdfPage: pno, text: leftRes.markdown, rawLines: leftRes.rawLines, topHead: leftRes.topHead });
      logicalPages.push({ pdfPage: pno, text: rightRes.markdown, rawLines: rightRes.rawLines, topHead: rightRes.topHead });
    } else {
      const res = reconstructPageStructured(items, vp.height, vp.width);
      totalChars += res.markdown.length;
      logicalPages.push({ pdfPage: pno, text: res.markdown, rawLines: res.rawLines, topHead: res.topHead });
    }
  }

  // Detect pure image scan (< 22 chars per PDF page on average)
  if (totalChars < Math.min(200, numPages * 22)) {
    setProg('检测到纯图片扫描版 PDF…', 96);
    await api('/api/books/finalize-parse', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        bookId: book.id,
        pageCount: numPages,
        coverDataUrl,
        emptyScan: true,
        chapters: []
      })
    });
    return;
  }

  // 4. Split into Chapters (Outline TOC -> Smart Chapter Headings -> Clean 18-page Sections)
  setProg('正在智能切分章节与合并跨页断句…', 95);
  const chapters = buildChaptersFromPages(logicalPages, tocEntries, numPages);

  await api('/api/books/finalize-parse', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      bookId: book.id,
      titleOrig: metaTitle,
      author: metaAuthor,
      pageCount: numPages,
      coverDataUrl,
      emptyScan: false,
      chapters
    })
  });
}

function reconstructPageStructured(items, pageHeight, pageWidth) {
  const spans = [];
  for (const it of items) {
    if (!it.str || !it.str.trim()) continue;
    const x = it.transform[4];
    const y = it.transform[5];
    const fontSize = Math.max(6, Math.hypot(it.transform[0], it.transform[1]) || it.height || 10);
    spans.push({ str: it.str, x, y, w: it.width || 0, fontSize });
  }
  if (spans.length === 0) return { markdown: '', rawLines: [], topHead: '' };

  spans.sort((a, b) => (Math.abs(b.y - a.y) > 3.5 ? b.y - a.y : a.x - b.x));

  const lines = [];
  for (const sp of spans) {
    const last = lines[lines.length - 1];
    if (last && Math.abs(sp.y - last.y) <= Math.max(3.8, last.fontSize * 0.45)) {
      const gap = sp.x - last.endX;
      const needSpace = gap > last.fontSize * 0.18 && !last.text.endsWith(' ') && !sp.str.startsWith(' ') &&
        !/[\u3000-\u9fff]$/.test(last.text);
      last.text += (needSpace ? ' ' : '') + sp.str;
      last.endX = Math.max(last.endX, sp.x + sp.w);
      last.fontSize = Math.max(last.fontSize, sp.fontSize);
    } else {
      lines.push({
        text: sp.str.trim(),
        x: sp.x,
        endX: sp.x + sp.w,
        y: sp.y,
        fontSize: sp.fontSize
      });
    }
  }

  const rawLines = lines.map((l) => l.text.replace(/\u00ad/g, '').trim()).filter(Boolean);

  // Strip top running header & bottom bare page number
  if (lines.length > 2) {
    const top = lines[0];
    if (top.y > pageHeight * 0.89 && top.text.length < 75 && !/[.?!。？！]$/.test(top.text)) {
      if (/^\d+\s*[:·•\-|]/.test(top.text) || /[:·•\-|]\s*\d+$/.test(top.text) || /^\d{1,4}$/.test(top.text)) {
        lines.shift();
      }
    }
    const bot = lines[lines.length - 1];
    if (bot && bot.y < pageHeight * 0.10 && /^[-–—\s]*(?:\d{1,4}|[ivxlcdm]{1,7})[-–—\s]*$/i.test(bot.text)) {
      lines.pop();
    }
  }
  if (lines.length === 0) return { markdown: '', rawLines, topHead: '' };

  const sizes = lines.map((l) => l.fontSize).sort((a, b) => a - b);
  const bodySize = sizes[Math.floor(sizes.length / 2)] || 10;
  const xs = lines.map((l) => l.x).sort((a, b) => a - b);
  const leftMargin = xs[Math.floor(xs.length * 0.15)] || 0;

  let topHead = '';
  if (lines[0] && lines[0].fontSize >= bodySize * 1.24 && lines[0].text.length < 100 && lines[0].y > pageHeight * 0.65) {
    topHead = lines[0].text.replace(/\u00ad/g, '').trim();
  }

  const paragraphs = [];
  let cur = '';
  let prevLine = null;

  const flush = () => {
    if (cur.trim()) paragraphs.push(cur.trim());
    cur = '';
  };

  for (const ln of lines) {
    const txt = ln.text.replace(/\u00ad/g, '').trim();
    if (!txt) continue;

    if (ln.fontSize >= bodySize * 1.26 && txt.length < 110) {
      flush();
      paragraphs.push(`## ${txt}`);
      prevLine = null;
      continue;
    }

    if (!cur) {
      cur = txt;
      prevLine = ln;
      continue;
    }

    const dy = prevLine ? (prevLine.y - ln.y) : bodySize * 1.3;
    const isParaGap = dy > bodySize * 1.78;
    const isIndented = (ln.x - leftMargin) > bodySize * 1.15 && prevLine &&
      (prevLine.endX < pageWidth * 0.72 || /[.?!。？！"”’\]]$/.test(cur));

    if (isParaGap || isIndented) {
      flush();
      cur = txt;
    } else if (cur.endsWith('-') && /^[a-z]/.test(txt)) {
      cur = cur.slice(0, -1) + txt;
    } else if (/[\u3040-\u9fff]$/.test(cur) && /^[\u3040-\u9fff]/.test(txt)) {
      cur += txt;
    } else {
      cur += ' ' + txt;
    }
    prevLine = ln;
  }
  flush();

  return { markdown: paragraphs.join('\n\n'), rawLines, topHead };
}

function normLoose(s = '') {
  return String(s).toLowerCase().replace(/[^a-z0-9\u3040-\u9fff]+/g, '');
}

function joinPageMarkdowns(pages) {
  const parts = [];
  for (const p of pages) {
    const t = (p.text || '').trim();
    if (!t) continue;
    if (parts.length > 0) {
      const prev = parts[parts.length - 1];
      if (prev.endsWith('-') && /^[a-z]/.test(t)) {
        parts[parts.length - 1] = prev.slice(0, -1) + t;
        continue;
      }
      if (!/[.?!。？！"”’\])…:;]$/.test(prev) && !t.startsWith('#') && /^[a-z]/.test(t)) {
        parts[parts.length - 1] = prev + ' ' + t;
        continue;
      }
    }
    parts.push(t);
  }
  return parts.join('\n\n');
}

function isJunkOutline(entries, numPages) {
  if (!entries || entries.length < 2) return true;
  // Detect scanner/Acrobat filename-concatenated outlines like RRuizPoeticsofCinema2a, cover, back
  let filenameLike = 0;
  for (const e of entries) {
    const t = e.title.trim();
    if (/^[A-Za-z0-9_-]{14,}$/.test(t) || /(cover|back|part\s*\d+|scan)/i.test(t) && !/\s/.test(t)) {
      filenameLike++;
    }
  }
  if (filenameLike >= Math.ceil(entries.length * 0.4)) return true;
  if (numPages > 35 && entries.length <= 3) return true;
  return false;
}

function detectPrintedContents(logicalPages) {
  const maxScan = Math.min(logicalPages.length, 18);
  let tocIdx = -1;
  for (let i = 0; i < maxScan; i++) {
    const lines = logicalPages[i].rawLines || [];
    if (lines.some((ln) => /^(?:table\s+of\s+)?contents$|^目次$|^目\s*录$/i.test(ln.trim()))) {
      tocIdx = i;
      break;
    }
  }
  if (tocIdx < 0) return null;

  // Gather candidate lines from tocIdx (and tocIdx+1 if TOC spills onto next page)
  const candLines = [...(logicalPages[tocIdx].rawLines || [])];
  if (tocIdx + 1 < maxScan) {
    const nextLines = logicalPages[tocIdx + 1].rawLines || [];
    const numEnding = nextLines.filter((l) => /\d{1,4}\s*$/.test(l)).length;
    if (numEnding >= 3) candLines.push(...nextLines);
  }

  const parsed = [];
  let bufTitle = '';
  for (const raw of candLines) {
    const line = raw.trim();
    if (!line || /^(?:table\s+of\s+)?contents$|^目次$|^目\s*录$/i.test(line)) continue;
    // Standalone page number line following a title line
    if (/^\d{1,4}$/.test(line) && bufTitle) {
      parsed.push({ title: bufTitle.replace(/[~·….\-–—\s]+$/, '').trim(), printedPage: parseInt(line, 10) });
      bufTitle = '';
      continue;
    }
    const m = line.match(/^(.+?)\s*[~·….\-–—\s]{1,}\s*(\d{1,4})$/);
    if (m) {
      const titlePart = (bufTitle ? `${bufTitle} ${m[1]}` : m[1]).replace(/[~·….\-–—\s]+$/, '').trim();
      const pg = parseInt(m[2], 10);
      if (titlePart.length >= 2 && pg >= 1 && pg <= logicalPages.length + 30) {
        parsed.push({ title: titlePart, printedPage: pg });
      }
      bufTitle = '';
    } else if (line.length < 75 && !/^\d+$/.test(line)) {
      bufTitle = bufTitle ? `${bufTitle} ${line}` : line;
    } else {
      bufTitle = '';
    }
  }

  // Require at least 3 monotonically increasing printed page numbers
  const mono = [];
  for (const item of parsed) {
    if (mono.length === 0 || item.printedPage >= mono[mono.length - 1].printedPage) {
      mono.push(item);
    }
  }
  if (mono.length < 3) return null;

  // Calibrate offset: logicalIndex ≈ printedPage + offset by matching chapter titles in page tops
  const offsetVotes = new Map();
  for (const item of mono.slice(0, 6)) {
    const cleanNeedle = normLoose(item.title.replace(/^\d+[\.\s]+/, ''));
    if (cleanNeedle.length < 4) continue;
    for (let li = tocIdx + 1; li < logicalPages.length; li++) {
      const headChunk = normLoose((logicalPages[li].rawLines || []).slice(0, 5).join(' '));
      if (headChunk.includes(cleanNeedle.slice(0, Math.min(18, cleanNeedle.length)))) {
        const off = li - item.printedPage;
        if (off >= -10 && off <= 30) {
          offsetVotes.set(off, (offsetVotes.get(off) || 0) + 1);
        }
      }
    }
  }

  let bestOffset = null;
  let bestVotes = 0;
  for (const [off, cnt] of offsetVotes.entries()) {
    if (cnt > bestVotes) {
      bestVotes = cnt;
      bestOffset = off;
    }
  }
  if (bestOffset === null) {
    // Fallback: assume first chapter starts right after TOC page
    bestOffset = (tocIdx + 1) - mono[0].printedPage;
  }

  const slices = [];
  for (let i = 0; i < mono.length; i++) {
    const startIdx = Math.max(tocIdx + 1, mono[i].printedPage + bestOffset);
    const endIdx = i + 1 < mono.length
      ? Math.min(logicalPages.length - 1, mono[i + 1].printedPage + bestOffset - 1)
      : logicalPages.length - 1;
    if (startIdx >= logicalPages.length || startIdx > endIdx) continue;
    // Skip empty trailing Index if beyond actual PDF length
    const slice = logicalPages.slice(startIdx, endIdx + 1);
    const md = joinPageMarkdowns(slice);
    if (md.trim().length > 30) {
      slices.push({
        titleOrig: mono[i].title,
        startPage: slice[0].pdfPage,
        endPage: slice[slice.length - 1].pdfPage,
        markdown: md
      });
    }
  }
  return slices.length >= 2 ? slices : null;
}

function buildChaptersFromPages(logicalPages, tocEntries, numPages) {
  // Tier 1: Quality-Filtered PDF Outline Bookmarks
  const cleanToc = (tocEntries || [])
    .filter((e) => e.pdfPage >= 1 && e.pdfPage <= numPages)
    .filter((e) => !/^(?:cover|contents|table of contents|illustrations|index|title page)$/i.test(e.title.trim()))
    .sort((a, b) => a.pdfPage - b.pdfPage)
    .filter((e, i, arr) => i === 0 || e.pdfPage !== arr[i - 1].pdfPage);

  if (!isJunkOutline(cleanToc, numPages)) {
    const out = [];
    for (let i = 0; i < cleanToc.length; i++) {
      const start = cleanToc[i].pdfPage;
      const end = i + 1 < cleanToc.length ? cleanToc[i + 1].pdfPage - 1 : numPages;
      const slice = logicalPages.filter((p) => p.pdfPage >= start && p.pdfPage <= Math.max(start, end));
      const md = joinPageMarkdowns(slice);
      if (md.trim().length > 30) {
        out.push({ titleOrig: cleanToc[i].title, startPage: start, endPage: Math.max(start, end), markdown: md });
      }
    }
    if (out.length >= 2) return out;
  }

  // Tier 2: Printed Table of Contents Page Parser (nails books with junk or missing PDF bookmarks!)
  const printedChaps = detectPrintedContents(logicalPages);
  if (printedChaps && printedChaps.length >= 2) {
    return printedChaps;
  }

  // Tier 3: Multi-Signal Chapter Opener Detection (top large-font title or chapter keyword)
  const chapRe = /^(?:#{1,3}\s*)?(?:chapter\s+[0-9ivxlc]+|part\s+[0-9ivxlc]+|section\s+[0-9ivxlc]+|\d{1,2}\.\s+[A-Z]|introduction|preface|foreword|prologue|epilogue|conclusion|afterword|notes|第[一二三四五六七八九十百0-9]+[章节讲篇部]|序[章言]?|导[论言]|终章|后记)\b/i;
  const detected = [];
  let cur = { titleOrig: '正文导引', startPage: 1, pages: [] };

  for (const lp of logicalPages) {
    const firstLine = (lp.text || '').split('\n')[0].trim();
    const cleanFirst = firstLine.replace(/^#+\s*/, '').trim();
    const isStrongOpener = (chapRe.test(firstLine) && cleanFirst.length < 90) ||
      (lp.topHead && lp.topHead.length >= 4 && lp.topHead.length < 75 && cur.pages.length >= 4);

    if (isStrongOpener && cur.pages.length >= 2) {
      cur.endPage = lp.pdfPage - 1;
      detected.push(cur);
      cur = { titleOrig: lp.topHead || cleanFirst, startPage: lp.pdfPage, pages: [lp] };
    } else {
      if (cur.pages.length === 0 && (lp.topHead || firstLine.startsWith('## '))) {
        cur.titleOrig = lp.topHead || cleanFirst;
      }
      cur.pages.push(lp);
    }
  }
  if (cur.pages.length > 0) {
    cur.endPage = numPages;
    detected.push(cur);
  }

  if (detected.length >= 2 && detected.length <= Math.max(40, Math.floor(logicalPages.length / 2))) {
    return detected.map((d) => ({
      titleOrig: d.titleOrig,
      startPage: d.startPage,
      endPage: d.endPage,
      markdown: joinPageMarkdowns(d.pages)
    })).filter((c) => c.markdown.trim().length > 30);
  }

  // Tier 4: Balanced ~18-page reading sections
  const nonEmpty = logicalPages.filter((p) => p.text && p.text.trim());
  if (nonEmpty.length <= 24) {
    return [{
      titleOrig: '正文全文',
      startPage: 1,
      endPage: numPages,
      markdown: joinPageMarkdowns(nonEmpty)
    }];
  }

  const out = [];
  const step = 18;
  for (let i = 0; i < nonEmpty.length; i += step) {
    const chunk = nonEmpty.slice(i, i + step);
    const s = chunk[0].pdfPage;
    const e = chunk[chunk.length - 1].pdfPage;
    out.push({
      titleOrig: `第 ${out.length + 1} 节 (P.${s}–${e})`,
      startPage: s,
      endPage: e,
      markdown: joinPageMarkdowns(chunk)
    });
  }
  return out;
}

/* ==================== Live Job & OCR Polling ==================== */
function formatElapsed(startedAt) {
  if (!startedAt) return '00:00';
  const ms = Math.max(0, Date.now() - new Date(startedAt).getTime());
  const sec = Math.floor(ms / 1000);
  const m = Math.floor(sec / 60);
  const s = sec % 60;
  return `${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`;
}

function syncJobPill() {
  const pill = document.getElementById('live-job-pill');
  const txt = document.getElementById('live-job-text');
  const elapsedEl = document.getElementById('live-job-elapsed');
  const bar = document.getElementById('live-job-bar');
  const js = state.jobStatus;
  if (js && js.running) {
    pill.classList.remove('hidden');
    const draftCount = js.liveDrafts ? Object.keys(js.liveDrafts).length : 0;
    const pct = js.totalJobs > 0 ? Math.min(100, Math.round((js.doneJobs / js.totalJobs) * 100)) : 0;
    let msg = js.message || '正在译制…';
    if (js.totalJobs > 0) {
      const chTag = js.chapterNum > 0 ? `第${js.chapterNum}章` : '全书';
      const streamTag = draftCount > 0
        ? `流式输出 ${draftCount} 段`
        : (js.activeBatches > 0 ? `${js.activeBatches} 批并发中` : '准备中');
      msg = `${chTag} · ${streamTag} · 已完 ${js.doneJobs}/${js.totalJobs} 段 (${pct}%)`;
    }
    txt.textContent = msg;
    if (elapsedEl) elapsedEl.textContent = formatElapsed(js.startedAt);
    if (bar) bar.style.width = `${Math.max(pct, draftCount > 0 ? 2 : 0)}%`;
  } else {
    pill.classList.add('hidden');
  }
}

let pollBusy = false;
function startLivePolling() {
  if (state.pollTimer) return;
  state.pollTimer = setInterval(async () => {
    if (state.jobStatus?.running) {
      const elapsedEl = document.getElementById('live-job-elapsed');
      if (elapsedEl) elapsedEl.textContent = formatElapsed(state.jobStatus.startedAt);
    }
    const needPoll = state.jobStatus?.running ||
      (state.activeBook && state.activeBook.parseStatus && state.activeBook.parseStatus !== 'ready' && state.activeBook.parseStatus !== 'error');
    if (!needPoll || pollBusy) return;
    pollBusy = true;

    try {
      const q = state.activeBookId ? `?bookId=${encodeURIComponent(state.activeBookId)}` : '';
      const res = await api(`/api/translate/status${q}`);
      const wasRunning = state.jobStatus?.running;
      state.jobStatus = res.jobStatus || { running: false };
      syncJobPill();

      if (res.book) {
        const prevParse = state.activeBook?.parseStatus;
        const prevTranslated = state.activeBook?.translatedCount;
        const idx = state.books.findIndex((b) => b.id === res.book.id);
        if (idx >= 0) state.books[idx] = res.book;

        if (state.activeBookId === res.book.id) {
          state.activeBook = res.book;
          renderBookHeader();
          renderChapterList();
          renderSidebar();

          if (prevParse !== 'ready' && res.book.parseStatus === 'ready' && res.book.chapters?.length > 0) {
            await loadChapter(res.book.chapters[0].number);
            showToast('云端版面识别与分章已完成');
          } else if (prevTranslated !== res.book.translatedCount && !state.editingBlockId) {
            await loadChapter(state.activeChapterNum, true);
          } else {
            patchLiveBlocks();
          }
        }
      } else {
        patchLiveBlocks();
      }

      if (wasRunning && !state.jobStatus.running) {
        if (state.activeBookId && !state.editingBlockId) {
          await loadChapter(state.activeChapterNum, true);
        }
        showToast(state.jobStatus.message || '翻译任务已结束');
      }
    } catch {
      // ignore transient poll error
    } finally {
      pollBusy = false;
    }
  }, 600);
}

/* ==================== Event Bindings & Bootstrap ==================== */
async function init() {
  const boot = await api('/api/bootstrap');
  state.settings = boot.settings;
  state.storage = boot.storage || null;
  state.presets = boot.presets || [];
  state.clis = boot.clis || [];
  state.books = boot.books || [];
  state.jobStatus = boot.jobStatus || { running: false };

  applyTheme(state.settings.theme);
  updateApiIndicator();
  renderSidebar();
  syncJobPill();
  startLivePolling();

  if (state.books.length > 0) {
    await selectBook(state.books[0].id);
  } else {
    showImportStage();
  }
  postHostDiag({ type: 'ui_ready', width: window.innerWidth, height: window.innerHeight, books: state.books.length });

  // Paper tone toggle (Crisp Archival White vs. Darkroom Ink Paper)
  const applyPaperTone = (tone) => {
    const next = tone === 'dark' ? 'dark' : 'light';
    document.documentElement.setAttribute('data-paper', next);
    const btn = document.getElementById('btn-paper-tone');
    if (btn) btn.textContent = next === 'dark' ? '纸面: 暗墨' : '纸面: 暖白';
    try { localStorage.setItem('bookpress_paper_tone', next); } catch {}
  };
  let savedPaper = 'light';
  try { savedPaper = localStorage.getItem('bookpress_paper_tone') || 'light'; } catch {}
  applyPaperTone(savedPaper);
  document.getElementById('btn-paper-tone')?.addEventListener('click', () => {
    const cur = document.documentElement.getAttribute('data-paper') || 'light';
    applyPaperTone(cur === 'dark' ? 'light' : 'dark');
  });

  // Chapter rail collapse/expand
  document.getElementById('btn-toggle-rail')?.addEventListener('click', () => {
    document.getElementById('chapter-rail')?.classList.toggle('is-collapsed');
  });

  // One-click TOC re-parse for existing book
  document.getElementById('btn-reparse-toc')?.addEventListener('click', async () => {
    if (!state.activeBook) return;
    if (state.activeBook.translatedCount > 0) {
      const ok = window.confirm('重新识别目录将按新版解析器重建章节（已译段落会按原文自动保留）。确定继续吗？');
      if (!ok) return;
    }
    const btn = document.getElementById('btn-reparse-toc');
    btn.disabled = true;
    btn.textContent = '识别中…';
    try {
      const res = await api('/api/books/reparse', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ bookId: state.activeBook.id })
      });
      if (res.needsLocalPdfParse) {
        showToast('正在用新版目录引擎重新解析 PDF…');
        await parsePdfInWebView(res.book, () => {});
      }
      await selectBook(state.activeBook.id);
      showToast(`目录识别完成：共 ${state.activeBook?.chapters?.length || 0} 章`);
    } catch (err) {
      showToast(err.message);
    } finally {
      btn.disabled = false;
      btn.textContent = '↻ 重识';
    }
  });

  // Topbar actions
  document.getElementById('btn-brand-import').addEventListener('click', showImportStage);
  document.getElementById('btn-new-book').addEventListener('click', showImportStage);
  document.getElementById('btn-open-exports').addEventListener('click', async () => {
    await api('/api/open-exports', { method: 'POST' });
  });

  document.getElementById('btn-theme-toggle').addEventListener('click', async () => {
    const next = state.settings.theme === 'dark' ? 'light' : 'dark';
    applyTheme(next);
    const res = await api('/api/settings', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(state.settings)
    });
    state.settings = res.settings;
  });

  document.getElementById('btn-open-general-settings')?.addEventListener('click', () => {
    populateSettingsDrawer();
    switchSettingsTab('general');
    openDrawer('settings-drawer');
  });

  document.getElementById('btn-open-settings').addEventListener('click', () => {
    populateSettingsDrawer();
    switchSettingsTab('engine');
    openDrawer('settings-drawer');
  });

  document.querySelectorAll('#settings-tab-bar .drawer-tab').forEach((btn) => {
    btn.addEventListener('click', () => switchSettingsTab(btn.getAttribute('data-stab')));
  });

  document.getElementById('btn-pick-exports')?.addEventListener('click', async () => {
    try {
      const pick = await api('/api/storage/pick-dir', { method: 'POST' });
      if (pick.cancelled || !pick.path) return;
      const inp = document.getElementById('set-exports-dir');
      if (inp) inp.value = pick.path;
    } catch (err) {
      showToast(err.message);
    }
  });

  document.querySelectorAll('#engine-mode-seg .seg-btn').forEach((btn) => {
    btn.addEventListener('click', () => {
      const m = btn.getAttribute('data-emode');
      if (state.settings) state.settings.engineMode = m;
      syncSettingsEngineMode(m);
    });
  });

  document.getElementById('set-style').addEventListener('change', (e) => {
    document.getElementById('custom-prompt-wrap').classList.toggle('hidden', e.target.value !== 'custom');
  });

  document.getElementById('btn-test-api').addEventListener('click', async () => {
    const lbl = document.getElementById('test-api-result');
    lbl.textContent = '正在测试…';
    try {
      const form = collectSettingsForm();
      const res = await api('/api/settings/test', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(form)
      });
      lbl.textContent = `✓ 连通 (${res.latencyMs}ms): ${res.reply}`;
    } catch (err) {
      lbl.textContent = `✕ ${err.message}`;
    }
  });

  document.getElementById('btn-save-settings').addEventListener('click', async () => {
    try {
      const form = collectSettingsForm();
      const res = await api('/api/settings', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(form)
      });
      state.settings = res.settings;
      updateApiIndicator();
      closeAllDrawers();
      showToast('翻译设置已保存');
    } catch (err) {
      showToast(err.message);
    }
  });

  // Storage & Portable Mode controls
  const runStorageMigrate = async (payload, btn) => {
    const origLabel = btn.textContent;
    btn.disabled = true;
    btn.textContent = '迁移中…';
    try {
      const res = await api('/api/storage/migrate', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload)
      });
      state.storage = res.storage;
      state.books = res.books || [];
      if (res.settings) state.settings = res.settings;
      renderStorageInfo();
      renderSidebar();
      showToast(`数据已迁移至 ${res.storage.dataDir}`);
    } catch (err) {
      showToast(err.message);
    } finally {
      btn.disabled = false;
      btn.textContent = origLabel;
    }
  };

  document.getElementById('btn-storage-portable')?.addEventListener('click', async (e) => {
    const pDir = state.storage?.portableDir || '程序同级 PandBooks-Data';
    if (!window.confirm(`确定将全部书库与配置迁移至便携目录？\n${pDir}\n\n迁移后拷走程序与该文件夹即可整套带走，不占 C 盘。`)) return;
    await runStorageMigrate({ portable: true }, e.currentTarget);
  });

  document.getElementById('btn-storage-pick')?.addEventListener('click', async (e) => {
    const btn = e.currentTarget;
    try {
      const pick = await api('/api/storage/pick-dir', { method: 'POST' });
      if (pick.cancelled || !pick.path) return;
      if (!window.confirm(`确定将全部书库与配置迁移至：\n${pick.path} ？`)) return;
      await runStorageMigrate({ targetDir: pick.path, portable: false }, btn);
    } catch (err) {
      showToast(err.message);
    }
  });

  document.getElementById('btn-storage-open')?.addEventListener('click', async () => {
    await api('/api/storage/open-dir', { method: 'POST' });
  });

  document.getElementById('btn-paddle-quota')?.addEventListener('click', async () => {
    try {
      await api('/api/open-url', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ url: 'https://aistudio.baidu.com/paddleocr/task' })
      });
    } catch (err) {
      showToast(err.message);
    }
  });

  // Extract mode switch
  document.querySelectorAll('#extract-mode-seg .seg-btn').forEach((btn) => {
    btn.addEventListener('click', () => {
      state.extractMode = btn.getAttribute('data-mode');
      document.querySelectorAll('#extract-mode-seg .seg-btn').forEach((b) => b.classList.toggle('is-active', b === btn));
    });
  });

  // File input & global drag-and-drop
  const fileInput = document.getElementById('file-input');
  fileInput.addEventListener('change', (e) => {
    const f = e.target.files?.[0];
    e.target.value = '';
    if (f) handleFileSelected(f);
  });

  let dragDepth = 0;
  const overlay = document.getElementById('global-drop-overlay');
  window.addEventListener('dragenter', (e) => {
    if (e.dataTransfer?.types?.includes('Files')) {
      e.preventDefault();
      dragDepth++;
      overlay.classList.remove('hidden');
    }
  });
  window.addEventListener('dragover', (e) => {
    if (e.dataTransfer?.types?.includes('Files')) e.preventDefault();
  });
  window.addEventListener('dragleave', () => {
    dragDepth = Math.max(0, dragDepth - 1);
    if (dragDepth === 0) overlay.classList.add('hidden');
  });
  window.addEventListener('drop', (e) => {
    e.preventDefault();
    dragDepth = 0;
    overlay.classList.add('hidden');
    const f = e.dataTransfer?.files?.[0];
    if (f) handleFileSelected(f);
  });

  // Book actions
  document.getElementById('inp-book-title-zh').addEventListener('change', async (e) => {
    if (!state.activeBook) return;
    const res = await api('/api/books/update-meta', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        bookId: state.activeBook.id,
        titleZh: e.target.value,
        titleOrig: state.activeBook.titleOrig,
        author: state.activeBook.author,
        sourceLang: state.activeBook.sourceLang
      })
    });
    state.activeBook = res.book;
    const idx = state.books.findIndex((b) => b.id === res.book.id);
    if (idx >= 0) state.books[idx] = res.book;
    renderSidebar();
    showToast('书名已更新');
  });

  document.getElementById('inp-chap-title-zh').addEventListener('change', async (e) => {
    if (!state.activeBook || !state.activeChapter) return;
    const res = await api('/api/blocks/save', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        bookId: state.activeBook.id,
        chapterNum: state.activeChapterNum,
        blockId: '',
        titleZh: e.target.value
      })
    });
    state.activeBook = res.book;
    state.activeChapter = res.chapter;
    renderChapterList();
    showToast('章节标题已更新');
  });

  document.getElementById('btn-translate-book').addEventListener('click', async () => {
    if (!state.activeBook) return;
    const isRunning = state.jobStatus?.running && state.jobStatus?.bookId === state.activeBook.id;
    if (isRunning) {
      const res = await api('/api/translate/stop', { method: 'POST' });
      state.jobStatus = res.jobStatus;
      renderBookHeader();
      syncJobPill();
      return;
    }
    const force = state.activeBook.totalBlocks > 0 && state.activeBook.translatedCount >= state.activeBook.totalBlocks;
    try {
      const res = await api('/api/translate/start', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ bookId: state.activeBook.id, chapterNum: 0, force })
      });
      state.jobStatus = res.jobStatus;
      renderBookHeader();
      syncJobPill();
    } catch (err) {
      showToast(err.message);
      if (err.message.includes('设置') || err.message.includes('API Key')) {
        populateSettingsDrawer();
        openDrawer('settings-drawer');
      }
    }
  });

  document.getElementById('btn-pill-stop').addEventListener('click', async () => {
    const res = await api('/api/translate/stop', { method: 'POST' });
    state.jobStatus = res.jobStatus;
    renderBookHeader();
    syncJobPill();
  });

  document.getElementById('btn-translate-chapter').addEventListener('click', async () => {
    if (!state.activeBook || !state.activeChapter) return;
    const csum = state.activeBook.chapters.find((c) => c.number === state.activeChapterNum);
    const force = Boolean(csum && csum.totalBlocks > 0 && csum.translatedCount >= csum.totalBlocks);
    try {
      const res = await api('/api/translate/start', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ bookId: state.activeBook.id, chapterNum: state.activeChapterNum, force })
      });
      state.jobStatus = res.jobStatus;
      renderBookHeader();
      syncJobPill();
      showToast(`已启动第 ${state.activeChapterNum} 章翻译`);
    } catch (err) {
      showToast(err.message);
      if (err.message.includes('设置') || err.message.includes('API Key')) {
        populateSettingsDrawer();
        openDrawer('settings-drawer');
      }
    }
  });

  document.getElementById('btn-switch-ocr').addEventListener('click', async () => {
    if (!state.activeBook) return;
    try {
      const res = await api('/api/books/start-ocr', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ bookId: state.activeBook.id })
      });
      state.activeBook = res.book;
      renderBookHeader();
      renderSidebar();
      showToast('已启动 PaddleOCR-VL 云端版面识别');
    } catch (err) {
      showToast(err.message);
      populateSettingsDrawer();
      openDrawer('settings-drawer');
    }
  });

  // Reader mode switcher
  document.querySelectorAll('#reader-mode-seg .seg-btn').forEach((btn) => {
    btn.addEventListener('click', () => {
      state.readerMode = btn.getAttribute('data-rmode');
      document.querySelectorAll('#reader-mode-seg .seg-btn').forEach((b) => b.classList.toggle('is-active', b === btn));
      renderBlocks();
    });
  });

  // Glossary drawer
  const refreshGlossaryDrawerContent = () => {
    if (!state.activeBook) return;
    const list = state.activeBook.glossary || [];
    const lines = list.map((g) =>
      g.note ? `${g.source} → ${g.target}  # ${g.note}` : `${g.source} → ${g.target}`
    );
    document.getElementById('glossary-textarea').value = lines.join('\n');
    const cntEl = document.getElementById('glossary-drawer-count');
    if (cntEl) cntEl.textContent = `共 ${list.length} 条`;
  };

  document.getElementById('btn-open-glossary').addEventListener('click', () => {
    if (!state.activeBook) return;
    refreshGlossaryDrawerContent();
    openDrawer('glossary-drawer');
  });

  document.getElementById('btn-extract-glossary')?.addEventListener('click', async () => {
    if (!state.activeBook) return;
    const btn = document.getElementById('btn-extract-glossary');
    const origLabel = btn.textContent;
    btn.disabled = true;
    btn.textContent = '✨ 正在扫描全书提取…';
    try {
      const res = await api('/api/glossary/extract', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ bookId: state.activeBook.id })
      });
      if (res.book) {
        state.activeBook = res.book;
        const idx = state.books.findIndex((b) => b.id === res.book.id);
        if (idx >= 0) state.books[idx] = res.book;
      } else {
        state.activeBook.glossary = res.glossary || [];
      }
      renderBookHeader();
      refreshGlossaryDrawerContent();
      showToast(res.added > 0 ? `新提取 ${res.added} 条术语（共 ${res.glossary.length} 条）` : `提取完成，未发现新的未收录术语（共 ${res.glossary.length} 条）`);
    } catch (err) {
      showToast(err.message);
    } finally {
      btn.disabled = false;
      btn.textContent = origLabel;
    }
  });

  document.getElementById('btn-import-glossary')?.addEventListener('click', () => {
    document.getElementById('glossary-file-input')?.click();
  });

  document.getElementById('glossary-file-input')?.addEventListener('change', async (e) => {
    const f = e.target.files?.[0];
    e.target.value = '';
    if (!f || !state.activeBook) return;
    try {
      const text = await f.text();
      const ta = document.getElementById('glossary-textarea');
      const combined = ta.value.trim() ? `${ta.value.trim()}\n\n${text}` : text;
      const res = await api('/api/glossary/save', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ bookId: state.activeBook.id, rawText: combined })
      });
      state.activeBook.glossary = res.glossary || [];
      renderBookHeader();
      refreshGlossaryDrawerContent();
      showToast(`已导入并合并术语表（共 ${state.activeBook.glossary.length} 条）`);
    } catch (err) {
      showToast(err.message);
    }
  });

  document.getElementById('btn-export-glossary')?.addEventListener('click', () => {
    if (!state.activeBook) return;
    const content = `# ${(state.activeBook.titleZh || state.activeBook.titleOrig || 'Book')} 术语表（原文 → 定译）\n` +
      (document.getElementById('glossary-textarea').value || '');
    const blob = new Blob([content], { type: 'text/plain;charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = `${(state.activeBook.titleZh || state.activeBook.titleOrig || 'book').replace(/[\\/:*?"<>|]/g, '_')}_glossary.txt`;
    document.body.appendChild(a);
    a.click();
    a.remove();
    URL.revokeObjectURL(url);
    showToast('已导出 glossary.txt');
  });

  document.getElementById('btn-save-glossary').addEventListener('click', async () => {
    if (!state.activeBook) return;
    try {
      const rawText = document.getElementById('glossary-textarea').value;
      const res = await api('/api/glossary/save', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ bookId: state.activeBook.id, rawText })
      });
      state.activeBook.glossary = res.glossary || [];
      renderBookHeader();
      const cntEl = document.getElementById('glossary-drawer-count');
      if (cntEl) cntEl.textContent = `共 ${state.activeBook.glossary.length} 条`;
      closeAllDrawers();
      showToast(`已保存 ${state.activeBook.glossary.length} 条定译术语`);
    } catch (err) {
      showToast(err.message);
    }
  });

  // QA Drawer
  document.getElementById('btn-run-qa').addEventListener('click', async () => {
    if (!state.activeBook) return;
    try {
      const rep = await api(`/api/qa?bookId=${encodeURIComponent(state.activeBook.id)}`);
      const body = document.getElementById('qa-drawer-body');
      body.innerHTML = `
        <div class="qa-stat-grid">
          <div class="qa-stat-card">
            <div class="qa-stat-num">${rep.translatedCount}/${rep.totalBlocks}</div>
            <div class="mono-label">已译段落</div>
          </div>
          <div class="qa-stat-card">
            <div class="qa-stat-num">${rep.hardCount}</div>
            <div class="mono-label">严重问题</div>
          </div>
          <div class="qa-stat-card">
            <div class="qa-stat-num">${rep.warnCount}</div>
            <div class="mono-label">术语/残留提醒</div>
          </div>
        </div>
        ${rep.issues.length === 0
          ? `<div class="empty-lib-hint">✓ 已译段落未检出术语冲突或残留漏译问题</div>`
          : rep.issues.map((iss) => `
              <div class="qa-issue-item" data-jump-chap="${iss.chapterNum}" data-jump-blk="${esc(iss.blockId || '')}">
                <div class="mono-label ${iss.severity === 'hard' ? 'accent' : ''}">
                  第${iss.chapterNum}章 · ${iss.severity === 'hard' ? '严重' : '提醒'}
                </div>
                <div style="margin-top:3px;font-size:12.5px;">${esc(iss.message)}</div>
              </div>
            `).join('')
        }
      `;
      body.querySelectorAll('[data-jump-chap]').forEach((item) => {
        item.addEventListener('click', async () => {
          const cnum = parseInt(item.getAttribute('data-jump-chap'), 10);
          const bid = item.getAttribute('data-jump-blk');
          closeAllDrawers();
          await loadChapter(cnum);
          if (bid) {
            const el = document.getElementById(`blk-${bid}`);
            el?.scrollIntoView({ behavior: 'smooth', block: 'center' });
          }
        });
      });
      openDrawer('qa-drawer');
    } catch (err) {
      showToast(err.message);
    }
  });

  // Export menu
  document.getElementById('btn-export-menu').addEventListener('click', (e) => {
    e.stopPropagation();
    document.getElementById('export-dropdown-panel').classList.toggle('hidden');
  });

  document.querySelectorAll('[data-export]').forEach((btn) => {
    btn.addEventListener('click', async () => {
      document.getElementById('export-dropdown-panel').classList.add('hidden');
      if (!state.activeBook) return;
      const format = btn.getAttribute('data-export');
      showToast('正在打包电子书…');
      try {
        const res = await api('/api/export', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ bookId: state.activeBook.id, format, reveal: true })
        });
        showToast(`已导出 ${res.fileName} (${res.sizeKB} KB)`);
      } catch (err) {
        showToast(err.message);
      }
    });
  });

  document.getElementById('btn-delete-book').addEventListener('click', async () => {
    if (!state.activeBook) return;
    const title = state.activeBook.titleZh || state.activeBook.titleOrig;
    if (!window.confirm(`确定从书架移除《${title}》及其译稿缓存吗？`)) return;
    try {
      const res = await api('/api/books/delete', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ bookId: state.activeBook.id })
      });
      state.books = res.books || [];
      if (state.books.length > 0) await selectBook(state.books[0].id);
      else showImportStage();
      showToast('已移除书籍');
    } catch (err) {
      showToast(err.message);
    }
  });

  // Close overlays
  document.getElementById('drawer-backdrop').addEventListener('click', closeAllDrawers);
  document.querySelectorAll('[data-close-drawer]').forEach((b) => b.addEventListener('click', closeAllDrawers));
  document.getElementById('img-lightbox').addEventListener('click', () => {
    document.getElementById('img-lightbox').classList.add('hidden');
  });
  window.addEventListener('click', () => {
    document.getElementById('export-dropdown-panel')?.classList.add('hidden');
  });
  window.addEventListener('keydown', (e) => {
    if (e.key === 'Escape') {
      closeAllDrawers();
      document.getElementById('img-lightbox').classList.add('hidden');
    }
  });
}

init();
