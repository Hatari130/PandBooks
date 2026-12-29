// Hold the file only until this dialog is confirmed. A new book always
// starts with local processing and its own layout choice.
const $ = id => document.getElementById(id);
const panelOpen = () => document.querySelector('dialog[open], .drawer:not(.hidden)');

export function createBookImport({state, canImport, importFile, openSettings, showToast, fmtMB}) {
  const file = $('file-input'), overlay = $('global-drop-overlay');
  const dialog = $('pdf-import-dialog'), form = $('pdf-import-form');
  const method = form.elements.namedItem('method');
  const split = $('chk-spread-split');
  const addButtons = [$('dropzone'), $('btn-new-book')];
  let pendingPdf = null;
  let busy = false;
  let dragDepth = 0;

  function error(message) {
    $('import-error').hidden = !message || !!state.activeBookId;
    $('import-error').textContent = message || '';
    if (message && state.activeBookId) showToast(message);
  }

  function available() {
    if (busy) showToast('正在添加书籍，请稍后再试');
    else if (!pendingPdf && !panelOpen()) return canImport();
    return false;
  }

  function choose() {
    if (available()) file.click();
  }

  async function start(book, options) {
    busy = true;
    addButtons.forEach(button => button.disabled = true);
    $('upload-progress-box').setAttribute('aria-busy', 'true');
    try {
      await importFile(book, options);
    } catch (err) {
      error(err.message);
    } finally {
      busy = false;
      addButtons.forEach(button => button.disabled = false);
      $('upload-progress-box').removeAttribute('aria-busy');
    }
  }

  function updateOptions() {
    const cloud = method.value === 'paddle_ocr';
    const needsToken = cloud && !state.settings.paddleToken?.trim();
    $('pdf-spread').hidden = cloud;
    $('configure-ocr').hidden = !cloud;
    $('pdf-confirm').disabled = needsToken;
    $('pdf-confirm').textContent = cloud ? '确认上传…' : '添加到书架';
    $('import-mode-note').textContent = !cloud ? '仅在本机处理，原文件不变。'
      : needsToken ? '上传整本 PDF 前，请先设置云端 OCR 令牌。'
      : '整本 PDF 将上传到云端，提交前会再次确认。';
  }

  function accept(files) {
    if (!files?.length || !available()) return;
    error('');
    if (files.length > 1) return error('请一次选择一本书，本次未添加任何文件。');
    const book = files[0];
    if (!/\.(pdf|epub)$/i.test(book.name)) return error('请选择 PDF 或 EPUB 文件。');
    if (!book.size || book.size > 300*1024*1024) return error('文件为空或超过 300 MB，请检查原书。');
    if (/\.epub$/i.test(book.name)) return start(book);

    pendingPdf = book;
    form.reset();
    $('pdf-file-name').textContent = book.name;
    $('pdf-file-name').title = book.name;
    $('pdf-file-size').textContent = fmtMB(book.size);
    updateOptions();
    dialog.showModal();
  }

  function dismiss() {
    pendingPdf = null;
    dialog.close();
    $('pdf-file-name').textContent = '';
    $('pdf-file-name').removeAttribute('title');
    $('pdf-file-size').textContent = '';
  }

  function resetDrag() {
    dragDepth = 0;
    overlay.classList.add('hidden');
  }

  function bind() {
    addButtons.forEach(button => button.onclick = choose);
    file.onchange = () => {
      const selected = Array.from(file.files);
      file.value = '';
      accept(selected);
    };
    form.onchange = updateOptions;
    form.onsubmit = e => {
      e.preventDefault();
      if (!pendingPdf || busy || $('pdf-confirm').disabled) return;
      const extractMode = method.value;
      const cloud = extractMode === 'paddle_ocr';
      if (cloud && !window.confirm('将这本 PDF 提交给 PaddleOCR 云端识别？希望文件留在本机时，请选择本机自动或中文扫描重排。')) return;
      const book = pendingPdf;
      const spreadSplit = !cloud && split.checked;
      dismiss();
      start(book, {extractMode, spreadSplit});
    };
    $('pdf-close').onclick = $('pdf-cancel').onclick = dismiss;
    dialog.oncancel = e => {
      e.preventDefault();
      dismiss();
    };
    $('configure-ocr').onclick = () => {
      // The modal would otherwise make the settings drawer inert. Keep the
      // pending file across Save, Cancel and Escape without starting an upload.
      dialog.close();
      openSettings('general');
      $('set-paddle-token').focus();
      $('settings-drawer').addEventListener('drawerclose', () => {
        updateOptions();
        dialog.showModal();
        if ($('pdf-confirm').disabled) $('configure-ocr').focus();
      }, {once:true});
    };
    window.addEventListener('keydown', e => {
      if (e.ctrlKey && !e.altKey && !e.shiftKey && e.key.toLowerCase() === 'o') {
        e.preventDefault();
        if (!e.repeat && !e.isComposing) choose();
      }
      if (e.key === 'Escape') resetDrag();
    });
    window.addEventListener('dragenter', e => {
      if (!e.dataTransfer?.types?.includes('Files')) return;
      e.preventDefault();
      if (!busy && !panelOpen() && !dragDepth++) overlay.classList.remove('hidden');
    });
    window.addEventListener('dragover', e => {
      if (!e.dataTransfer?.types?.includes('Files')) return;
      e.preventDefault();
      e.dataTransfer.dropEffect = busy || panelOpen() ? 'none' : 'copy';
    });
    window.addEventListener('dragleave', () => {
      if (--dragDepth <= 0) resetDrag();
    });
    window.addEventListener('blur', resetDrag);
    window.addEventListener('dragend', resetDrag);
    window.addEventListener('drop', e => {
      if (!e.dataTransfer?.types?.includes('Files')) return;
      e.preventDefault();
      resetDrag();
      if (panelOpen()) return showToast('请先关闭当前面板再添加书籍');
      accept(e.dataTransfer.files);
    });
  }
  return {bind, error};
}
