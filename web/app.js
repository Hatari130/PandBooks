import { atLeastAsRecent, chapterRevision, changedLiveIDs, changedTranslations, pollTargets, translationPercent, translationFailure } from './reader-sync.js';
import { readBookPages } from './scan-ocr.js';
import { createReader } from './reader.js';
import { createHome } from './home.js';
import { createBookImport } from './book-import.js';
import { createPluginPane } from './plugins.js';
import { createStoragePane } from './storage.js';
import { createTranslationSettings } from './translation-settings.js';
import { createQuickTranslation } from './quick-translation.js';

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

let pdfParserPromise = null;
async function getPdfParser() {
  if (!pdfParserPromise) {
    pdfParserPromise = import('/pdf-parser.js');
  }
  return pdfParserPromise;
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
  plugins: [],
  vocabCount: 0,
  vocabItems: [],
  vocabFilter: 'all',
  vocabSearch: '',
  connection: null,
  verifiedChannel: '',
  lastSelectionCtx: null, // { text, blockOrig, blockZh }
  presets: [],
  clis: [],
  books: [],
  activeBookId: null,
  activeBook: null,
  activeChapterNum: 1,
  activeChapter: null,
  readerView: 'orig_only', // Display language, independent of the current workspace.
  editingBlockId: null,
  editDraft: null,
  activeChapterRevision: '',
  blockIndex: new Map(),
  openInlineOrigIds: new Set(),
  jobStatus: { running: false },
  pollTimer: null
};

const reader = createReader({
  state, api, esc, showToast, getPdfJs, rememberBook, loadChapter,
  renderBlocks, renderBookHeader, renderChapterList, renderSidebar
});

function openSettings(tab='general') {
  populateSettingsDrawer();
  switchSettingsTab(tab);
  openDrawer('settings-drawer');
}

const home = createHome({state, reader, esc, openBook:selectBook, openSettings, savePreferences:saveAppearance});
const bookImport = createBookImport({state, canImport, importFile:handleFileSelected, openSettings, showToast, fmtMB});
const storagePane = createStoragePane({state,api,showToast});
const translationSettings=createTranslationSettings({state,api,clearConnectionTest,showToast});
const canTranslate=()=>!!(state.connection?.translationReady ?? state.connection?.configured);
const setupTranslation=()=>openSettings('engine');
const blockAction=block=>canTranslate() ? (block?.zh?'↻ 重译':block?.status==='error'?'补译此段':'译此段') : '设置翻译';
const confirmRepeat=scope=>window.confirm(scope+'已有译文。确认使用 '+activeModelDisplay().agent+' 重新翻译？\n手动校订会保留，服务商可能再次收费。');
const quickTranslation=createQuickTranslation({state,api,canTranslate,setupTranslation,activeModelDisplay,showToast});

let chooseEngine=()=>openSettings('engine');
const plugins=createPluginPane({
  state,api,esc,showToast,reader,renderRichText,openSettings,openDrawer,closeAllDrawers,
  setShelfSearch:home.setShelfSearch, openBook:selectBook, receiveBook, savePreferences:saveAppearance,
  syncPluginChrome,modelInfo:activeModelDisplay,chooseEngine:event=>chooseEngine(event)
});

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
    stash.push(`<sup class="note-sup">${esc(inner)}</sup>`);
    return token;
  });
  s = s.replace(/\[\^([^\]\s]{1,16})\](?!:)/g, (_, inner) => {
    const token = `\u0000S${stash.length}\u0000`;
    stash.push(`<sup class="note-sup">${esc(inner)}</sup>`);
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
  if (!res.ok || data?.error) {
    const error = new Error(data?.message || `请求失败 (${res.status})`);
    if (typeof data?.code === 'string') error.code = data.code;
    throw error;
  }
  return data;
}

/* ==================== Theme & Settings ==================== */
function applyAppearance(settings) {
  const {theme, eInk} = settings;
  home.applyOptions(settings);
  const dark = theme === 'dark';
  const ink = Boolean(eInk);
  const root = document.documentElement;
  root.dataset.theme = dark ? 'dark' : 'light';
  root.dataset.eink = String(ink);
  const art = document.querySelector('.home-art');
  const src = dark ? './book-pages-night.webp' : './book-pages.webp';
  if (art.getAttribute('src') !== src) art.src = src;
  const toggle = document.getElementById('btn-theme-toggle');
  toggle.title = dark ? '切换至浅色界面' : '切换至深色界面';
  toggle.setAttribute('aria-label',toggle.title);
  const display = document.getElementById('btn-eink');
  display.title = ink ? '关闭墨水屏模式，恢复彩色' : '开启墨水屏模式';
  display.setAttribute('aria-pressed',String(ink));
  document.getElementById('reader-eink').checked = ink;
}

async function saveAppearance(patch) {
  const controls = document.querySelectorAll('#btn-theme-toggle, #btn-eink, #reader-eink, #shelf-sort, #shelf-views button, [data-shelf-preference]');
  const next = {...state.settings, ...patch};
  controls.forEach(el => el.disabled = true);
  applyAppearance(next);
  try {
    const result = await api('/api/settings', {
      method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify(next)
    });
    acceptSettings(result);
  } catch (err) {
    applyAppearance(state.settings);
    showToast('偏好设置未保存 · '+err.message);
  } finally {
    controls.forEach(el => el.disabled = false);
  }
}

const CLI_BRAND_ICONS = {
  claude: `<img src="/icons/claude.svg" alt="Claude" class="cli-brand-img" />`,
  codex: `<svg viewBox="0 0 24 24" fill="currentColor" fill-rule="evenodd" aria-hidden="true"><path d="M9.205 8.658v-2.26c0-.19.072-.333.238-.428l4.543-2.616c.619-.357 1.356-.523 2.117-.523 2.854 0 4.662 2.212 4.662 4.566 0 .167 0 .357-.024.547l-4.71-2.759a.797.797 0 00-.856 0l-5.97 3.473zm10.609 8.8V12.06c0-.333-.143-.57-.429-.737l-5.97-3.473 1.95-1.118a.433.433 0 01.476 0l4.543 2.617c1.309.76 2.189 2.378 2.189 3.948 0 1.808-1.07 3.473-2.76 4.163zM7.802 12.703l-1.95-1.142c-.167-.095-.239-.238-.239-.428V5.899c0-2.545 1.95-4.472 4.591-4.472 1 0 1.927.333 2.712.928L8.23 5.067c-.285.166-.428.404-.428.737v6.898zM12 15.128l-2.795-1.57v-3.33L12 8.658l2.795 1.57v3.33L12 15.128zm1.796 7.23c-1 0-1.927-.332-2.712-.927l4.686-2.712c.285-.166.428-.404.428-.737v-6.898l1.974 1.142c.167.095.238.238.238.428v5.233c0 2.545-1.974 4.472-4.614 4.472zm-5.637-5.303l-4.544-2.617c-1.308-.761-2.188-2.378-2.188-3.948A4.482 4.482 0 014.21 6.327v5.423c0 .333.143.571.428.738l5.947 3.449-1.95 1.118a.432.432 0 01-.476 0zm-.262 3.9c-2.688 0-4.662-2.021-4.662-4.519 0-.19.024-.38.047-.57l4.686 2.71c.286.167.571.167.856 0l5.97-3.448v2.26c0 .19-.07.333-.237.428l-4.543 2.616c-.619.357-1.356.523-2.117.523zm5.899 2.83a5.947 5.947 0 005.827-4.756C22.287 18.339 24 15.84 24 13.296c0-1.665-.713-3.282-1.998-4.448.119-.5.19-.999.19-1.498 0-3.401-2.759-5.947-5.946-5.947-.642 0-1.26.095-1.88.31A5.962 5.962 0 0010.205 0a5.947 5.947 0 00-5.827 4.757C1.713 5.447 0 7.945 0 10.49c0 1.666.713 3.283 1.998 4.448-.119.5-.19 1-.19 1.499 0 3.401 2.759 5.946 5.946 5.946.642 0 1.26-.095 1.88-.309a5.96 5.96 0 004.162 1.713z"/></svg>`,
  gemini: `<img src="/icons/gemini.svg" alt="Gemini" class="cli-brand-img" />`,
  opencode: `<svg viewBox="0 0 24 24" fill="currentColor" fill-rule="evenodd" aria-hidden="true"><path d="M16 6H8v12h8V6zm4 16H4V2h16v20z"/></svg>`,
  qwen: `<img src="/icons/qwen.svg" alt="Qwen" class="cli-brand-img" />`,
  ollama: `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><circle cx="12" cy="13" r="6.5"/><path d="M8.5 7.5L7.5 3.5M15.5 7.5l1-4"/><circle cx="9.8" cy="12.5" r="1" fill="currentColor"/><circle cx="14.2" cy="12.5" r="1" fill="currentColor"/></svg>`,
  api: `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3a14 14 0 0 1 0 18M12 3a14 14 0 0 0 0 18"/></svg>`,
  custom: `<svg viewBox="0 0 24 24" fill="none" aria-hidden="true"><rect x="3" y="4.5" width="18" height="15" rx="3" stroke="currentColor" stroke-width="1.8"/><path d="M7.5 10l2.8 2.2-2.8 2.2M12.5 14.5h4" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"/></svg>`
};

const CLI_SHORT_NAMES = {
  claude: 'Claude',
  codex: 'Codex',
  gemini: 'Gemini',
  opencode: 'OpenCode',
  codebuddy: 'CodeBuddy',
  qwen: 'Qwen',
  ollama: 'Ollama',
  api: 'API',
  custom: '自定义'
};

function shortModelName(modelId = '') {
  const s = String(modelId || '').trim();
  if (!s) return '';
  const tail = s.includes('/') ? s.slice(s.lastIndexOf('/') + 1) : s;
  return tail.replace(/\[[^\]]+\]$/, '');
}

function activeModelDisplay(st = state.settings) {
  if (!st || st.engineMode==='off') return { agent: '未设置', model: '', fullModel: '' };
  if (st.engineMode === 'api') {
    const m = (st.model || '').trim();
    const service=state.presets.find(p=>p.key===st.provider);
    return { agent: service?.name?.split(' · ')[0] || 'API', model: shortModelName(m), fullModel: m };
  }
  const prov = st.cliProvider || 'claude';
  const cli = state.clis.find((c) => c.key === prov);
  const fullModel = (st.cliModel || '').trim() || (cli?.defaultModel || '');
  return {
    agent: CLI_SHORT_NAMES[prov] || prov,
    model: shortModelName(fullModel),
    fullModel
  };
}

function updateApiIndicator() {
  if (!state.settings) return;
  const ready=canTranslate();
  const info=activeModelDisplay();
  const name=ready ? info.agent : '未设置';
  const key=state.settings.engineMode==='api' ? 'api' : state.settings.cliProvider;
  const verified=ready && state.verifiedChannel===state.connection.channel;
  const detail=ready ? (info.fullModel ? info.agent+' · '+info.fullModel : info.agent)+
    (verified?' · 本次使用已收到回复':' · 本次使用尚未测试') : state.connection?.translationReason;
  document.getElementById('engine-badge-text').textContent=ready ? name : '翻译设置';
  const extract=document.getElementById('btn-extract-glossary');
  if (extract) extract.hidden=!!state.connection?.translationOnly;
  document.getElementById('home-engine-name').textContent=name;
  document.getElementById('home-ai-settings').title=detail || '翻译设置';
  document.getElementById('btn-open-settings').title=detail || '选择翻译服务';
  document.getElementById('dock-cli-icon').innerHTML=ready ? (CLI_BRAND_ICONS[key] || '') : '';
  const dot=document.getElementById('api-ready-dot');
  dot.classList.toggle('is-warn',!ready && state.settings.engineMode!=='off');
  dot.classList.toggle('is-untested',!!ready && !verified);
  dot.title=detail || '选择翻译服务';
  plugins.assistant?.changed();
  for (const button of document.querySelectorAll('[data-retrans-block]')) {
    if (button.disabled) continue;
    const block=state.blockIndex.get(button.dataset.retransBlock);
    button.textContent=blockAction(block);
  }
}

function acceptSettings(result) {
  if (result.settings) {
    state.settings = result.settings;
    applyAppearance(state.settings);
    if (state.activeBook) reader.updateLabels();
  }
  if (result.connection) state.connection=result.connection;
  updateApiIndicator();
}

