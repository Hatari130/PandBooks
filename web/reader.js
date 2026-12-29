import { createProof } from './proof.js';
import { defaults, bookViews, languageCode, viewLabels, readingStyle, readingProgress, progressPercent, resolveChapter, resolveBlock } from './reader-state.js';

const $ = id => document.getElementById(id);
const root = document.documentElement;
const reducedMotion = () => root.dataset.eink === 'true' || matchMedia('(prefers-reduced-motion: reduce)').matches;
const percent = n => progressPercent(n)+'%';
const short = s => Array.from(s||'').slice(0,42).join('');

export function createReader(app) {
  const { state, api, esc, showToast, renderBlocks, renderBookHeader, renderChapterList, renderSidebar, loadChapter } = app;
  const proof=createProof(app);
  const scroll=$('blocks-scroll'), sheet=$('paper-sheet'), rail=$('chapter-rail');
  const styleBox=$('reader-style');
  let history={}, style=readingStyle(), revision='', activeId='', timer, layoutFrame, restoring=null;
  let findTimer, findController, tab='contents', layoutAnchor=null;
  let views=bookViews();
  const reading=()=>views.workspace==='read';
  const findScope=()=>state.readerView==='bilingual'?'原文和译文':state.readerView==='zh_focus'?'当前显示的正文':'全书原文';
  const record=()=>history[activeId];
  const ready=()=>state.activeBookId===activeId && state.activeChapter && state.activeBook?.parseRevision===revision;
  const rows=()=>sheet.querySelectorAll('.block-row');

  function position() {
    if (!ready()) return null;
    const ch=state.activeChapter;
    const y=scroll.getBoundingClientRect().top+18;
    const list=rows();
    let lo=0,hi=list.length;
    while(lo<hi) {
      const i=(lo+hi)>>1;
      if (list[i].getBoundingClientRect().bottom<y) lo=i+1;
      else hi=i;
    }
    const row=list[Math.min(lo,list.length-1)];
    const rect=row?.getBoundingClientRect();
    const block=row?.id.slice(4)||'';
    const info=state.blockIndex.get(block);
    const max=scroll.scrollHeight-scroll.clientHeight;
    const factor=max>2 ? scroll.scrollTop/max : 0;
    const progress=readingProgress(state.activeBook,ch.number,factor);
    return {
      chapter:ch.number,
      block:scroll.scrollTop>4 ? block : '',
      fraction:rect && rect.height && scroll.scrollTop>4 ? Math.min(1,Math.max(0,(y-rect.top)/rect.height)) : 0,
      anchor:short(info?.orig),
      page:info?.sourcePage||ch.startPage||0,
      progress:Math.round(progress*1e5)/1e5
    };
  }

  function restore(pos) {
    if (!pos || !state.activeChapter) return;
    const b=resolveBlock(state.activeChapter.blocks,pos);
    const row=b && $('blk-'+b.id);
    if (!row) {scroll.scrollTop=0;return;}
    const rect=row.getBoundingClientRect();
    scroll.scrollTop+=rect.top-scroll.getBoundingClientRect().top-18+(pos.fraction||0)*rect.height;
  }

  function refresh(pos=position()) {
    if (!pos || !record()) return;
    const book=state.activeBook;
    const active=record().bookmarks.some(m=>samePlace(m,pos));
    $('btn-bookmark').setAttribute('aria-pressed',String(active));
    $('btn-bookmark').querySelector('span').textContent=active?'已标记':'书签';
    $('btn-prev-chapter').disabled=pos.chapter<=1;
    $('btn-next-chapter').disabled=pos.chapter>=book.chapters.length;
    const pct=percent(pos.progress);
    const page=pos.page && book.pageCount ? '  ·  原书第 '+pos.page+' 页' : '';
    $('reader-location').textContent='第 '+pos.chapter+' / '+book.chapters.length+' 章'+page+'  ·  '+pct;
    $('reader-progress').style.width=pct;
    const entry=document.querySelector('[data-book-id="'+CSS.escape(activeId)+'"]');
    if (entry && reading() && book.parseStatus==='ready') {
      entry.querySelector('.book-item-sub').textContent=shelfText(book,pos);
      entry.querySelector('.progress-fill').style.width=pct;
    }
  }

  function save(keepalive=false) {
    clearTimeout(timer);
    const pos=position(), rec=record();
    if (!rec || !pos || restoring) return;
    rec.position=pos;
    rec.updated=Math.max(Date.now(),(rec.updated||0)+1);
    rec.style={...style};
    // Preserve backwards compatibility with the earlier single-field record.
    rec.mode=reading()?'read':views.translate;
    rec.readView=views.read;
    rec.translateView=views.translate;
    const body=JSON.stringify({bookId:activeId,parseRevision:revision||'',record:rec});
    api('/api/reader/record',{method:'POST',headers:{'Content-Type':'application/json'},body,
      keepalive:keepalive && body.length<16000}).catch(err=>{
      if (!keepalive && record()===rec) showToast('阅读记录未保存 · '+err.message);
    });
  }
  function schedule() {
    if (!ready() || restoring) return;
    if (!layoutFrame) layoutFrame=requestAnimationFrame(()=>{layoutFrame=0;refresh();});
    clearTimeout(timer);
    timer=setTimeout(save,450);
  }
  function shelfText(book, pos=history[book.id]?.position) {
    const chapters=book.chapters?.length||0;
    const kind=book.extractMode==='scan_local'?'扫描重排':book.sourceFormat==='epub'?'EPUB':'PDF';
    return chapters+' 章 · '+(pos && (pos.progress>0 || pos.chapter>1) ? '读至 '+percent(pos.progress) : kind);
  }
  function init(records) {
    history=records||{};
    const recent=state.books.filter(b=>history[b.id]?.updated).sort((a,b)=>history[b.id].updated-history[a.id].updated);
    if (recent[0]) style=readingStyle(history[recent[0].id].style);
    return recent[0]?.id;
  }
  function begin(book) {
    activeId=book.id;
    revision=book.parseRevision;
    const rec=history[book.id] ||= {bookmarks:[],mode:'read'};
    if (!Array.isArray(rec.bookmarks)) rec.bookmarks=[];
    style=readingStyle(rec.style||style);
    views=bookViews(rec);
    state.readerView=views[views.workspace];
    restoring=rec.position||null;
    setTab('contents');
    applyMode();
    return resolveChapter(book,restoring);
  }
  function leave() {
    save();
    activeId='';
    restoring=null;
    layoutAnchor=null;
    clearTimeout(timer);
    setTab('contents');
    closeStyle();
    setFocus(false);
    root.dataset.workspace='library';
  }
  function chapterReady() {
    if (!state.activeBook || state.activeBookId!==activeId) return;
    revision=state.activeBook.parseRevision;
    layoutAnchor=null;
    if (restoring) {
      restore(restoring);
      restoring=null;
    }
    refresh();
    schedule();
  }
  function setFocus(on) {
    if (document.body.classList.contains('reading-focus')===on) return;
    const pos=position();
    document.body.classList.toggle('reading-focus',on);
    $('btn-reader-focus').textContent=on?'退出专注':'专注';
    restore(pos);
    schedule();
  }
  // Save the visible passage before either side panel animates. Scroll
  // offsets alone point at a different paragraph after line rewrapping.
  function anchorLayout(el,change) {
    const pos=layoutAnchor || position();
    change();
    if (!pos) return;
    layoutAnchor=pos;
    const finish=()=>{
      if (layoutAnchor!==pos || !ready()) return;
      layoutAnchor=null;
      restore(pos);
      schedule();
    };
    const animations=el?.getAnimations() || [];
    if (animations.length) Promise.allSettled(animations.map(a=>a.finished)).then(finish);
    else finish();
  }
  function updateLabels() {
    const labels=viewLabels(state.activeBook?.sourceLang,state.settings?.targetLang);
    state.translationLang=languageCode(state.settings?.targetLang || '简体中文');
    for (const b of $('reader-mode-seg').querySelectorAll('[data-rmode]')) {
      const label=labels[b.dataset.rmode];
      if (b.textContent!==label) b.textContent=label;
      setPressed(b,b.dataset.rmode===state.readerView);
    }
    const scope='查找'+findScope();
    $('reader-query').placeholder=scope;
    $('reader-query').setAttribute('aria-label',scope);
    $('btn-find').title=scope+' (Ctrl+F)';
  }
  function setPressed(button,on) {
    button.classList.toggle('is-active',on);
    button.setAttribute('aria-pressed',String(on));
  }
  function applyMode() {
    const read=reading();
    root.dataset.workspace=views.workspace;
    sheet.lang=state.activeBook?.sourceLang||'';
    for (const b of $('workspace-seg').querySelectorAll('[data-workspace-mode]')) {
      setPressed(b,b.dataset.workspaceMode===views.workspace);
    }
    updateLabels();
    $('btn-source-page').classList.toggle('hidden',state.activeBook?.sourceFormat!=='pdf');
    $('inp-book-title-zh').readOnly=read;
    $('inp-chap-title-zh').readOnly=read;
    $('inp-book-title-zh').title=read ? state.activeBook?.titleOrig||'' : '点击拟定或修改中文书名';
    if (!read) setFocus(false);
    applyStyle();
  }
  function switchView(workspace,view) {
    if (!state.activeBook || !record() || (views.workspace===workspace && state.readerView===view)) return;
    if (state.editingBlockId) {showToast('请先保存或取消当前校订');return;}
    const pos=layoutAnchor || position();
    layoutAnchor=null;
    if (workspace!==views.workspace) setTab('contents');
    views.workspace=workspace;
    views[workspace]=view;
    state.readerView=view;
    closeStyle();
    applyMode();
    renderSidebar();
    renderBookHeader();
    renderChapterList();
    if (tab==='find') search();
    if (tab==='marks') renderMarks();
    if (state.activeChapter) {
      $('inp-chap-title-zh').value=title(state.activeChapter);
      renderBlocks();
      restore(pos);
      refresh();
      save();
    }
  }
  function title(ch) {
    return ((reading() && state.readerView==='orig_only'?'':ch.titleZh)||ch.titleOrig||'第 '+ch.number+' 章').replace(/\*\*/g,'').trim();
  }

  function applyStyle() {
    sheet.dataset.font=style.font;
    sheet.style.setProperty('--reader-size',style.size+'px');
    sheet.style.setProperty('--reader-leading',style.leading);
    sheet.style.setProperty('--reader-width',style.measure+'px');
    for (const field of ['size','leading','measure']) {
      $('read-'+field).value=style[field];
      $('read-'+field+'-value').textContent=field==='leading'?Number(style[field]).toFixed(1):style[field]+'px';
    }
    styleBox.querySelectorAll('[data-font]').forEach(b=>b.setAttribute('aria-pressed',String(b.dataset.font===style.font)));
  }
  function changeStyle(delta) {
    const pos=position();
    style=readingStyle({...style,...delta});
    applyStyle();
    const editor=sheet.querySelector('.block-editor');
    if (editor) {editor.style.height='auto';editor.style.height=Math.max(120,editor.scrollHeight+6)+'px';}
    restore(pos);
    refresh();
    schedule();
  }

  function samePlace(a,b) {
    return a.chapter===b.chapter && (a.block||'')===(b.block||'');
  }
  function setTab(name) {
    tab=name;
    clearTimeout(findTimer);
    findController?.abort();
    $('chapter-list').classList.toggle('hidden',name!=='contents');
    $('reader-marks').classList.toggle('hidden',name!=='marks');
    $('reader-find').classList.toggle('hidden',name!=='find');
    rail.querySelectorAll('[data-tab]').forEach(b=>b.classList.toggle('is-active',b.dataset.tab===name));
    $('btn-find').classList.toggle('is-active',name==='find');
    if (name==='marks') renderMarks();
    if (name==='find') {
      setFocus(false);
      if (rail.classList.contains('is-collapsed')) anchorLayout(rail,()=>rail.classList.remove('is-collapsed'));
      $('reader-query').value='';
      $('reader-hits').replaceChildren();
      $('reader-hit-count').textContent='输入关键词，搜索'+findScope();
      $('reader-query').focus();
    }
  }
  async function jump(pos,query='') {
    const book=state.activeBook;
    if (!book) return;
    const num=resolveChapter(book,pos);
    if (num!==state.activeChapterNum) await loadChapter(num);
    if (state.activeBookId!==book.id || state.activeChapter?.number!==num) return;
    restore(pos);
    const target=resolveBlock(state.activeChapter.blocks,pos);
    const node=target && $('blk-'+target.id);
    sheet.querySelectorAll('mark.reader-hit').forEach(m=>m.replaceWith(document.createTextNode(m.textContent)));
    if (node) {
      if (query) {
        const text=node.querySelector(pos.translated?'.block-zh':'.block-orig');
        if (text) {
          text.normalize();
          const walker=document.createTreeWalker(text,NodeFilter.SHOW_TEXT);
          const nodes=[];
          while(walker.nextNode()) nodes.push(walker.currentNode);
          for (const t of nodes) {
            const pos=t.data.toLowerCase().indexOf(query.toLowerCase());
            if(pos<0) continue;
            const selected=t.splitText(pos);
            selected.splitText(Math.min(query.length,selected.length));
            const mark=document.createElement('mark');
            mark.className='reader-hit';
            selected.replaceWith(mark);
            mark.appendChild(selected);
            mark.scrollIntoView({block:'center',behavior:'instant'});
            break;
          }
        }
      }
      if (!reducedMotion()) {
        node.animate?.([{backgroundColor:'var(--paper-rule)'},{backgroundColor:'transparent'}],{duration:1100});
      }
    }
    refresh();
    save();
  }
  function renderMarks() {
    const marks=record()?.bookmarks||[];
    const box=$('reader-marks');
    box.replaceChildren();
    if (!marks.length) box.innerHTML='<p class="reader-hint">还没有书签。<br>在阅读时点击上方书签，或按 Ctrl+D。</p>';
    marks.forEach((pos,i)=>{
      const row=document.createElement('div');
      row.className='reader-mark-row';
      const ch=state.activeBook.chapters[resolveChapter(state.activeBook,pos)-1];
      row.innerHTML='<button class="reader-entry" type="button"><small>'+esc(ch?title(ch):'原章节已变化')+'</small><span>'+esc(pos.anchor||'章节开头')+'</span></button><button type="button" title="移除此书签" class="remove-mark">×</button>';
      row.firstElementChild.onclick=()=>jump(pos);
      row.lastElementChild.onclick=()=>{marks.splice(i,1);save();renderMarks();refresh();};
      box.append(row);
    });
  }
  function toggleBookmark() {
    const pos=position();
    if (!pos) return;
    const marks=record().bookmarks;
    const existing=marks.findIndex(m=>samePlace(m,pos));
    if(existing>=0) marks.splice(existing,1);
    else marks.unshift(pos);
    showToast(existing>=0?'书签已移除':'已添加书签');
    if (tab==='marks') renderMarks();
    refresh(pos);
    save();
  }
  function search() {
    const term=$('reader-query').value.trim(), count=$('reader-hit-count'), box=$('reader-hits');
    clearTimeout(findTimer);
    findController?.abort();
    box.replaceChildren();
    count.textContent=term?'正在查找…':'输入关键词，搜索'+findScope();
    if (!term || !activeId) return;
    const controller=findController=new AbortController();
    const params=new URLSearchParams({bookId:activeId,q:term,view:state.readerView,revision:revision||''});
    findTimer=setTimeout(async()=>{
      try {
        const result=await api('/api/reader/search?'+params,{signal:controller.signal});
        if (controller.signal.aborted) return;
        count.textContent=result.count ? '找到 '+result.count+' 段'+(result.count>result.hits.length?' · 前 '+result.hits.length+' 段':'') : '没有找到匹配的段落';
        for (const hit of result.hits) {
          const b=document.createElement('button');
          b.type='button';
          b.className='reader-entry';
          const at=hit.text.toLowerCase().indexOf(term.toLowerCase());
          const snippet=at<0?esc(hit.text):esc(hit.text.slice(0,at))+'<mark>'+esc(hit.text.slice(at,at+term.length))+'</mark>'+esc(hit.text.slice(at+term.length));
          b.innerHTML='<small>'+esc(hit.title)+(hit.page?' · '+hit.page+' 页':'')+'</small><span>'+snippet+'</span>';
          b.onclick=()=>jump(hit,term);
          box.append(b);
        }
      } catch(err) {
        if (!controller.signal.aborted) count.textContent=err.message;
      }
    },220);
  }

  function turn(delta) {
    const n=state.activeChapterNum+delta;
    if (n>=1 && n<=state.activeBook?.chapters?.length) loadChapter(n);
  }
  function closeStyle() {
    styleBox.classList.add('hidden');
    $('btn-reader-style').setAttribute('aria-expanded','false');
  }
  function toggleStyle() {
    if (!styleBox.classList.contains('hidden')) {closeStyle();return;}
    $('btn-reader-style').setAttribute('aria-expanded','true');
    const rect=$('btn-reader-style').getBoundingClientRect();
    styleBox.classList.remove('hidden');
    styleBox.style.top=Math.min(rect.bottom+8,Math.max(8,window.innerHeight-styleBox.offsetHeight-10))+'px';
    styleBox.style.right=Math.max(10,innerWidth-rect.right)+'px';
  }
  scroll.addEventListener('scroll',schedule,{passive:true});
  window.addEventListener('pagehide',()=>save(true));
  document.addEventListener('visibilitychange',()=>{if(document.hidden)save(true);});
  window.addEventListener('resize',()=>{closeStyle();schedule();});
  for (const b of $('workspace-seg').querySelectorAll('[data-workspace-mode]')) {
    b.onclick=()=>switchView(b.dataset.workspaceMode,views[b.dataset.workspaceMode]);
  }
  for (const b of $('reader-mode-seg').querySelectorAll('[data-rmode]')) {
    b.onclick=()=>switchView(views.workspace,b.dataset.rmode);
  }
  $('btn-prev-chapter').onclick=()=>turn(-1);
  $('btn-next-chapter').onclick=()=>turn(1);
  $('btn-find').onclick=()=>setTab(tab==='find'?'contents':'find');
  $('btn-bookmark').onclick=toggleBookmark;
  $('reader-query').oninput=search;
  rail.querySelectorAll('[data-tab]').forEach(b=>b.onclick=()=>setTab(b.dataset.tab));
  $('btn-reader-style').onclick=toggleStyle;
  $('btn-style-close').onclick=toggleStyle;
  $('btn-reader-reset').onclick=()=>changeStyle(defaults);
  $('btn-reader-focus').onclick=()=>setFocus(!document.body.classList.contains('reading-focus'));
  for (const field of ['size','leading','measure']) {
    $('read-'+field).oninput=e=>changeStyle({[field]:Number(e.target.value)});
  }
  styleBox.querySelectorAll('[data-font]').forEach(b=>b.onclick=()=>changeStyle({font:b.dataset.font}));
  $('btn-source-page').onclick=()=>{
    const pos=position();
    proof.open(pos?.block || rows()[0]?.id.slice(4));
  };
  sheet.addEventListener('click',e=>{
    if (reading() && e.target.closest('[data-correct-title]')) {proof.open(null,true);return;}
    const id=e.target.closest('[data-correct]')?.dataset.correct;
    if (id && reading()) proof.open(id);
  });
  document.addEventListener('pointerdown',e=>{
    if (!e.target.closest('#reader-style,#btn-reader-style')) closeStyle();
  });
  window.addEventListener('keydown',e=>{
    if (e.key==='Escape' && !styleBox.classList.contains('hidden')) {
      closeStyle();$('btn-reader-style').focus();e.preventDefault();return;
    }
    if (!reading() || !state.activeBook || document.querySelector('dialog[open]') || e.isComposing ||
        e.target.closest('#ai-side-panel,#model-switcher-popover') ||
        !$('drawer-backdrop').classList.contains('hidden') || !$('img-lightbox').classList.contains('hidden')) return;
    if (e.key==='Escape') {
      if (tab==='find') setTab('contents');
      else setFocus(false);
      return;
    }
    if ((e.ctrlKey||e.metaKey) && e.key.toLowerCase()==='f') {
      e.preventDefault();setTab('find');return;
    }
    if (e.target.closest('input,textarea,select,[contenteditable="true"]') || e.altKey) return;
    if ((e.ctrlKey||e.metaKey)&&e.key.toLowerCase()==='d') {e.preventDefault();toggleBookmark();return;}
    if (e.ctrlKey||e.metaKey||e.shiftKey) return;
    if (e.key==='ArrowRight'||e.key==='ArrowLeft') {
      e.preventDefault();turn(e.key==='ArrowRight'?1:-1);
    } else if (e.key.toLowerCase()==='f') {
      setFocus(!document.body.classList.contains('reading-focus'));
    } else if (e.key==='PageDown'||e.key==='PageUp'||(e.key===' ' && !e.target.closest('button'))) {
      e.preventDefault();
      scroll.scrollBy({top:scroll.clientHeight*.87*(e.key==='PageUp'?-1:1),behavior:reducedMotion()?'instant':'smooth'});
    }
  });

  return {init,begin,leave,chapterReady,updateLabels,title,reading,shelfText,recordFor:b=>history[b.id],percentFor:b=>progressPercent(history[b.id]?.position?.progress),
    anchorLayout,refresh,save,position,restore,forget:id=>{delete history[id];}};
}
