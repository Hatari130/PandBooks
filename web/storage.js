const $ = id => document.getElementById(id);

export function space(value) {
  if (!value) return '0 B';
  const unit=Math.min(4,Math.floor(Math.log(value)/Math.log(1024)));
  const amount=value/1024**unit;
  return Number(amount.toFixed(unit && amount<100 ? 1 : 0))+' '+['B','KB','MB','GB','TB'][unit];
}

// Reading and AI configuration do not trigger a full disk usage walk.
// A slow response must never replace a completed migration or a new plan.
export function createStoragePane({state,api,showToast}) {
  const refreshButton=$('storage-refresh'), plan=$('cache-plan');
  let epoch=0;
  function draw(info) {
    const mode=$('storage-mode-badge');
    mode.textContent=({portable:'便携目录',custom:'自定义目录',default:'用户目录'})[info.mode] || '书库';
    mode.classList.toggle('is-portable', info.mode==='portable');
    $('storage-path-text').textContent=info.dataDir;
    const sections={
      sources:info.sourcesBytes, text:Math.max(0,info.booksBytes-info.sourcesBytes),
      plugins:info.pluginsBytes+info.pluginDataBytes, exports:info.exportsBytes
    };
    const total=Object.values(sections).reduce((n,v)=>n+v,0);
    $('storage-size-text').textContent=info.bookCount+' 本书 · 占用 '+space(total);
    for (const [id,size] of Object.entries(sections)) {
      $('size-'+id).textContent=space(size);
      $('usage-'+id).style.width=(total ? 100*size/total : 0)+'%';
    }
    const clean=info.readerCacheBytes+info.catalogCacheBytes;
    $('cache-size').textContent=space(clean);
    plan.textContent=info.cacheQueued?'取消清理':'下次启动清理';
    plan.disabled=!clean && !info.cacheQueued;
    $('cache-status').textContent=info.cacheQueued
      ? '已安排下次启动清理，不影响书籍、登录状态和设置。'
      : '启动时超过 '+space(info.cacheLimitBytes)+' 会自动清理。保留书籍、登录状态和设置。';
    const details=$('storage-breakdown');
    details.replaceChildren();
    for (const [title,value,path] of [
      ['阅读器', space(info.webViewBytes)+' · 可清 '+space(info.readerCacheBytes),info.webViewDir],
      ['Z-Library',space(info.catalogBytes)+' · 可清 '+space(info.catalogCacheBytes),info.catalogDir],
      ['插件文件',space(info.pluginsBytes), info.dataDir+'\\plugins'],
      ['生词与对话等记录',space(info.pluginDataBytes),info.dataDir+'\\plugins-data'],
      ['命令行临时文件',space(info.cliWorkspaceBytes)+' · 任务结束后移除',info.cliWorkspaceDir]
    ]) {
      const item=document.createElement('div'), label=document.createElement('b');
      const amount=document.createElement('span'), pathEl=document.createElement('small');
      label.textContent=title;
      amount.textContent=value;
      pathEl.textContent=path;
      item.append(label,amount,pathEl);
      details.append(item);
    }
    const exp=$('set-exports-dir');
    if (!exp.value) exp.placeholder=info.externalExports?'留空后保存，随书库导出':info.exportsDir;
    $('exports-location').textContent=info.externalExports
      ? '当前使用单独的导出目录。它不随书库迁移，也不计入用量。'
      : '默认随书库迁移。另选位置后，导出的文件会留在所选目录。';
  }
  function update(info) {
    epoch++;
    state.storage=info;
    draw(info);
    refreshButton.disabled=false;
  }
  async function refresh() {
    const ticket=++epoch;
    refreshButton.disabled=true;
    try {
      const {storage}=await api('/api/storage/info');
      if (ticket===epoch) update(storage);
    } catch (e) {
      if (ticket!==epoch) return;
      refreshButton.disabled=false;
      $('storage-size-text').textContent='无法统计用量，请刷新。';
      showToast(e.message);
    }
  }
  refreshButton.onclick=refresh;
  plan.onclick=async () => {
    if (!state.storage) return;
    epoch++;
    plan.disabled=refreshButton.disabled=true;
    try {
      const {cacheQueued}=await api('/api/storage/cache',{
        method:'POST',headers:{'Content-Type':'application/json','X-PandBooks-Action':'cache-plan'},
        body:JSON.stringify({enabled:!state.storage.cacheQueued})
      });
      state.storage.cacheQueued=cacheQueued;
      showToast(cacheQueued?'已安排下次启动清理缓存':'已取消本次清理');
    } catch (e) { showToast(e.message); }
    finally { update(state.storage); }
  };
  return {update,refresh};
}
