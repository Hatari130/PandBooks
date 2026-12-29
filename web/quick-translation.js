// An ephemeral text preview. It never saves to the manuscript or the clipboard
// unless the reader explicitly asks for a copy.
export function createQuickTranslation({state,api,canTranslate,setupTranslation,activeModelDisplay,showToast}) {
  const $=id=>document.getElementById(id);
  const panel=$('quick-translation'), content=$('quick-text'), copy=$('quick-copy');
  const launch=$('btn-sel-translate'), settings=$('quick-settings');
  let controller=null, bounds=null;

  function close() {
    controller?.abort();
    controller=null;
    panel.classList.add('hidden');
    content.textContent='';
    $('selection-popover').classList.add('hidden');
  }
  function place() {
    if (!bounds) return;
    const x=Math.min(innerWidth-panel.offsetWidth-14,Math.max(14,bounds.left+bounds.width/2-panel.offsetWidth/2));
    const h=panel.offsetHeight;
    const y=bounds.bottom+12+h<innerHeight-12 ? bounds.bottom+12 : Math.max(12,bounds.top-h-12);
    panel.style.left=x+'px';
    panel.style.top=y+'px';
  }
  launch.onmousedown=e=>e.preventDefault();
  launch.onclick=async()=>{
    const text=state.lastSelectionCtx?.text;
    close();
    if (!text) return;
    if (!canTranslate()) return setupTranslation();
    const task=controller=new AbortController();
    $('quick-service').textContent=activeModelDisplay().agent+' → '+state.settings.targetLang;
    content.textContent='正在翻译…';
    content.dataset.error='false';
    copy.hidden=settings.hidden=true;
    panel.classList.remove('hidden');
    place();
    try {
      const res=await api('/api/translate/selection',{method:'POST',headers:{'Content-Type':'application/json'},
        body:JSON.stringify({text}),signal:task.signal});
      if (task!==controller) return;
      content.textContent=res.text;
      copy.hidden=false;
      place();
    } catch(err) {
      if (task!==controller) return;
      content.dataset.error='true';
      content.textContent=err.message;
      settings.hidden=false;
      place();
    }
  };
  $('quick-close').onclick=close;
  settings.onclick=()=>{close();setupTranslation();};
  copy.onclick=async()=>{
    try {await navigator.clipboard.writeText(content.textContent);showToast('已复制译文');}
    catch {showToast('请选中译文后按 Ctrl + C 复制');}
  };
  document.addEventListener('mousedown',e=>{
    if (!e.target.closest('#quick-translation,#selection-popover')) close();
  });
  window.addEventListener('keydown',e=>{if(e.key==='Escape') close();});
  window.addEventListener('resize',close);
  $('blocks-scroll').addEventListener('scroll',close,{passive:true});
  return {close,anchor(rect){bounds=rect;}};
}