function switchSettingsTab(tab) {
  const next = (tab === 'engine' || tab === 'plugins') ? tab : 'general';
  document.getElementById('settings-tab-general')?.classList.toggle('hidden', next !== 'general');
  document.getElementById('settings-tab-engine')?.classList.toggle('hidden', next !== 'engine');
  document.getElementById('settings-tab-plugins')?.classList.toggle('hidden', next !== 'plugins');
  document.querySelectorAll('#settings-tab-bar .drawer-tab').forEach((btn) => {
    btn.classList.toggle('is-active', btn.getAttribute('data-stab') === next);
  });
  document.querySelector('#settings-drawer .drawer-body').scrollTop=0;
  if (next === 'general') storagePane.refresh();
  if (next === 'plugins') {
    plugins.render();
  }
}

function syncPluginChrome() {
  const aiOn=!!plugins.assistant, vocabOn=!!plugins.vocab;
  const bar=document.getElementById('dock-plugins-bar');
  document.getElementById('btn-plugin-ai').classList.toggle('hidden',!aiOn);
  document.getElementById('btn-plugin-vocab').classList.toggle('hidden',!vocabOn);
  document.getElementById('vocab-count-badge').textContent=String(state.vocabCount || 0);
  document.getElementById('selection-popover').classList.add('hidden');
  document.getElementById('connection-plugins').hidden=aiOn;
  bar.classList.toggle('hidden',!aiOn && !vocabOn);
  bar.classList.toggle('is-single',aiOn!==vocabOn);
}

let drawerTrigger=null;
function openDrawer(id) {
  closeAllDrawers();
  const drawer=document.getElementById(id);
  if (!drawer) return;
  drawerTrigger=document.activeElement;
  for (const element of document.querySelectorAll('#dock-island,#main-stage,#ai-side-panel')) element.inert=true;
  document.getElementById('drawer-backdrop')?.classList.remove('hidden');
  drawer.classList.remove('hidden');
  drawer.role='dialog';
  drawer.setAttribute('aria-label',drawer.querySelector('.drawer-title')?.textContent || '设置');
  drawer.setAttribute('aria-modal','true');
  const closeButton=drawer.querySelector('.drawer-close');
  closeButton?.setAttribute('aria-label','关闭');
  closeButton?.focus({preventScroll:true});
  const body=drawer.querySelector('.drawer-body');
  if (body) body.scrollTop=0;
}

function closeAllDrawers() {
  clearConnectionTest();
  document.getElementById('drawer-backdrop')?.classList.add('hidden');
  const activeDrawer = document.querySelector('.drawer:not(.hidden)');
  activeDrawer?.classList.add('hidden');
  document.getElementById('export-dropdown-panel')?.classList.add('hidden');
  document.getElementById('model-switcher-popover')?.classList.add('hidden');
  for (const el of document.querySelectorAll('#dock-island,#main-stage,#ai-side-panel')) el.inert=false;
  drawerTrigger?.focus({preventScroll:true});
  drawerTrigger=null;
  activeDrawer?.dispatchEvent(new Event('drawerclose'));
}

let settingsDraft = {}, engineEdited = false;
let connectionTest = null;
function clearConnectionTest() {
  connectionTest?.abort();
  connectionTest=null;
  const test=document.getElementById('btn-test-api');
  test.textContent=settingsDraft.engineMode==='api'?'测试翻译':'测试对话';
  document.getElementById('test-api-result').textContent='';
}

function syncSettingsEngineMode(mode) {
  clearConnectionTest();
  settingsDraft.engineMode=mode;
  for (const key of ['cli','api']) {
    document.getElementById('panel-engine-'+key).classList.toggle('hidden',key!==mode);
  }
  translationSettings.mode(mode);
  document.getElementById('cli-path-override-wrap').classList.toggle('hidden',mode!=='cli'||settingsDraft.cliProvider==='custom');
  document.querySelectorAll('#engine-mode-seg .seg-btn').forEach(btn=>{
    btn.classList.toggle('is-active',btn.dataset.emode===mode);
    btn.setAttribute('aria-pressed',String(btn.dataset.emode===mode));
  });
}

function updateCLINote(key) {
  clearConnectionTest();
  const cli=state.clis.find(c=>c.key===key);
  const path=document.getElementById('set-cli-path-override').value.trim();
  const title=document.getElementById('cli-connection-title');
  const text=document.getElementById('cli-connection-note');
  const current=state.settings.engineMode==='cli' && key===state.settings.cliProvider;
  const missing=current && state.connection?.missing;
  const overrideState=missing && path===state.settings.cliCommand ? '指定路径未找到程序':'使用指定路径，待测试';
  title.textContent=key==='custom' ? '使用自己的命令' : (CLI_SHORT_NAMES[key] || key)+' · '+
    (path ? overrideState : cli?.installed?'找到程序，未验证登录':'未找到程序');
  text.textContent=(cli?.hint || '')+'。'+(key==='custom'
    ? '仅当命令里包含 {prompt_file} 时才写临时文件。'
    : '由阅读器按书续聊。服务商可能保留调用记录。');
  title.title=path || cli?.path || '';
}

function populateCLIModelSelector(provKey, currentModel = '') {
  const sel = document.getElementById('set-cli-model-select');
  const customInp = document.getElementById('set-cli-model-custom');
  const hintEl = document.getElementById('cli-model-count-hint');
  if (!sel || !customInp) return;

  const cli = state.clis.find((c) => c.key === provKey);
  const models = cli?.models || [];
  const defModel = cli?.defaultModel || '';
  const cur = String(currentModel || '').trim();

  if (provKey === 'custom' || provKey === 'ollama') {
    customInp.placeholder=provKey==='ollama'?'输入已经安装的本机模型名':'模型 ID（可选）';
    sel.classList.add('hidden');
    customInp.classList.remove('hidden');
    customInp.value = cur;
    if (hintEl) hintEl.textContent = '';
    return;
  }

  customInp.placeholder='输入模型 ID';
  sel.classList.remove('hidden');
  const opts = [];
  const defText = defModel ? `跟随默认 (${defModel})` : '跟随工具默认模型';
  opts.push(`<option value="">${esc(defText)}</option>`);
  let matched = cur === '';
  for (const m of models) {
    if (m.id === cur) matched = true;
    const text = m.label && m.label !== m.id ? `${m.label} (${m.id})` : m.id;
    opts.push(`<option value="${esc(m.id)}">${esc(text)}</option>`);
  }
  opts.push(`<option value="__custom__">手动输入其他模型…</option>`);
  sel.innerHTML = opts.join('');

  if (matched) {
    sel.value = cur;
    customInp.classList.add('hidden');
    customInp.value = cur;
  } else {
    sel.value = '__custom__';
    customInp.classList.remove('hidden');
    customInp.value = cur;
  }
  if (hintEl) {
    hintEl.textContent = models.length > 0 ? `已识别 ${models.length} 个模型` : '';
  }
}

function getSelectedCLIModelFromForm() {
  const sel = document.getElementById('set-cli-model-select');
  const customInp = document.getElementById('set-cli-model-custom');
  if (!sel || sel.classList.contains('hidden') || sel.value === '__custom__') {
    return (customInp?.value || '').trim();
  }
  return (sel.value || '').trim();
}

function populateSettingsDrawer(initial=state.settings) {
  if (!initial) return;
  const st=settingsDraft={...initial};
  if (initial===state.settings) engineEdited=false;
  if (st.engineMode==='off') st.engineMode='api';
  syncSettingsEngineMode(st.engineMode);

  const syncCustomCmdVisibility = (prov) => {
    const isCustom = prov === 'custom';
    document.getElementById('custom-cli-wrap')?.classList.toggle('hidden', !isCustom);
    document.getElementById('cli-path-override-wrap')?.classList.toggle('hidden', isCustom);
  };

  // Render ONLY detected/installed agents prominently + compact custom card
  const installedCLIs = state.clis.filter((c) => c.key !== 'custom' && c.installed);
  const uninstalledCLIs = state.clis.filter((c) => c.key !== 'custom' && !c.installed);
  const customCLI = state.clis.find((c) => c.key === 'custom');

  const found=installedCLIs.map(c=>c.name);
  document.getElementById('connection-title').textContent=found.length?'本机 CLI · '+found.length:'未检测到本机 CLI';
  document.getElementById('connection-summary').textContent=found.length
    ? found.join('、')+'。仅检查程序入口，未启动或验证登录。'
    : '原文阅读、书签和本机重排可直接使用。需要译文时，选择「翻译 API」。';
  const summaryEl = document.getElementById('cli-detected-summary');
  if (summaryEl) {
    summaryEl.textContent = installedCLIs.length > 0
      ? `找到 ${installedCLIs.length} 个命令行工具`
      : '未找到命令行工具';
  }
  const unNote = document.getElementById('cli-uninstalled-note');
  if (unNote) {
    if (uninstalledCLIs.length > 0) {
      unNote.textContent = `未检测到 ${uninstalledCLIs.map((c) => CLI_SHORT_NAMES[c.key] || c.name).join('、')}`;
      unNote.classList.remove('hidden');
    } else {
      unNote.classList.add('hidden');
    }
  }

  const cardsToShow = [...installedCLIs];
  if (customCLI) cardsToShow.push(customCLI);
  // If user previously selected an agent that is now missing, still show it so they can see it
  if (st.cliProvider && !cardsToShow.some((c) => c.key === st.cliProvider)) {
    const prev = state.clis.find((c) => c.key === st.cliProvider);
    if (prev) cardsToShow.unshift(prev);
  }

  const cliBox = document.getElementById('cli-cards');
  if (cliBox) {
    cliBox.innerHTML = cardsToShow.map((c) => {
      const active = (st.cliProvider || 'claude') === c.key;
      const missing = c.key !== 'custom' && !c.installed;
      const icon = CLI_BRAND_ICONS[c.key] || CLI_BRAND_ICONS.custom;
      const modelTip = c.defaultModel ? ` · 默认 ${c.defaultModel}` : '';
      const titleTip = c.key === 'custom'
        ? c.hint
        : (c.installed ? `${c.name}${modelTip}\n${c.path || c.command}` : `${c.name} · 未在 PATH 中检测到`);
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
        if (st.cliProvider===key) return;
        st.cliProvider = key;
        const saved = key===state.settings.cliProvider ? state.settings : {};
        document.getElementById('set-cli-path-override').value=key==='custom'?'':(saved.cliCommand || '');
        document.getElementById('set-cli-command').value=key==='custom'?(saved.cliCommand || ''):'';
        updateCLINote(key);
        cliBox.querySelectorAll('.cli-card').forEach((c) => c.classList.toggle('is-active', c === btn));
        syncCustomCmdVisibility(key);
        populateCLIModelSelector(key,saved.cliModel || '');
      });
    });
  }

  const curProv = st.cliProvider || 'claude';
  syncCustomCmdVisibility(curProv);
  populateCLIModelSelector(curProv, st.cliModel || '');
  document.getElementById('set-cli-command').value = curProv === 'custom' ? (st.cliCommand || '') : '';
  const overrideInp = document.getElementById('set-cli-path-override');
  if (overrideInp) overrideInp.value = curProv === 'custom' ? '' : (st.cliCommand || '');

  updateCLINote(curProv);
  syncSettingsEngineMode(st.engineMode);
  translationSettings.populate(st);
  document.getElementById('set-target-lang').value = st.targetLang || '简体中文';
  document.getElementById('set-style').value = st.stylePreset || 'academic';
  document.getElementById('set-custom-prompt').value = st.customPrompt || '';
  document.getElementById('set-concurrency').value = st.concurrency || (st.engineMode === 'cli' ? 1 : 3);
  document.getElementById('set-batch-chars').value = st.batchMaxChars || 2000;
  document.getElementById('set-temp').value = st.temperature || 0.25;
  document.getElementById('set-paddle-token').value = st.paddleToken || '';
  const expInp = document.getElementById('set-exports-dir');
  if (expInp) {
    expInp.value = st.exportsDir || '';
    expInp.placeholder = state.storage?.exportsDir || '默认随书库目录（exports）';
  }
  document.getElementById('set-min-tray').checked = st.minimizeToTray !== false;
  document.getElementById('set-home-launch').checked = !!st.homeOnLaunch;
  document.getElementById('custom-prompt-wrap').classList.toggle('hidden', st.stylePreset !== 'custom');
  document.getElementById('test-api-result').textContent = '';
}

