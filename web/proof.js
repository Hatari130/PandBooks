// Source pages stay out of the reading surface. Render just one for comparison
// and free the PDF worker as soon as the dialog closes.
export function createProof({state,api,showToast,getPdfJs,rememberBook,loadChapter,renderSidebar,renderBookHeader,renderChapterList}) {
  const $=id=>document.getElementById(id);
  const dialog=$('source-dialog'), input=$('proof-text'), canvas=$('source-canvas');
  const nav=$('source-page'), msg=$('source-message'), save=$('proof-save');
  let model=null, drawing=null, request=0;

  // Keep the scan intact. These marks are positioned relative to the page,
  // including when a sentence spans two physical pages or both halves of a spread.
  function locate(n) {
    const box=$('source-highlights'), view=$('source-view');
    box.replaceChildren();
    for (const r of model?.blk?.sourceRects || []) {
      if (r.page!==n) continue;
      const mark=document.createElement('span');
      mark.style.left=r.left/100+'%';
      mark.style.top=r.top/100+'%';
      mark.style.width=(r.right-r.left)/100+'%';
      mark.style.height=(r.bottom-r.top)/100+'%';
      box.append(mark);
    }
    const target=box.firstElementChild;
    view.scrollTop=target ? target.offsetTop-Math.max(35,(view.clientHeight-target.offsetHeight)*.4) : 0;
    view.scrollLeft=target ? target.offsetLeft-Math.max(20,(view.clientWidth-target.offsetWidth)/2) : 0;
  }

  async function draw(n) {
    const token=++request;
    const current=model;
    if (!current?.pdf) return;
    n=Math.max(1,Math.min(current.pdf.numPages,Math.floor(Number(n))||1));
    nav.value=String(n);
    nav.max=String(current.pdf.numPages);
    $('source-total').textContent='/ '+current.pdf.numPages;
    $('source-prev').disabled=n<=1;
    $('source-next').disabled=n>=current.pdf.numPages;
    const prev=drawing;
    drawing=null;
    if (prev) {
      prev.cancel();
      await prev.promise.catch(()=>{});
    }
    if (token!==request) return;
    msg.textContent='正在载入原页…';
    $('source-highlights').replaceChildren();
    canvas.hidden=true;
    try {
      const page=await current.pdf.getPage(n);
      if (token!==request) return;
      const base=page.getViewport({scale:1});
      const viewport=page.getViewport({scale:Math.min(1700/base.width,2300/base.height)});
      canvas.width=Math.ceil(viewport.width);
      canvas.height=Math.ceil(viewport.height);
      drawing=page.render({canvasContext:canvas.getContext('2d'),viewport});
      await drawing.promise;
      page.cleanup?.();
      if (token!==request) return;
      drawing=null;
      canvas.hidden=false;
      msg.textContent='';
      locate(n);
    } catch(err) {
      if (token===request) msg.textContent='无法加载原页 · '+err.message;
    }
  }

  async function open(blockId, title=false) {
    const book=state.activeBook, ch=state.activeChapter;
    if (!book || dialog.open) return;
    const blk=title ? {orig:ch.titleOrig, extracted:ch.extractedTitle, zh:ch.titleZh, sourcePage:ch.startPage}
      : state.blockIndex.get(blockId);
    const isPDF=book.sourceFormat==='pdf';
    if (!isPDF && !blk) return;
    const current={book,ch,blk,title};
    model=current;
    dialog.classList.toggle('without-pdf',!isPDF);
    dialog.classList.toggle('without-edit',!blk);
    $('source-title').textContent=isPDF?'对照 PDF 原页':'校正原文';
    dialog.querySelector('.proof-heading').textContent=title?'校正章名':'原文校正';
    input.setAttribute('aria-label',title?'校正章名':'校正原文');
    const page=blk?.sourcePage || ch?.startPage || 1;
    const range=blk?.sourceEnd>page?'这段文字跨第 '+page+'–'+blk.sourceEnd+' 页。':'';
    $('proof-note').textContent=range+(blk?.zh?'已存在译文，校正后请复核对应译文。':'校正会保留在书库中，源文件不变。');
    input.value=blk?.orig||'';
    $('proof-revert').hidden=!blk?.extracted;
    save.disabled=false;
    $('source-sheet').classList.remove('zoomed');
    $('source-highlights').replaceChildren();
    canvas.hidden=true;
    msg.textContent='正在载入原页…';
    nav.value=String(page);
    dialog.showModal();
    if (!isPDF) { input.focus(); return; }
    try {
      const lib=await getPdfJs();
      if (model!==current) return;
      current.task=lib.getDocument({url:'/api/books/source?id='+encodeURIComponent(book.id)});
      current.pdf=await current.task.promise;
      if (model===current) await draw(page);
    } catch(err) {
      if (model===current) msg.textContent='无法加载原页 · '+err.message;
    }
  }

  function close() {
    if (save.disabled) return;
    if (model?.blk && input.value!==model.blk.orig && !window.confirm('放弃尚未保存的原文校正？')) return;
    dialog.close();
  }

  async function submit() {
    if (!model?.blk || save.disabled) return;
    const {book,ch,blk,title}=model;
    if (input.value.trim()===blk.orig) {dialog.close();return;}
    if (!input.value.trim()) {$('proof-note').textContent='校正后的原文不能为空。';return;}
    save.disabled=true;
    try {
      const res=await api('/api/reader/correct',{method:'POST',headers:{'Content-Type':'application/json'},
        body:JSON.stringify({bookId:book.id,chapter:ch.number,block:blk.id,original:blk.orig,
          text:input.value,title,parseRevision:book.parseRevision||''})});
      dialog.close();
      rememberBook(res.book);
      if (state.activeBookId!==book.id||state.activeChapterNum!==ch.number) return;
      await loadChapter(ch.number,true);
      renderBookHeader();
      renderChapterList();
      renderSidebar();
      showToast(title?'章名已校正':'原文校正已保存');
    } catch(err) {
      $('proof-note').textContent=err.message;
    } finally {
      save.disabled=false;
    }
  }
  $('source-close').onclick=close;
  dialog.addEventListener('cancel',e=>{ e.preventDefault();close(); });
  dialog.addEventListener('close',async()=>{
    const current=model, render=drawing;
    model=null;
    request++;
    render?.cancel();
    drawing=null;
    canvas.width=canvas.height=1;
    input.value='';
    // A quick title correction may close the dialog before PDF.js has
    // finished starting its worker. Finish that handshake before destroying
    // the task, or its pending message can reject after the next open.
    if (render) await render.promise.catch(()=>{});
    if (current?.task) {
      await current.task.promise.catch(()=>{});
      await current.task.destroy().catch(()=>{});
    }
  });
  nav.onchange=()=>draw(nav.value);
  nav.onkeydown=e=>{if(e.key==='Enter')nav.blur();};
  $('source-prev').onclick=()=>draw(Number(nav.value)-1);
  $('source-next').onclick=()=>draw(Number(nav.value)+1);
  canvas.onclick=e=>{
    const box=canvas.getBoundingClientRect(), view=$('source-view');
    const x=e.offsetX/box.width, y=e.offsetY/box.height;
    $('source-sheet').classList.toggle('zoomed');
    view.scrollTop+=canvas.clientHeight*y-e.offsetY;
    view.scrollLeft+=canvas.clientWidth*x-e.offsetX;
  };
  $('proof-revert').onclick=()=>{input.value=model.blk.extracted||model.blk.orig; input.focus();};
  input.onkeydown=e=>{if(e.ctrlKey && e.key==='Enter')submit();};
  save.onclick=submit;
  return {open};
}