function fmtMB(bytes = 0) {
  const mb = bytes / (1024 * 1024);
  if (mb < 0.1 && bytes > 0) return `${Math.max(1, Math.round(bytes / 1024))} KB`;
  return `${mb.toFixed(1)} MB`;
}


function collectSettingsForm() {
  const activeModeBtn = document.querySelector('#engine-mode-seg .seg-btn.is-active');
  const engineMode = activeModeBtn ? activeModeBtn.getAttribute('data-emode') : 'api';
  const cliProv = settingsDraft.cliProvider || 'claude';
  const cliCommand = cliProv === 'custom'
    ? document.getElementById('set-cli-command').value.trim()
    : (document.getElementById('set-cli-path-override')?.value.trim() || '');
  return {
    engineMode,
    cliProvider: cliProv,
    cliCommand,
    cliModel: getSelectedCLIModelFromForm(),
    ...translationSettings.fields(),
    targetLang: document.getElementById('set-target-lang').value.trim() || '简体中文',
    stylePreset: document.getElementById('set-style').value,
    customPrompt: document.getElementById('set-custom-prompt').value.trim(),
    concurrency: parseInt(document.getElementById('set-concurrency').value, 10) || (engineMode === 'cli' ? 1 : 3),
    batchMaxChars: parseInt(document.getElementById('set-batch-chars').value, 10) || 2000,
    temperature: parseFloat(document.getElementById('set-temp').value) || 0.25,
    paddleToken: document.getElementById('set-paddle-token').value.trim(),
    paddleModel: 'PaddleOCR-VL-1.8',
    exportsDir: document.getElementById('set-exports-dir')?.value.trim() || '',
    theme: state.settings?.theme || 'light',
    eInk: !!state.settings?.eInk,
    shelfView: state.settings.shelfView,
    shelfSort: state.settings.shelfSort,
    zLibrarySite: state.settings.zLibrarySite,
    homeOnLaunch: document.getElementById('set-home-launch').checked,
    minimizeToTray: document.getElementById('set-min-tray').checked
  };
}

/* ==================== Bookshelf Rendering ==================== */
function renderSidebar() {
  document.getElementById('library-count').textContent = String(state.books.length);
  const box = document.getElementById('book-list');
  // The home view has a full shelf. Build the compact switcher only for
  // an open book, so a large library doesn't load both sets of covers.
  if (!state.activeBookId) {
    box.replaceChildren();
    home.render();
    return;
  }

  box.innerHTML = state.books.map((b) => {
    const active = b.id === state.activeBookId;
    const inReader = document.documentElement.dataset.workspace !== 'translate';
    const preferTranslation = !inReader || (active ? state.readerView : reader.recordFor(b)?.readView || 'orig_only') !== 'orig_only';
    const title = (preferTranslation && b.titleZh) || b.titleOrig || '未命名书籍';
    const pct = inReader ? reader.percentFor(b) :
      translationPercent(b.translatedCount,b.totalBlocks);

    let sub = `${b.chapters?.length || 0} 章`;
    if (b.parseStatus === 'ocr_running') sub = '云端 OCR 识别中…';
    else if (b.parseStatus === 'parsing_local') sub = '正在解析文本…';
    else if (b.parseStatus === 'error') sub = '解析未完成';
    else if (inReader) sub = reader.shelfText(b);
    else if (pct >= 100 && b.totalBlocks > 0) sub += ' · 已译完';
    else sub += ` · 已译 ${pct}%`;

    return `
      <button type="button" class="book-item ${active ? 'is-active' : ''}" data-book-id="${esc(b.id)}" title="${esc(title)} · ${esc(sub)}">
        ${home.miniCover(b,title)}
        <div class="book-item-body">
          <div class="book-item-title">${esc(title)}</div>
          <div class="book-item-sub">${esc(sub)}</div>
          <div class="book-item-prog">
            <div class="progress-track slim"><div class="progress-fill" style="width:${pct}%"></div></div>
          </div>
        </div>
      </button>
    `;
  }).join('');
  home.filter();

  box.querySelectorAll('[data-book-id]').forEach((el) => {
    el.addEventListener('click', () => selectBook(el.getAttribute('data-book-id')));
  });
}

let bookRequest = 0;
let chapterRequest = 0;

function resetChapter() {
  chapterRequest++;
  state.activeChapter = null;
  state.activeChapterRevision = '';
  state.editingBlockId = null;
  state.editDraft = null;
  state.openInlineOrigIds.clear();
  state.blockIndex.clear();
  document.getElementById('paper-sheet')?.replaceChildren();
}

// A pasted translation stays local until its editor has committed. In
// particular, a late book lookup must not replace an edit started meanwhile.
function canLeaveChapter() {
  if (!state.editingBlockId) return true;
  const editor = document.getElementById('editor-' + state.editingBlockId);
  if (state.editDraft === null && !editor?.readOnly) return true;
  showToast(editor?.readOnly ? '正在保存译文，请稍候' : '请先保存译文（Ctrl+Enter）或取消校订');
  editor?.focus();
  return false;
}

function showLibrary() {
  quickTranslation.close();
  if (!canLeaveChapter()) return;
  reader.leave();
  bookRequest++;
  resetChapter();
  state.activeBookId = null;
  state.activeBook = null;
  document.getElementById('view-import').classList.remove('hidden');
  document.getElementById('view-import').scrollTop=0;
  bookImport.error('');
  home.reset();
  plugins.assistant?.reset();
  document.getElementById('view-book').classList.add('hidden');
  renderSidebar();
}

// Ignore responses for previous selections and older commits. Background
// jobs still update their own shelf entry while a different book is open.
function rememberBook(book) {
  const index = state.books.findIndex(b => b.id === book.id);
  if (index < 0 || !atLeastAsRecent(book, state.books[index])) return false;
  state.books[index] = book;
  if (book.id !== state.activeBookId) return false;
  state.activeBook = book;
  return true;
}

// A small job can finish before /start returns, or /stop can observe the
// final commit before the next regular poll. Refresh that manuscript once.
const finalPolls = new Set();
function rememberJob(job, fromPoll = false) {
  const previous = state.jobStatus;
  if (!job || !atLeastAsRecent(job, previous)) return;
  if (!fromPoll && job.bookId && !job.running && previous?.updatedAt !== job.updatedAt) {
    finalPolls.add(job.bookId);
  }
  if (previous?.running && previous.bookId !== job.bookId) finalPolls.add(previous.bookId);
  state.jobStatus = job;
}

function applyJobReply(job) {
  const previous = state.jobStatus;
  rememberJob(job);
  renderBookHeader();
  syncJobPill();
  patchLiveBlocks(changedLiveIDs(previous, state.jobStatus, state.activeBookId));
}

async function selectBook(bookId, keepChapter = false) {
  quickTranslation.close();
  if (!canLeaveChapter()) return;
  const request = ++bookRequest;
  try {
    const data = await api(`/api/books/detail?id=${encodeURIComponent(bookId)}`);
    if (request !== bookRequest || !canLeaveChapter()) return;
    const previousNum = state.activeChapterNum;
    if (!state.activeBookId) home.leave();
    reader.leave();
    resetChapter();
    state.activeBookId = bookId;
    const known = state.books.find(x => x.id === bookId);
    if (!known) state.books.unshift(data.book);
    state.activeBook = known || data.book;
    rememberBook(data.book);
    rememberJob(data.jobStatus);

    document.getElementById('view-import').classList.add('hidden');
    document.getElementById('view-book').classList.remove('hidden');
    const book = state.activeBook;
    const resumeChapter = reader.begin(book);
    state.activeChapterNum = keepChapter && book.chapters.some(c => c.number === previousNum)
      ? previousNum : resumeChapter;
    renderSidebar();
    renderBookHeader();
    renderChapterList();
    syncJobPill();
    plugins.assistant?.reset();

    if (book.chapters.length) {
      await loadChapter(state.activeChapterNum);
    } else {
      const sheet = document.getElementById('paper-sheet');
      if (sheet) sheet.innerHTML = `<div class="empty-lib-hint">${esc(book.parseMessage || '正在准备章节内容…')}</div>`;
    }
  } catch (err) {
    if (request === bookRequest) showToast(err.message);
  }
}
function renderBookHeader() {
  const b = state.activeBook;
  if (!b) return;

  const coverBox = document.getElementById('book-cover-box');
  if (b.hasCover) {
    const src = `/api/books/cover?id=${encodeURIComponent(b.id)}&v=${encodeURIComponent(b.parseRevision || '')}`;
    if (coverBox.firstElementChild?.getAttribute('src') !== src) coverBox.innerHTML = `<img src="${src}" alt="" />`;
  } else {
    coverBox.textContent = ((b.titleZh || b.titleOrig || 'B')[0] || 'B').toUpperCase();
  }

  document.getElementById('book-format-badge').textContent = (b.sourceFormat || 'PDF').toUpperCase();
  const read = reader.reading();
  const lang = {zh:'中文',ja:'日文',en:'英文',de:'德文',fr:'法文',auto:'原文'}[b.sourceLang] || b.sourceLang?.toUpperCase() || '原文';
  const target = state.settings?.targetLang || '简体中文';
  const direction = lang==='中文' && /中文/.test(target) ? '中文校译' : lang+' → '+target;
  const translatedView = read && state.readerView==='zh_focus' && b.zhChars>0;
  const originalBadge = b.extractMode==='scan_local' ? '扫描重排' : lang;
  document.getElementById('book-lang-badge').textContent = !read ? direction
    : translatedView ? target : state.readerView==='bilingual' && b.zhChars ? '双语对照' : originalBadge;
  const chars = (read && !translatedView ? b.origChars : b.zhChars) || 0;
  const count = chars >= 10000 ? (chars / 10000).toFixed(1)+' 万字' : chars.toLocaleString()+' 字';
  const pages = b.pageCount ? ' · '+b.pageCount+' 页' : '';
  document.getElementById('book-stats-line').textContent = read
    ? (b.chapters?.length || 0)+' 章'+pages+' · '+count
    : (b.chapters?.length || 0)+' 章 · '+(b.translatedCount || 0)+'/'+(b.totalBlocks || 0)+' 段 · '+count;
  const titleInput = document.getElementById('inp-book-title-zh');
  titleInput.placeholder = b.titleOrig || '未命名书籍';
  const showOriginal = read && state.readerView === 'orig_only';
  if (read || document.activeElement !== titleInput) titleInput.value = (showOriginal ? b.titleOrig : b.titleZh || (read && b.titleOrig)) || '';
  const showOrigSub = (!read || state.readerView==='bilingual') && Boolean(b.titleZh && b.titleOrig && b.titleZh.trim() !== b.titleOrig.trim());
  const origEl = document.getElementById('book-title-orig');
  origEl.textContent = showOrigSub ? b.titleOrig : '';
  origEl.classList.toggle('hidden', !showOrigSub);
  const authorEl = document.getElementById('book-author-label');
  authorEl.textContent = b.author ? (showOrigSub ? `· ${b.author}` : b.author) : '';
  authorEl.classList.toggle('hidden', !b.author);
  const sepEl = document.getElementById('book-meta-sep');
  if (sepEl) sepEl.classList.toggle('hidden', !showOrigSub && !b.author);

  const pct = translationPercent(b.translatedCount,b.totalBlocks);
  document.getElementById('book-total-bar').style.width = `${pct}%`;
  const progEl = document.getElementById('book-prog-text');
  progEl.textContent = `${pct}%`;
  progEl.classList.toggle('is-active', pct > 0);
  document.getElementById('glossary-badge').textContent = String((b.glossary || []).length);

  const btnTr = document.getElementById('btn-translate-book');
  const isThisRunning = state.jobStatus?.running && state.jobStatus?.bookId === b.id;
  const failed = b.chapters?.reduce((total,ch)=>total+(ch.errorCount || 0),0) || 0;
  const recover = document.getElementById('translation-recovery');
  recover.classList.toggle('hidden',!failed || b.parseStatus!=='ready' || !!state.jobStatus?.running);
  if (failed) {
    document.getElementById('translation-recovery-text').textContent='全书有 '+failed+' 段翻译失败，已保存的译文和校订会保留。';
  }
  if (isThisRunning) {
    btnTr.innerHTML = `<span>❚❚ 暂停翻译</span>`;
  } else if (b.translatedCount > 0 && b.translatedCount < b.totalBlocks) {
    btnTr.innerHTML = `<span>▶ 继续翻译</span>`;
  } else if (b.totalBlocks > 0 && b.translatedCount >= b.totalBlocks) {
    btnTr.innerHTML = `<span>↻ 全书重新校译</span>`;
  } else {
    btnTr.innerHTML = `<span>▶ 开始全书翻译</span>`;
  }

  const alertBox = document.getElementById('book-parse-alert');
  const alertMsg = document.getElementById('book-parse-msg');
  const btnOcr = document.getElementById('btn-switch-ocr');
  const retry = b.sourceFormat === 'pdf' && b.parseStatus === 'error';
  document.getElementById('btn-reparse-options').classList.toggle('hidden', b.sourceFormat!=='pdf' || b.parseStatus==='ocr_running');
  document.getElementById('btn-local-scan').classList.toggle('hidden', !retry);
  for (const id of ['btn-find','btn-bookmark','btn-export-menu','btn-workspace-read','btn-reader-workspace','btn-translate-book','btn-translate-chapter']) {
    document.getElementById(id).disabled = !b.chapters?.length;
  }
  const unread = b.unreadPages || [];
  const pageWarning = unread.length ? '第 '+unread.slice(0,8).join('、')+(unread.length>8?' 等':'')+' 页未识别到文字，可能是空页或插图。可对照原页。' : '';
  if (b.parseMessage || pageWarning || (b.parseStatus && b.parseStatus !== 'ready')) {
    alertBox.classList.remove('hidden');
    alertMsg.textContent = b.parseMessage || pageWarning || '正在解析…';
    btnOcr.classList.toggle('hidden', !(b.sourceFormat === 'pdf' && b.parseStatus === 'error'));
  } else {
    alertBox.classList.add('hidden');
  }
}

function pdfPageRange(chapter) {
  if (state.activeBook?.sourceFormat !== 'pdf' || !(chapter.startPage > 0)) return '';
  const end = chapter.endPage > chapter.startPage ? `–${chapter.endPage}` : '';
  return `PDF ${chapter.startPage}${end}`;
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
    const pct = translationPercent(c.translatedCount,c.totalBlocks);
    const rawLabel = reader.title(c);
    const label = rawLabel.replace(/\*\*/g, '').trim();
    const pages = pdfPageRange(c);
    return `
      <div class="chap-item ${active ? 'is-active' : ''}" data-chap-num="${c.number}" title="${esc(label)}">
        <div class="chap-item-top">
          <span>${String(c.number).padStart(2, '0')}</span>
          ${pages ? `<span class="chap-pages">${esc(pages)}</span>` : ''}
          <span class="chapter-translate-pct">${pct}%</span>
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
  if (!preserveScroll) quickTranslation.close();
  const bookId = state.activeBookId;
  if (!bookId) return;
  if (!preserveScroll) {
    if (!canLeaveChapter()) return;
    resetChapter();
    state.activeChapterNum = chapNum;
    document.querySelectorAll('#chapter-list [data-chap-num]').forEach(el => {
      el.classList.toggle('is-active', Number(el.dataset.chapNum) === chapNum);
    });
  }
  const request = ++chapterRequest;
  const revision = chapterRevision(state.activeBook, chapNum);
  try {
    const data = await api(`/api/chapters/get?bookId=${encodeURIComponent(bookId)}&num=${chapNum}`);
    if (request !== chapterRequest || state.activeBookId !== bookId || state.activeChapterNum !== chapNum) return;
    const ch = data.chapter;
    const oldTitle = state.activeChapter?.titleZh;
    const changed = preserveScroll ? changedTranslations(state.activeChapter, ch) : null;
    state.activeChapter = ch;
    state.activeChapterRevision = revision;
    document.getElementById('chap-num-tag').textContent = String(chapNum).padStart(2, '0');
    const chapInput = document.getElementById('inp-chap-title-zh');
    if (document.activeElement !== chapInput) {
      chapInput.value = reader.title(ch);
    }
    if (changed) {
      const readingTranslation = reader.reading() && state.readerView!=='orig_only';
      const pos = readingTranslation && reader.position();
      if (oldTitle !== ch.titleZh) updateMasthead(ch);
      state.blockIndex = new Map(ch.blocks.map(b => [b.id, b]));
      if (readingTranslation) {
        for (const id of changed) {
          const row = document.getElementById('blk-'+id);
          if (row?.classList.contains('read-row')) row.outerHTML = readingRow(state.blockIndex.get(id));
        }
        updateReadingNote();
        reader.restore(pos);
      } else patchLiveBlocks(changed);
    } else {
      const scrollBox = document.getElementById('blocks-scroll');
      const prevTop = scrollBox.scrollTop;
      renderBlocks();
      scrollBox.scrollTop = preserveScroll ? prevTop : 0;
    }
    reader.chapterReady();
    plugins.assistant?.sync();
  } catch (err) {
    if (request === chapterRequest) showToast(err.message);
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
    return `<div class="block-error">${esc(translationFailure(blk.error))}</div>`;
  }
  return `<div class="block-placeholder"><span class="block-placeholder-dot"></span><span>待译 · 悬停可单段译制</span></div>`;
}

function patchLiveBlocks(ids) {
  if (!state.activeChapter || reader.reading() || state.readerView === 'orig_only') return;
  for (const id of ids) {
    const blk = state.blockIndex.get(id);
    if (!blk || id === state.editingBlockId) continue;
    const row = document.getElementById(`blk-${id}`);
    const slot = row?.querySelector('[data-live-zh]');
    if (!slot) continue;
    const html = buildZhInnerHTML(blk);
    if (slot.innerHTML !== html) slot.innerHTML = html;
    const btn = row.querySelector('[data-retrans-block]');
    if (btn && !btn.disabled) btn.textContent = blockAction(blk);
  }
}

function updateMasthead(ch) {
  const header = document.querySelector('.sheet-masthead');
  const title = header?.querySelector('.sheet-chapter-title');
  if (!title) return;
  title.textContent = reader.title(ch);
  header.querySelector('.sheet-chapter-sub')?.remove();
  if ((!reader.reading() || state.readerView==='bilingual') && ch.titleZh && ch.titleOrig && ch.titleZh.trim() !== ch.titleOrig.trim()) {
    const sub = document.createElement('div');
    sub.className = 'sheet-chapter-sub';
    sub.textContent = ch.titleOrig.replace(/\*\*/g, '').trim();
    header.append(sub);
  }
}
function autoResizeEditor(ta) {
  if (!ta) return;
  ta.style.height = 'auto';
  ta.style.height = `${Math.max(ta.scrollHeight + 6, 120)}px`;
}

function readingRow(blk) {
  const role = blk.type === 'heading' ? 'is-heading' : blk.type === 'blockquote' ? 'block-quote' : '';
  const rowClass = blk.type === 'footnote' ? 'block-row is-footnote' : 'block-row';
  const showTranslation = state.readerView !== 'orig_only' && !!blk.zh?.trim();
  const showSource = state.readerView !== 'zh_focus' || !showTranslation;
  const paired = showSource && showTranslation;
  const hint = blk.sourcePage ? '对照第 '+blk.sourcePage+' 页并校正' : '校正原文';
  const source = showSource ? `
    <button type="button" class="proof-button ${blk.extracted?'is-corrected':''}" title="${hint}" aria-label="${hint}" data-correct="${esc(blk.id)}">
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8"><path d="m4 16 12-12a2.8 2.8 0 0 1 4 4L8 20l-5 1zM14 6l4 4"/></svg>
        </button>
    <div class="block-orig ${role}">${renderRichText(blk.orig)}</div>` : '';
  const target = showTranslation ? `<div class="block-zh ${role}" lang="${esc(state.translationLang)}">${renderRichText(blk.zh)}</div>` : '';
  return `<div class="${rowClass} ${paired?'is-bilingual':'is-single'} read-row" id="blk-${esc(blk.id)}">${source}${target}</div>`;
}

// Reading only reflects saved translations. Never show a streaming draft or
// turn a language switch into a paid request.
function updateReadingNote() {
  const header = document.querySelector('#paper-sheet .sheet-masthead');
  if (!header || !reader.reading() || state.readerView === 'orig_only') return;
  const blocks = state.activeChapter.blocks.filter(b=>b.type!=='image' && b.type!=='hr' && b.orig?.trim());
  const pending = blocks.filter(b=>!b.zh?.trim()).length;
  const note = header.querySelector('.reading-note');
  if (!pending) {note?.remove();return;}
  const info = note || document.createElement('div');
  info.className = 'reading-note';
  info.textContent = pending === blocks.length ? '本章还没有译文，暂时显示原文' : '本章还有 '+pending+' 段未译，暂时显示原文';
  if (!note) header.append(info);
}
function renderBlocks() {
  const ch = state.activeChapter;
  const box = document.getElementById('paper-sheet') || document.getElementById('blocks-scroll');
  if (!ch || !ch.blocks) {
    box.innerHTML = '';
    return;
  }

  state.blockIndex = new Map(ch.blocks.map(b => [b.id, b]));
  const mode = state.readerView;
  box.classList.toggle('is-single-sheet', mode !== 'bilingual');

  const chTitleMain = reader.title(ch);
  const chTitleSub = ((!reader.reading() || mode==='bilingual') && ch.titleZh && ch.titleOrig && ch.titleZh.trim() !== ch.titleOrig.trim())
    ? ch.titleOrig.replace(/\*\*/g, '').trim()
    : '';
  const pages = pdfPageRange(ch);
  const mastheadHTML = `
    <header class="sheet-masthead">
      ${pages ? `<div class="sheet-page-range">${esc(pages)}</div>` : ''}
      <h2 class="sheet-chapter-title">${esc(chTitleMain)}</h2>
      ${reader.reading() && (mode==='orig_only' || !ch.titleZh) && ch.titleOrig ? `<button type="button" title="校正章名" aria-label="校正章名" data-correct-title class="proof-button ${ch.extractedTitle?'is-corrected':''}">
        <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8"><path d="m4 16 12-12a2.8 2.8 0 0 1 4 4L8 20l-5 1zM14 6l4 4"/></svg>
      </button>` : ''}
      ${chTitleSub ? `<div class="sheet-chapter-sub">${esc(chTitleSub)}</div>` : ''}
    </header>
  `;

  box.innerHTML = mastheadHTML + ch.blocks.map((blk) => {
    if (blk.type === 'hr') {
      return `<hr class="paper-hr" />`;
    }
    if (blk.type === 'image') {
      const imgURL = `/api/books/img?id=${encodeURIComponent(state.activeBookId)}&file=${encodeURIComponent(blk.imgFile)}`;
      const cap = (mode !== 'orig_only' && blk.captionZh) || blk.captionOrig || '';
      return `
        <figure class="block-figure">
          <img src="${imgURL}" data-zoom-img="${imgURL}" alt="" loading="lazy" />
          ${cap ? `<figcaption class="block-figcaption">${esc(cap)}</figcaption>` : ''}
        </figure>
      `;
    }

    if (reader.reading()) return readingRow(blk);
    const isHeading = blk.type === 'heading';
    const isQuote = blk.type === 'blockquote';
    const isEditing = state.editingBlockId === blk.id;
    const rowClass = blk.type === 'footnote' ? 'block-row is-footnote' : 'block-row';
    let zhContent = '';
    if (isEditing) {
      zhContent = `
        <textarea id="editor-${esc(blk.id)}" class="block-editor">${esc(state.editDraft ?? (blk.zh || blk.orig))}</textarea>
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
        <button type="button" class="micro-btn" data-retrans-block="${esc(blk.id)}">${blockAction(blk)}</button>
      </div>
    `;

    if (mode === 'orig_only') {
      return `
        <div class="${rowClass} is-single" id="blk-${esc(blk.id)}">
          <div class="block-orig ${isHeading ? 'is-heading' : ''} ${isQuote ? 'block-quote' : ''}">${renderRichText(blk.orig)}</div>
        </div>
      `;
    }

    if (mode === 'zh_focus') {
      const showOrig = state.openInlineOrigIds.has(blk.id);
      return `
        <div class="${rowClass} is-single" id="blk-${esc(blk.id)}">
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
      <div class="${rowClass} is-bilingual" id="blk-${esc(blk.id)}">
        <div class="block-orig ${isHeading ? 'is-heading' : ''} ${isQuote ? 'block-quote' : ''}">${renderRichText(blk.orig)}</div>
        <div class="block-zh-wrap">
          ${zhContent}
          ${actionsHTML}
        </div>
      </div>
    `;
  }).join('');

  updateReadingNote();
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
      const id = btn.getAttribute('data-edit-block');
      if (state.editingBlockId === id) return;
      if (state.editingBlockId) { showToast('请先保存或取消当前段落的校订'); return; }
      state.editingBlockId = id;
      state.editDraft = null;
      renderBlocks();
      const ta = document.getElementById(`editor-${id}`);
      ta?.focus();
      ta?.setSelectionRange(ta.value.length, ta.value.length);
    });
  });

  const editor = box.querySelector('.block-editor');
  if (editor) {
    autoResizeEditor(editor);
    editor.addEventListener('input', () => {
      state.editDraft = editor.value;
      autoResizeEditor(editor);
    });
    editor.addEventListener('keydown', e => {
      if ((e.ctrlKey || e.metaKey) && e.key === 'Enter') {
        e.preventDefault();
        saveBlockEdit(state.editingBlockId, editor.value);
      } else if (e.key === 'Escape' && !editor.readOnly) {
        state.editingBlockId = null;
        state.editDraft = null;
        renderBlocks();
      }
    });
  }
  box.querySelectorAll('[data-cancel-edit]').forEach((btn) => {
    btn.addEventListener('click', () => {
      state.editingBlockId = null;
      state.editDraft = null;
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
      if (!canTranslate()) return setupTranslation();
      if (state.blockIndex.get(id)?.status==='edited' && !window.confirm('此段已有手动校订。确认用新译文替换？')) return;
      const originalLabel = btn.textContent;
      const chapterNum = state.activeChapterNum;
      const bookId = state.activeBookId;
      btn.textContent = '译制中…';
      btn.disabled = true;
      try {
        const res = await api('/api/blocks/retranslate', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ bookId, chapterNum, blockId: id, parseRevision: state.activeBook.parseRevision || '' })
        });
        rememberBook(res.book);
        if (state.activeBookId !== bookId || state.activeChapterNum !== chapterNum) return;
        renderBookHeader();
        renderChapterList();
        renderSidebar();
        await loadChapter(chapterNum, true);
        showToast('单段译制完成');
      } catch (err) {
        showToast(err.message);
      } finally {
        btn.textContent = state.blockIndex.get(id)?.zh ? '↻ 重译' : originalLabel;
        btn.disabled = false;
      }
    });
  });
}

async function saveBlockEdit(blockId, newZh) {
  const editor = document.getElementById(`editor-${blockId}`);
  if (!editor || editor.readOnly) return;
  const bookId = state.activeBookId;
  const chapterNum = state.activeChapterNum;
  const parseRevision = state.activeBook.parseRevision || '';
  const original = state.blockIndex.get(blockId)?.orig;
  editor.readOnly = true;
  const buttons = editor.parentElement.querySelectorAll('button');
  buttons.forEach(btn => { btn.disabled = true; });
  try {
    const res = await api('/api/blocks/save', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ bookId, chapterNum, blockId, zh: newZh, original, parseRevision })
    });
    const latest = rememberBook(res.book);
    if (state.activeBookId !== bookId || state.activeChapterNum !== chapterNum) return;
    if (state.editingBlockId === blockId && (state.editDraft === null || state.editDraft === newZh)) {
      state.editingBlockId = null;
      state.editDraft = null;
    }
    if (latest) {
      chapterRequest++;
      state.activeChapter = res.chapter;
      state.activeChapterRevision = chapterRevision(res.book, chapterNum);
    } else {
      await loadChapter(chapterNum, true);
      if (state.activeBookId !== bookId || state.activeChapterNum !== chapterNum) return;
    }
    renderBookHeader();
    renderChapterList();
    renderSidebar();
    renderBlocks();
    showToast('已保存人工校订');
  } catch (err) {
    showToast(err.message);
  } finally {
    editor.readOnly = false;
    buttons.forEach(btn => { btn.disabled = false; });
  }
}
/* ==================== Offline PDF.js Geometry & TOC Extractor ==================== */
let addingBook = false;
function canImport() {
  if (!canLeaveChapter()) return false;
  if (addingBook && !activeParse) {
    showToast('已有书籍正在导入，请稍后再试');
    return false;
  }
  if (activeParse) {
    showToast('请等待当前识别完成，或先暂停识别');
    return false;
  }
  return true;
}

function addImportedBook(book) {
  if (!state.books.some(item => item.id === book.id)) state.books.unshift(book);
  else rememberBook(book);
  renderSidebar();
}

// Both entry points share local PDF.js parsing and interrupted OCR recovery.
async function parseImportedBook(up, setProg, finishImport) {
  const book = up.book;

  let result = up;
  if (up.needsLocalPdfParse) {
    try {
      result = await parsePdfInWebView(book, setProg);
    } catch (err) {
      // A new import has no previous manuscript to show. Make the failure
      // visible in the library so it can be retried without a restart.
      const failed = await api('/api/books/finalize-parse', {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ bookId: book.id, parseRevision: book.parseRevision || '', failure: err.message })
      }).catch(() => null);
      await finishImport(failed?.book || book);
      throw err;
    }
  }
  await finishImport(result.book || book);
  startLivePolling();
  return result;
}

async function receiveBook(fetchBook, onParse) {
  if (!canImport()) return;
  addingBook = true;
  try {
    const up = await fetchBook();
    if (!up.book?.id) throw new Error('没有收到完整的书籍信息，请稍后重试。');
    // Publishing a catalog book must not dismiss the current search or
    // replace the book someone opened while the download was in progress.
    return await parseImportedBook(up,onParse,addImportedBook);
  } finally {
    addingBook = false;
  }
}

async function handleFileSelected(file, pdfOptions) {
  if (!canImport()) return;
  if (state.activeBookId) showLibrary();
  document.getElementById('view-import').scrollTop=0;
  const startedAt = bookRequest;
  const finishImport = async book => {
    // Reading another book while OCR runs should not take the reader back
    // to the new title. Add the finished book to the shelf either way.
    addImportedBook(book);
    if (bookRequest === startedAt && !state.activeBookId) await selectBook(book.id);
  };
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
    addingBook = true;
    setProg(`正在导入《${file.name}》…`, 8);
    const fd = new FormData();
    fd.append('file', file);
    if (pdfOptions) {
      fd.append('extractMode', pdfOptions.extractMode);
      fd.append('spreadSplit', String(pdfOptions.spreadSplit));
    }

    const up = await api('/api/books/upload', { method: 'POST', body: fd });
    const result = await parseImportedBook(up, setProg, finishImport);
    progBox.classList.add('hidden');
    showToast(result.emptyScan ? '未提取到正文，可重试识别' :
      result.book.extractMode === 'scan_local' ? '扫描重排完成 · '+result.book.chapters.length+' 章' : '书籍导入完成');
  } catch (err) {
    progBox.classList.add('hidden');
    bookImport.error(err.message);
  } finally {
    addingBook = false;
  }
}

let activeParse = null;
async function parsePdfInWebView(book, setProg, force = Boolean(book.forceScan)) {
  if (activeParse) throw new Error('已有书籍正在本地识别，请稍后重试');
  const controller = new AbortController();
  activeParse = controller;
  const cancel = document.getElementById('btn-stop-scan');
  const status = document.getElementById('scan-status');
  cancel.classList.remove('hidden');
  cancel.onclick = () => controller.abort();
  const report = (message,pct) => {
    setProg(message,pct);
    status.classList.toggle('hidden',pct<16 || pct>=97);
    document.getElementById('scan-progress-text').textContent=message;
  };
  let loadingTask;
  try {
    report('正在加载 PDF 版面与目录…', 12);
    const [pdfjsLib, pdfParser] = await Promise.all([getPdfJs(), getPdfParser()]);
    const url = `/api/books/source?id=${encodeURIComponent(book.id)}`;
    loadingTask = pdfjsLib.getDocument({ url });
    const pdf = await loadingTask.promise;
    return await extractAndSavePdf(pdf, pdfParser, book, report, force, controller.signal, pdfjsLib.OPS);
  } catch (err) {
    if (controller.signal.aborted) throw new Error('识别已暂停。重新识别可复用已缓存的扫描页。');
    throw err;
  } finally {
    activeParse = null;
    status.classList.add('hidden');
    cancel?.classList.add('hidden');
    if (cancel) cancel.onclick = null;
    await loadingTask?.destroy();
  }
}

async function extractAndSavePdf(pdf, pdfParser, book, setProg, force, signal, ops) {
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

  // 2. Book-Adaptive Multi-Pass Extraction (Lines -> Headers/PageNums -> Typography Profile -> Footnotes/Paras -> Chapters)
  const parsed = await pdfParser.parsePdfDocument(pdf, {
    bookTitle: book.titleOrig || '',
    spreadSplit: Boolean(book.spreadSplit),
    singlePage: Boolean(book.singlePage),
    onProgress: setProg, signal, forceScan: force,
    readPages: (raw, outline) => readBookPages({ pdf, raw, outline, book, api, signal, onProgress: setProg, force, ops })
  });

  signal.throwIfAborted();
  if (book.origChars && parsed.ocrPages && !parsed.emptyScan) {
    const chars = parsed.chapters.reduce((n,c)=>n+c.paragraphs.reduce((m,p)=>m+p.text.length,0),0);
    if (chars < book.origChars*.7 && !window.confirm('本次只识别出约 '+chars+' 字，原书稿有 '+book.origChars+' 字。可能有页面缺失。继续替换并备份上一版吗？')) {
      throw new Error('已取消替换，保留原有书稿');
    }
  }
  setProg('正在保存重排正文…', 97);
  return api('/api/books/finalize-parse', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      bookId: book.id,
      parseRevision: book.parseRevision || '',
      titleOrig: parsed.metaTitle,
      author: parsed.metaAuthor,
      pageCount: parsed.numPages,
      ocrPages: parsed.ocrPages || 0,
      forceScan: force,
      pageLayout: pdfLayout(book),
      unreadPages: parsed.unreadPages || [],
      coverDataUrl,
      emptyScan: Boolean(parsed.emptyScan),
      chapters: parsed.chapters || []
    })
  });
}
function pdfLayout(book) {
  return book.spreadSplit ? 'spread' : book.singlePage ? 'single' : 'auto';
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
    const pct = translationPercent(js.doneJobs,js.totalJobs);
    let msg = js.message || '正在译制…';
    if (js.totalJobs > 0) {
      const chTag = js.chapterNum > 0 ? `第${js.chapterNum}章` : '全书';
      const streamTag = draftCount > 0
        ? `流式输出 ${draftCount} 段`
        : (js.activeBatches > 0 ? `${js.activeBatches} 批并发中` : '准备中');
      const failed = js.errorJobs ? ' · '+js.errorJobs+' 段失败' : '';
      msg = `${chTag} · ${streamTag} · 已存 ${js.doneJobs}/${js.totalJobs} 段 (${pct}%)${failed}`;
    }
    txt.textContent = msg;
    txt.title = msg;
    if (elapsedEl) elapsedEl.textContent = formatElapsed(js.startedAt);
    if (bar) bar.style.width = `${Math.max(pct, draftCount > 0 ? 2 : 0)}%`;
  } else {
    pill.classList.add('hidden');
  }
}

let pollBusy = false;
let pollFailures = 0;

function updateProgressRows(before, book) {
  if (before.parseRevision !== book.parseRevision || before.parseStatus !== book.parseStatus ||
      before.titleZh !== book.titleZh || before.chapters.length !== book.chapters.length) {
    renderSidebar();
    if (state.activeBookId === book.id) renderChapterList();
    return;
  }
  const row = document.querySelector(`[data-book-id="${CSS.escape(book.id)}"]`);
  if (!state.activeBookId || reader.reading()) return;
  if (row && book.parseStatus === 'ready' && before.translatedCount !== book.translatedCount) {
    const pct = translationPercent(book.translatedCount,book.totalBlocks);
    const label = `${book.chapters.length} 章 · ${pct >= 100 ? '已译完' : '已译 ' + pct + '%'}`;
    row.title = `${book.titleZh || book.titleOrig} · ${label}`;
    row.querySelector('.book-item-sub').textContent = label;
    row.querySelector('.progress-fill').style.width = pct + '%';
  }
  if (book.id !== state.activeBookId) return;
  for (const chapter of book.chapters) {
    if (chapterRevision(before, chapter.number) === chapter.revision) continue;
    const el = document.querySelector(`[data-chap-num="${chapter.number}"]`);
    if (!el) continue;
    const pct = translationPercent(chapter.translatedCount,chapter.totalBlocks);
    el.title = (chapter.titleZh || chapter.titleOrig || `第 ${chapter.number} 章`).replace(/\*\*/g, '').trim();
    el.querySelector('.chap-item-title').textContent = el.title;
    el.querySelector('.chap-item-top span:last-child').textContent = pct + '%';
  }
}

async function pollJobs() {
  if (pollBusy) return;
  const completed = [...finalPolls];
  const targets = pollTargets(state.books, state.jobStatus, completed);
  if (!targets.length) return;
  finalPolls.clear();
  pollBusy = true;
  try {
    const beforeJob = state.jobStatus;
    const responses = await Promise.all(targets.map(path => api(path)));
    for (const res of responses) {
      rememberJob(res.jobStatus, true);
      if (!res.book) continue;
      const prev = state.books.find(b => b.id === res.book.id);
      if (!prev || !atLeastAsRecent(res.book, prev)) continue;
      const current = rememberBook(res.book);
      updateProgressRows(prev, res.book);
      if (!current) continue;
      renderBookHeader();
      if (prev.parseRevision !== res.book.parseRevision && res.book.chapters.length) {
        await loadChapter(res.book.chapters[0].number);
        showToast('云端版面识别与分章已完成');
      } else if (prev.parseStatus === 'ocr_running' && res.book.parseMessage && res.book.parseStatus !== 'ocr_running') {
        showToast(res.book.parseMessage);
      }
    }
    syncJobPill();
    if (state.activeChapter && chapterRevision(state.activeBook, state.activeChapterNum) !== state.activeChapterRevision) {
      await loadChapter(state.activeChapterNum, true);
    }
    patchLiveBlocks(changedLiveIDs(beforeJob, state.jobStatus, state.activeBookId));
    if (beforeJob.running && !state.jobStatus.running) {
      renderBookHeader();
      showToast(state.jobStatus.message || '翻译任务已结束');
    }
    pollFailures = 0;
  } catch (err) {
    for (const id of completed) finalPolls.add(id);
    if (++pollFailures === 3) showToast(`无法更新翻译进度 · ${err.message}`);
  } finally {
    pollBusy = false;
  }
}

function startLivePolling() {
  if (!state.pollTimer) state.pollTimer = setInterval(pollJobs, 600);
}
/* ==================== Event Bindings & Bootstrap ==================== */
async function init() {
  const boot = await api('/api/bootstrap?light=1');
  state.settings = boot.settings;
  state.connection = boot.connection;
  home.bind();
  bookImport.bind();
  state.storage = boot.storage || null;
  state.plugins = boot.plugins || [];
  state.vocabCount = boot.vocabCount || 0;
  state.presets = boot.presets || [];
  state.clis = boot.clis || [];
  state.books = boot.books || [];
  const lastRead = reader.init(boot.reading);
  if (boot.readingWarnings?.length) showToast(boot.readingWarnings[0]);
  state.jobStatus = boot.jobStatus || { running: false };
  if (boot.libraryWarnings?.length) {
    const warning = document.getElementById('library-warning');
    warning.textContent = `${boot.libraryWarnings.length} 本书未能加载，打开书库检查`;
    warning.title = boot.libraryWarnings.join('\n');
    warning.classList.remove('hidden');
    warning.addEventListener('click', () => {
      api('/api/storage/open-dir', { method: 'POST' }).catch(err => showToast(err.message));
    });
  }

  applyAppearance(state.settings);
  await plugins.apply(boot);
  updateApiIndicator();
  document.getElementById('connection-plugins').onclick=()=>switchSettingsTab('plugins');
  syncJobPill();
  startLivePolling();

  if (state.books.length > 0 && !state.settings.homeOnLaunch) {
    await selectBook(lastRead || state.books[0].id);
  }
  if (!state.activeBookId) showLibrary();

  // Left Bookshelf Dock collapse/expand (persisted)
  const dockEl = document.getElementById('dock-island');
  const applyDockCollapsed = (collapsed) => {
    dockEl?.classList.toggle('is-collapsed', Boolean(collapsed));
    home.filter();
    const btn = document.getElementById('btn-toggle-dock');
    if (btn) btn.title = collapsed ? '展开书架侧边栏' : '收起书架侧边栏';
    try { localStorage.setItem('pandbooks_dock_collapsed', collapsed ? '1' : '0'); } catch {}
  };
  try {
    if (localStorage.getItem('pandbooks_dock_collapsed') === '1') {
      applyDockCollapsed(true);
    }
  } catch {}
  document.getElementById('btn-toggle-dock')?.addEventListener('click', () => {
    const next = !dockEl?.classList.contains('is-collapsed');
    reader.anchorLayout(dockEl,()=>applyDockCollapsed(next));
  });

  // Chapter rail collapse/expand
  document.getElementById('btn-toggle-rail')?.addEventListener('click', () => {
    const rail=document.getElementById('chapter-rail');
    reader.anchorLayout(rail,()=>rail.classList.toggle('is-collapsed'));
  });

  // One-click TOC re-parse for existing book
  const optionsBtn = document.getElementById('btn-reparse-options');
  const optionsDialog = document.getElementById('reparse-dialog');
  const optionsForm = document.getElementById('reparse-form');
  const reparse = async (forceScan, layout) => {
    if (!state.activeBook) return;
    if (addingBook || activeParse || optionsBtn.disabled) { showToast('请等待当前识别完成，或先暂停识别'); return; }
    if (state.editingBlockId) { showToast('请先保存或取消当前校订，再重新识别'); return; }
    const bookId = state.activeBook.id;
    if (state.activeBook.translatedCount > 0 || state.activeBook.chapters.some(c=>c.correctedCount)) {
      const ok = window.confirm('重识会尽量保留原文校正和译文。当前书稿会存入 previous-parse，只保留最近一版。确定继续吗？');
      if (!ok) return;
    }
    const btn = document.getElementById('btn-reparse-toc');
    optionsBtn.disabled = true;
    btn.disabled = true;
    btn.textContent = '识别中…';
    try {
      let res = await api('/api/books/reparse', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ bookId })
      });
      if (res.needsLocalPdfParse) {
        // Save changed settings only with the successful manuscript.
        const plan = {...res.book};
        if (layout) {
          plan.singlePage = layout==='single';
          plan.spreadSplit = layout==='spread';
        }
        res = await parsePdfInWebView(plan, (message, pct) => {
          btn.textContent = `${Math.round(pct)}%`;
          btn.title = message;
        }, forceScan ?? Boolean(plan.forceScan));
      }
      rememberBook(res.book);
      if (state.activeBookId === bookId) await selectBook(bookId);
      else renderSidebar();
      if (res.emptyScan) showToast(res.book.parseMessage);
      else if (res.unmatched) showToast(`有 ${res.unmatched} 处校正或旧译未匹配，已保存在 previous-parse 备份中`);
      else showToast(`目录识别完成，共 ${res.book.chapters.length} 章`);
    } catch (err) {
      showToast(err.message);
    } finally {
      btn.disabled = false;
      optionsBtn.disabled = false;
      btn.title = '按上次方式重新识别本书章节';
      btn.textContent = '↻ 重识';
    }
  };
  document.getElementById('btn-reparse-toc').onclick = () => reparse();
  document.getElementById('btn-local-scan').onclick = () => reparse(true);
  optionsBtn.onclick=()=>{
    const book=state.activeBook;
    if (!book || book.sourceFormat!=='pdf') return;
    optionsForm.dataset.book=book.id;
    optionsForm.elements.namedItem('method').value=book.forceScan?'scan':'auto';
    optionsForm.elements.namedItem('layout').value=pdfLayout(book);
    const info=book.extractMode==='scan_local' && book.ocrPages ? ' · 其中 '+book.ocrPages+' 页使用本机 OCR' : '';
    document.getElementById('reparse-info').textContent=book.pageCount ? '原书 '+book.pageCount+' 页'+info : book.titleOrig;
    optionsDialog.showModal();
  };
  document.getElementById('reparse-cancel').onclick=()=>optionsDialog.close();
  optionsForm.onsubmit=e=>{
    e.preventDefault();
    optionsDialog.close();
    if (optionsForm.dataset.book!==state.activeBookId) return;
    reparse(optionsForm.elements.namedItem('method').value==='scan',optionsForm.elements.namedItem('layout').value);
  };
  // Topbar actions
  document.getElementById('shelf-home').addEventListener('click', showLibrary);
  window.addEventListener('keydown',e=>{
    if (e.altKey && e.key==='Home' && !e.isComposing && !document.querySelector('dialog[open],.drawer:not(.hidden)')) {
      e.preventDefault();
      showLibrary();
    }
  });
  document.getElementById('btn-brand-import').addEventListener('click', showLibrary);
  document.getElementById('btn-open-exports').addEventListener('click', async () => {
    await api('/api/open-exports', { method: 'POST' });
  });

  document.getElementById('btn-theme-toggle').onclick = () => saveAppearance({
    theme: state.settings.theme === 'dark' ? 'light' : 'dark'
  });
  document.getElementById('btn-eink').onclick = () => saveAppearance({eInk:!state.settings.eInk});
  document.getElementById('reader-eink').onchange = e => saveAppearance({eInk:e.target.checked});

  document.getElementById('btn-open-general-settings')?.addEventListener('click', () => openSettings());

  /* ==================== Quick Agent & Model Switcher Popover ==================== */
  let mswPreviewKey = 'claude';
  const mswPop = document.getElementById('model-switcher-popover');
  const mswSearch = document.getElementById('msw-search');

  const closeModelSwitcher = () => mswPop?.classList.add('hidden');

  const persistQuickEngineSwitch = async (patch, toastMsg) => {
    const next = { ...state.settings, ...patch };
    if (patch.cliProvider && patch.cliProvider!==state.settings.cliProvider) next.cliCommand='';
    if (next.engineMode==='cli' && next.cliProvider==='ollama' && !next.cliModel) {
      closeModelSwitcher();
      openSettings('engine');
      document.querySelector('[data-emode="cli"]').click();
      document.querySelector('[data-cli-key="ollama"]')?.click();
      document.getElementById('set-cli-model-custom').focus();
      return;
    }
    const res = await api('/api/settings', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(next)
    });
    acceptSettings(res);
    if (toastMsg) showToast(toastMsg);
  };

  const renderModelSwitcherBody = () => {
    const agentsBox = document.getElementById('msw-agents');
    const modelsBox = document.getElementById('msw-models');
    const searchWrap = document.getElementById('msw-search-wrap');
    if (!agentsBox || !modelsBox) return;

    const installed = state.clis.filter((c) => c.key !== 'custom' && c.installed);
    const hasCustom = Boolean(state.settings?.cliProvider === 'custom' && state.settings?.cliCommand?.trim());
    const tabs = [...installed.map((c) => ({ key: c.key, label: CLI_SHORT_NAMES[c.key] || c.name }))];
    if (hasCustom) tabs.push({ key: 'custom', label: '自定义' });
    tabs.push({ key: 'api', label: 'API' });

    if (!tabs.some((t) => t.key === mswPreviewKey)) {
      mswPreviewKey = tabs[0]?.key || 'api';
    }

    agentsBox.innerHTML = tabs.map((t) => `
      <button type="button" class="msw-agent-btn ${mswPreviewKey === t.key ? 'is-active' : ''}" data-msw-agent="${esc(t.key)}">
        <span class="msw-agent-icon">${CLI_BRAND_ICONS[t.key] || ''}</span>
        <span>${esc(t.label)}</span>
      </button>
    `).join('');

    agentsBox.querySelectorAll('[data-msw-agent]').forEach((btn) => {
      btn.addEventListener('click', async () => {
        const key = btn.getAttribute('data-msw-agent');
        mswPreviewKey = key;
        if (mswSearch) mswSearch.value = '';
        // Tabs preview options. Only an explicit model choice commits settings.
        renderModelSwitcherBody();
      });
    });

    if (mswPreviewKey === 'api') {
      searchWrap?.classList.add('hidden');
      const presets = state.presets || [];
      const current=presets.find(p=>p.key===state.settings?.provider);
      const curModel=(state.settings?.model || current?.name || '').trim();
      const rows = [];
      if (curModel && (state.settings?.apiKey || /^https?:\/\/(localhost|127\.0\.0\.1|\[::1\])([:/]|$)/i.test(state.settings?.baseUrl || ''))) {
        const isActive = state.settings?.engineMode === 'api';
        rows.push(`
          <button type="button" class="msw-model-item ${isActive ? 'is-active' : ''}" data-msw-api-model="${esc(curModel)}">
            <span class="msw-model-text">
              <span class="msw-model-label">${esc(curModel)}</span>
              <span class="msw-model-id">${esc(state.settings?.baseUrl || '未配置 Base URL')}</span>
            </span>
            ${isActive ? '<span class="msw-check">✓</span>' : ''}
          </button>
        `);
      }
      const currentListed=rows.length>0;
      presets.forEach((p) => {
        if (p.key===current?.key && currentListed) return;
        rows.push(`
          <button type="button" class="msw-model-item" data-msw-api-preset="${esc(p.key)}">
            <span class="msw-model-text">
              <span class="msw-model-label">${esc(p.name)}</span>
              <span class="msw-model-id">${esc(p.model || (p.translationOnly ? "专用翻译" : "设置接口"))}</span>
            </span>
          </button>
        `);
      });
      modelsBox.innerHTML = rows.join('') || `<div class="msw-empty">请点击下方「完整引擎设置」配置 API</div>`;
      modelsBox.querySelectorAll('[data-msw-api-model]').forEach((b) => {
        b.addEventListener('click', async () => {
          try {
            await persistQuickEngineSwitch({ engineMode: 'api' }, `当前使用 API · ${curModel}`);
            closeModelSwitcher();
          } catch (err) { showToast(err.message); }
        });
      });
      modelsBox.querySelectorAll('[data-msw-api-preset]').forEach((b) => {
        b.addEventListener('click', () => {
          const pk = b.getAttribute('data-msw-api-preset');
          const p = presets.find((x) => x.key === pk);
          closeModelSwitcher();
          populateSettingsDrawer();
          if (p) {
            syncSettingsEngineMode('api');
            translationSettings.choose(p.key);
            engineEdited=true;
          }
          switchSettingsTab('engine');
          openDrawer('settings-drawer');
        });
      });
      return;
    }

    const cli = state.clis.find((c) => c.key === mswPreviewKey);
    const allModels = cli?.models || [];
    const defModel = cli?.defaultModel || '';
    const isCurAgent = state.settings?.engineMode === 'cli' && state.settings?.cliProvider === mswPreviewKey;
    const activeModelId = isCurAgent ? (state.settings?.cliModel || '').trim() : null;

    const q = (mswSearch?.value || '').trim().toLowerCase();
    searchWrap?.classList.toggle('hidden', allModels.length <= 7);

    const rows = [];
    if (!q || defModel.toLowerCase().includes(q) || '默认'.includes(q)) {
      const isDefActive = isCurAgent && activeModelId === '';
      rows.push(`
        <button type="button" class="msw-model-item ${isDefActive ? 'is-active' : ''}" data-msw-model="">
          <span class="msw-model-text">
            <span class="msw-model-label">跟随默认${defModel ? ' · ' + esc(shortModelName(defModel)) : ''}</span>
            ${defModel ? `<span class="msw-model-id">${esc(defModel)}</span>` : ''}
          </span>
          ${isDefActive ? '<span class="msw-check">✓</span>' : ''}
        </button>
      `);
    }

    const filtered = allModels.filter((m) => {
      if (!q) return true;
      return (m.id || '').toLowerCase().includes(q) || (m.label || '').toLowerCase().includes(q);
    });
    for (const m of filtered) {
      const isAct = isCurAgent && activeModelId === m.id;
      const primary = m.label || shortModelName(m.id);
      const secondary = m.label && m.label !== m.id ? m.id : '';
      rows.push(`
        <button type="button" class="msw-model-item ${isAct ? 'is-active' : ''}" data-msw-model="${esc(m.id)}">
          <span class="msw-model-text">
            <span class="msw-model-label">${esc(primary)}</span>
            ${secondary ? `<span class="msw-model-id">${esc(secondary)}</span>` : ''}
          </span>
          ${isAct ? '<span class="msw-check">✓</span>' : ''}
        </button>
      `);
    }

    modelsBox.innerHTML = rows.join('') || `<div class="msw-empty">未找到匹配模型</div>`;
    modelsBox.querySelectorAll('[data-msw-model]').forEach((btn) => {
      btn.addEventListener('click', async () => {
        const mid = btn.getAttribute('data-msw-model') || '';
        const disp = mid ? shortModelName(mid) : (defModel ? `默认 (${shortModelName(defModel)})` : '默认');
        try {
          await persistQuickEngineSwitch(
            { engineMode: 'cli', cliProvider: mswPreviewKey, cliModel: mid },
            `已切换至 ${CLI_SHORT_NAMES[mswPreviewKey] || mswPreviewKey} · ${disp}`
          );
          closeModelSwitcher();
        } catch (err) {
          showToast(err.message);
        }
      });
    });
  };

  const openModelSwitcher = (anchorEl, preferAbove = false) => {
    if (!mswPop || !anchorEl) return;
    if (!mswPop.classList.contains('hidden') && mswPop.dataset.anchorId === anchorEl.id) {
      closeModelSwitcher();
      return;
    }
    mswPreviewKey = state.settings?.engineMode === 'api' ? 'api' : (state.settings?.cliProvider || 'claude');
    if (mswSearch) mswSearch.value = '';
    renderModelSwitcherBody();
    mswPop.dataset.anchorId = anchorEl.id || '';
    mswPop.classList.remove('hidden');

    const rect = anchorEl.getBoundingClientRect();
    const popW = mswPop.offsetWidth || 312;
    const popH = mswPop.offsetHeight || 340;
    let left = rect.left;
    if (left + popW > window.innerWidth - 12) {
      left = Math.max(12, rect.right - popW);
    }
    let top = preferAbove ? (rect.top - popH - 8) : (rect.bottom + 8);
    if (top < 12) top = Math.min(window.innerHeight - popH - 12, rect.bottom + 8);
    if (top + popH > window.innerHeight - 12) top = Math.max(12, rect.top - popH - 8);
    mswPop.style.left = `${Math.round(left)}px`;
    mswPop.style.top = `${Math.round(top)}px`;
  };

  const rescanLocalAgents = async (triggerBtn, programsOnly=false) => {
    const origTxt = triggerBtn?.textContent || '';
    if (triggerBtn) {
      triggerBtn.disabled = true;
      triggerBtn.textContent = '扫描中…';
    }
    try {
      const res = await api('/api/agents/scan'+(programsOnly?'?programs=1':''));
      if (programsOnly) {
        // Preserve any models the user explicitly requested for unchanged entries.
        for (const cli of res.clis || []) {
          const prev=state.clis.find(p=>p.key===cli.key && cli.installed && p.path===cli.path);
          if (prev) Object.assign(cli,{models:prev.models,defaultModel:prev.defaultModel});
        }
      }
      state.clis = res.clis || state.clis;
      acceptSettings(res);
      const cnt = state.clis.filter((c) => c.key !== 'custom' && c.installed).length;
      if (!document.getElementById('settings-drawer')?.classList.contains('hidden')) {
        populateSettingsDrawer(collectSettingsForm());
      }
      if (!mswPop?.classList.contains('hidden')) {
        renderModelSwitcherBody();
      }
      showToast(cnt ? `找到 ${cnt} 个命令行工具，未验证登录` : '未找到本机 CLI，可以使用翻译 API');
    } catch (err) {
      showToast(err.message);
    } finally {
      if (triggerBtn) {
        triggerBtn.disabled = false;
        triggerBtn.textContent = origTxt;
      }
    }
  };

  mswSearch?.addEventListener('input', renderModelSwitcherBody);
  document.getElementById('btn-msw-rescan')?.addEventListener('click', (e) => rescanLocalAgents(e.currentTarget));
  document.getElementById('scan-programs').onclick=e=>rescanLocalAgents(e.currentTarget,true);
  document.getElementById('btn-rescan-agents')?.addEventListener('click', (e) => rescanLocalAgents(e.currentTarget));
  document.getElementById('btn-msw-open-settings')?.addEventListener('click', () => {
    closeModelSwitcher();
    populateSettingsDrawer();
    switchSettingsTab('engine');
    openDrawer('settings-drawer');
  });

  document.getElementById('btn-open-settings')?.addEventListener('click', (e) => {
    e.stopPropagation();
    if (state.connection?.configured) openModelSwitcher(e.currentTarget,true);
    else setupTranslation();
  });
  chooseEngine = e => {
    e.stopPropagation();
    if (state.connection?.configured) openModelSwitcher(e.currentTarget,false);
    else openSettings('engine');
  };
  document.addEventListener('click', (e) => {
    if (!mswPop || mswPop.classList.contains('hidden')) return;
    if (mswPop.contains(e.target)) return;
    if (e.target.closest('#btn-open-settings, #ai-engine-tag')) return;
    closeModelSwitcher();
  });

  document.getElementById('set-cli-model-select')?.addEventListener('change', (e) => {
    const customInp = document.getElementById('set-cli-model-custom');
    if (!customInp) return;
    const isCustom = e.target.value === '__custom__';
    customInp.classList.toggle('hidden', !isCustom);
    if (isCustom) customInp.focus();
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
      if (m==='cli' && settingsDraft.engineMode!=='cli' && state.settings.engineMode!=='cli' &&
          !settingsDraft.cliCommand && !settingsDraft.cliModel && settingsDraft.cliProvider==='claude' &&
          !state.clis.some(c=>c.installed && c.key==='claude')) {
        const first=state.clis.find(c=>c.installed);
        if (first) document.querySelector('[data-cli-key="'+first.key+'"]')?.click();
      }
      syncSettingsEngineMode(m);
    });
  });

  document.getElementById('set-style').addEventListener('change', (e) => {
    document.getElementById('custom-prompt-wrap').classList.toggle('hidden', e.target.value !== 'custom');
  });

  document.getElementById('cli-use-api').onclick=()=>syncSettingsEngineMode('api');
  const enginePane=document.getElementById('settings-tab-engine');
  enginePane.addEventListener('click',e=>{
    if (e.target.closest('[data-emode],[data-cli-key],#preset-chips button,#api-key-clear,#cli-use-api')) engineEdited=true;
  });
  document.getElementById('settings-tab-engine').addEventListener('input',e=>{
    engineEdited=true;
    clearConnectionTest();
    if (settingsDraft.engineMode==='cli') updateCLINote(settingsDraft.cliProvider);
  });
  document.getElementById('btn-test-api').addEventListener('click', async e => {
    const button=e.currentTarget, label=document.getElementById('test-api-result');
    if (connectionTest) {
      clearConnectionTest();
      label.textContent='已停止测试';
      return;
    }
    const controller=connectionTest=new AbortController();
    button.textContent='停止测试';
    label.dataset.error='false';
    label.textContent=settingsDraft.engineMode==='api'?'正在翻译示例…':'正在发送测试语…';
    try {
      const res=await api('/api/settings/test',{
        method:'POST',headers:{'Content-Type':'application/json'},
        body:JSON.stringify(collectSettingsForm()),signal:controller.signal
      });
      if (controller===connectionTest) {
        engineEdited=true;
        state.verifiedChannel=res.channel;
        if (settingsDraft.engineMode==='cli') {
          const provider=settingsDraft.cliProvider;
          document.getElementById('cli-connection-title').textContent=(CLI_SHORT_NAMES[provider] || provider)+' · 测试已收到回复';
        }
        label.textContent=(settingsDraft.engineMode==='api'?'译文':'已收到回复')+' · '+res.latencyMs+' ms\n'+String(res.reply || '').slice(0,160);
        updateApiIndicator();
      }
    } catch(err) {
      if (controller===connectionTest) { label.dataset.error='true';label.textContent=err.message; }
    } finally {
      if (controller===connectionTest) {
        connectionTest=null;
        button.textContent=settingsDraft.engineMode==='api'?'测试翻译':'测试对话';
      }
    }
  });

  document.getElementById('btn-save-settings').addEventListener('click', async () => {
    try {
      const form = collectSettingsForm();
      // Looking at the engine tab must not reactivate a dormant API profile.
      const savingEngine=engineEdited || (state.settings.engineMode!=='off' && !enginePane.classList.contains('hidden'));
      if (!savingEngine && state.settings.engineMode==='off') form.engineMode='off';
      const res = await api('/api/settings', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(form)
      });
      acceptSettings(res);
      closeAllDrawers();
      if (state.activeBook) renderBookHeader();
      showToast(savingEngine && form.engineMode==='api' ? (canTranslate() ? '已保存 · '+activeModelDisplay().agent+' → '+form.targetLang : res.connection.translationReason) : '设置已保存');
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
      storagePane.update(res.storage);
      state.books = res.books || [];
      if (res.settings) state.settings = res.settings;
      renderSidebar();
      showToast(res.storage.migrationNote || `数据已迁移至 ${res.storage.dataDir}`);
    } catch (err) {
      showToast(err.message);
    } finally {
      btn.disabled = false;
      btn.textContent = origLabel;
    }
  };

  document.getElementById('btn-storage-portable')?.addEventListener('click', async (e) => {
    const pDir = state.storage?.portableDir || '程序同级 PandBooks-Data';
    if (!window.confirm(`确定将全部书库与配置迁移至便携目录？\n${pDir}\n\n书籍、插件和设置会一起迁移。本机缓存、网站登录和外部导出目录留在原处。`)) return;
    await runStorageMigrate({ portable: true }, e.currentTarget);
  });

  document.getElementById('btn-storage-pick')?.addEventListener('click', async (e) => {
    const btn = e.currentTarget;
    try {
      const pick = await api('/api/storage/pick-dir', { method: 'POST' });
      if (pick.cancelled || !pick.path) return;
      if (!window.confirm(`将书库、插件和设置迁移到以下目录吗？\n${pick.path}\n\n本机缓存、网站登录和外部导出目录留在原处。`)) return;
      await runStorageMigrate({ targetDir: pick.path, portable: false }, btn);
    } catch (err) {
      showToast(err.message);
    }
  });

  document.getElementById('btn-storage-open')?.addEventListener('click', async () => {
    await api('/api/storage/open-dir', { method: 'POST' }).catch(err=>showToast(err.message));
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

  document.getElementById('btn-open-plugins-dir')?.addEventListener('click', async () => {
    await api('/api/plugins/open-dir', { method: 'POST' });
  });


  /* ==================== Reader Floating Selection Popover ==================== */
  const hideSelectionPopover = () => {
    document.getElementById('selection-popover')?.classList.add('hidden');
  };

  const paperSheet = document.getElementById('paper-sheet');
  paperSheet?.addEventListener('mouseup', () => {
    setTimeout(() => {
      const sel = window.getSelection();
      const text = (sel ? sel.toString() : '').trim();
      const vocabOn = !!plugins.vocab;
      if (!text || !sel.rangeCount || Array.from(text).length>5000) {
        hideSelectionPopover();
        return;
      }
      const anchorEl = sel.anchorNode?.nodeType === 1 ? sel.anchorNode : sel.anchorNode?.parentElement;
      if (!anchorEl || !paperSheet.contains(anchorEl) || !paperSheet.contains(sel.focusNode) || anchorEl.closest('textarea, button')) {
        hideSelectionPopover();
        return;
      }
      const row = anchorEl.closest('.block-row');
      const blockOrig = row?.querySelector('.block-orig')?.innerText?.trim() || '';
      const blockZh = row?.querySelector('.block-zh')?.innerText?.trim() || '';
      state.lastSelectionCtx = { text, blockOrig, blockZh };

      const pop = document.getElementById('selection-popover');
      const btnVocab = document.getElementById('btn-sel-add-vocab');
      const sep = document.getElementById('sel-pop-sep');
      const brief=Array.from(text).length<=500;
      const ask=brief && !!plugins.assistant;
      if (btnVocab) btnVocab.classList.toggle('hidden', !vocabOn || !brief);
      if (sep) sep.classList.toggle('hidden', !vocabOn || !brief);
      document.getElementById('btn-sel-ask-ai').classList.toggle('hidden',!ask);
      document.getElementById('sel-translate-sep').classList.toggle('hidden',!ask);
      document.getElementById('btn-sel-translate').title=canTranslate()
        ? '仅将选中文字交给'+activeModelDisplay().agent+'，不修改译稿' : '设置翻译服务';

      const rect = sel.getRangeAt(0).getBoundingClientRect();
      pop.classList.remove('hidden');
      const margin=pop.offsetWidth/2+10;
      const x = Math.min(window.innerWidth - margin, Math.max(margin, rect.left + rect.width / 2));
      const y = Math.max(54, rect.top - 10);
      pop.style.left = `${x}px`;
      pop.style.top = `${y}px`;
      quickTranslation.anchor(rect);
    }, 10);
  });

  document.addEventListener('mousedown', (e) => {
    if (!e.target.closest('#selection-popover')) {
      hideSelectionPopover();
    }
  });
  document.getElementById('blocks-scroll')?.addEventListener('scroll', hideSelectionPopover);

  document.getElementById('btn-sel-ask-ai')?.addEventListener('click', async () => {
    const ctx = state.lastSelectionCtx;
    hideSelectionPopover();
    window.getSelection()?.removeAllRanges();
    if (!ctx?.text) return;
    plugins.assistant?.show(ctx.text);
  });

  document.getElementById('btn-sel-add-vocab')?.addEventListener('click', async () => {
    const ctx = state.lastSelectionCtx;
    hideSelectionPopover();
    window.getSelection()?.removeAllRanges();
    if (!ctx?.text) return;
    await plugins.vocab?.add(ctx.text, ctx);
  });

  // Book actions
  document.getElementById('inp-book-title-zh').addEventListener('change', async (e) => {
    if (reader.reading() || !state.activeBook) return;
    try {
      const res = await api('/api/books/update-meta', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ bookId: state.activeBook.id, titleZh: e.target.value })
      });
      if (rememberBook(res.book)) renderBookHeader();
      renderSidebar();
      showToast('书名已更新');
    } catch (err) { showToast(err.message); }
  });

  document.getElementById('inp-chap-title-zh').addEventListener('change', async e => {
    if (reader.reading() || !state.activeBook || !state.activeChapter) return;
    const chapterNum = state.activeChapterNum;
    try {
      const res = await api('/api/blocks/save', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          bookId: state.activeBook.id, chapterNum, titleZh: e.target.value,
          parseRevision: state.activeBook.parseRevision || ''
        })
      });
      if (!rememberBook(res.book)) return;
      if (state.activeChapterNum === chapterNum && state.activeChapter) {
        state.activeChapter.titleZh = res.chapter.titleZh;
        updateMasthead(res.chapter);
      }
      renderChapterList();
      showToast('章节标题已更新');
    } catch (err) { showToast(err.message); }
  });
  document.getElementById('btn-retry-failed').onclick=async event=>{
    const book=state.activeBook;
    if (!book || state.jobStatus?.running) return;
    if (!canTranslate()) return setupTranslation();
    const button=event.currentTarget;
    button.disabled=true;
    try {
      const res=await api('/api/translate/start',{
        method:'POST',headers:{'Content-Type':'application/json'},
        body:JSON.stringify({bookId:book.id,chapterNum:0,failedOnly:true,parseRevision:book.parseRevision || ''})
      });
      applyJobReply(res.jobStatus);
      if (!res.jobStatus.running) showToast(res.jobStatus.message);
    } catch(err) {showToast(err.message);}
    finally {button.disabled=false;}
  };

  document.getElementById('btn-translate-book').addEventListener('click', async () => {
    if (!state.activeBook) return;
    const isRunning = state.jobStatus?.running && state.jobStatus?.bookId === state.activeBook.id;
    if (isRunning) {
      const res = await api('/api/translate/stop', { method: 'POST' });
      applyJobReply(res.jobStatus);
      return;
    }
    if (!canTranslate()) return setupTranslation();
    const force = state.activeBook.totalBlocks > 0 && state.activeBook.translatedCount >= state.activeBook.totalBlocks;
    if (force && !confirmRepeat('全书')) return;
    try {
      const res = await api('/api/translate/start', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ bookId: state.activeBook.id, chapterNum: 0, force, parseRevision: state.activeBook.parseRevision || '' })
      });
      applyJobReply(res.jobStatus);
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
    applyJobReply(res.jobStatus);
  });

  document.getElementById('btn-translate-chapter').addEventListener('click', async () => {
    if (!state.activeBook || !state.activeChapter) return;
    const chapterNum = state.activeChapterNum;
    if (!canTranslate()) return setupTranslation();
    const csum = state.activeBook.chapters.find((c) => c.number === chapterNum);
    const force = Boolean(csum && csum.totalBlocks > 0 && csum.translatedCount >= csum.totalBlocks);
    if (force && !confirmRepeat('本章')) return;
    try {
      const res = await api('/api/translate/start', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ bookId: state.activeBook.id, chapterNum, force, parseRevision: state.activeBook.parseRevision || '' })
      });
      applyJobReply(res.jobStatus);
      showToast(res.jobStatus.running ? `已启动第 ${chapterNum} 章翻译` : res.jobStatus.message);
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
      if (rememberBook(res.book)) renderBookHeader();
      renderSidebar();
      showToast('已启动 PaddleOCR-VL 云端版面识别');
    } catch (err) {
      showToast(err.message);
      openSettings('general');
    }
  });

  // Glossary drawer
  let glossarySources = [];
  const refreshGlossaryDrawerContent = () => {
    if (!state.activeBook) return;
    const list = state.activeBook.glossary || [];
    glossarySources = list.map(g => g.source);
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
    btn.textContent = '正在扫描全书提取…';
    try {
      const res = await api('/api/glossary/extract', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ bookId: state.activeBook.id })
      });
      if (!res.book || !rememberBook(res.book)) return;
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
        body: JSON.stringify({ bookId: state.activeBook.id, rawText: combined, baseSources: glossarySources })
      });
      if (!rememberBook(res.book)) return;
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
        body: JSON.stringify({ bookId: state.activeBook.id, rawText, baseSources: glossarySources })
      });
      if (!rememberBook(res.book)) return;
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
    if (!state.activeBook || !canLeaveChapter()) return;
    const title = state.activeBook.titleZh || state.activeBook.titleOrig;
    if (!window.confirm(`确定移除《${title}》的书库副本、阅读记录、本书伴读记录、校正、译文和备份吗？外部原文件和其他书的对话保留。`)) return;
    try {
      const bookId = state.activeBook.id;
      const res = await api('/api/books/delete', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ bookId, clearChat: true })
      });
      reader.forget(bookId);
      state.books = res.books || [];
      if (state.activeBookId !== bookId) renderSidebar();
      else if (state.books.length > 0) await selectBook(state.books[0].id);
      else showLibrary();
      showToast(res.warning || '已移除书籍');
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
      // Escape closes only the active drawer, even if that restores a dialog.
      if (document.querySelector('.drawer:not(.hidden)')) e.preventDefault();
      closeAllDrawers();
      document.getElementById('img-lightbox').classList.add('hidden');
    }
  });
  postHostDiag({ type: 'ui_ready', width: window.innerWidth, height: window.innerHeight, books: state.books.length,
    blocks: state.activeChapter?.blocks?.length || 0, workspace:document.documentElement.dataset.workspace,
    catalogUI:!!document.getElementById('zlibrary-search'),
    readerRows:document.querySelectorAll('#paper-sheet .read-row').length });
}

init().catch(err => {
  const warning = document.getElementById('library-warning');
  warning.textContent = '书库加载失败，点击重试';
  warning.title = err.message;
  warning.classList.remove('hidden');
  warning.onclick = () => location.reload();
  showToast(err.message);
  postHostDiag({ type: 'js_rejection', message: err.message });
});
