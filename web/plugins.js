import { space } from './storage.js';

const $=id=>document.getElementById(id);
const assistantID='ai-assistant', vocabID='vocab-notebook';
const catalogID='z-library';
const moduleIDs=[assistantID,vocabID,catalogID];

// The host never executes a URL from plugin metadata. Only approved
// entry points are served, after rechecking the installed bytes on disk.
export function createPluginPane(host) {
  const {state,api,showToast,syncPluginChrome}=host;
  const list=$('plugins-list'), status=$('plugin-action-status');
  const active=new Map(),failed=new Set();
  let task=null;

  const find=id=>state.plugins.find(p=>p.id===id);
  function note(message='',error=false) {
    status.textContent=message;
    status.hidden=!message;
    status.dataset.error=String(error);
  }
  function activate(id,module,data) {
    if (id!==catalogID) return module.activate(host);
    // The shelf extension only needs search controls and its own capabilities.
    const {setShelfSearch,savePreferences,openBook,receiveBook}=host;
    const {zLibrarySites,zLibraryDesktop,zLibrarySignedIn,zLibraryImport}=data;
    return module.activate(
      {api,showToast,setShelfSearch,savePreferences,openBook,receiveBook},
      {zLibrarySites,zLibraryDesktop,zLibrarySignedIn,zLibraryImport}
    );
  }
  async function apply(data) {
    state.plugins=data.plugins || [];
    state.vocabCount=data.vocabCount || 0;
    for (const id of moduleIDs) {
      const item=find(id);
      if (!item?.managed || !item.enabled || !item.installed || item.needsRepair || item.updateAvailable) {
        active.get(id)?.dispose();
        active.delete(id);
        failed.delete(id);
        continue;
      }
      if (active.has(id)) continue;
      try {
        const module=await import('/api/plugins/runtime/'+id+'.mjs?v='+encodeURIComponent(item.sha256));
        active.set(id,activate(id,module,data));
        failed.delete(id);
      } catch {
        // A missing, damaged or incompatible installation must not block reading.
        failed.add(id);
        showToast(item.name+' 未能加载，请在设置中检查插件');
      }
    }
    active.get(assistantID)?.changed();
    active.get(assistantID)?.setPrompts(data.prompts || []);
    syncPluginChrome();
    render();
  }

  function child(tag,cls,value) {
    const node=document.createElement(tag);
    if (cls) node.className=cls;
    if (value) node.textContent=value;
    return node;
  }
  function action(title,kind,p) {
    const b=child('button',kind==='uninstall'?'remove-pack inline-link-btn':'studio-pill-btn sm accent-outline',title);
    b.type='button';
    b.dataset.pluginAction=kind;
    b.setAttribute('aria-label',title+' '+p.name);
    b.disabled=!!task;
    b.onclick=()=>change(p,kind);
    return b;
  }
  function render() {
    const installed=state.plugins.filter(p=>p.installed).length;
    $('plugin-count').textContent='已安装 '+installed+' / '+state.plugins.length;
    const rows=[];
    for (const p of state.plugins) {
      const row=child('article','plugin-card');
      row.dataset.pluginId=p.id;
      const info=child('div','plugin-card-left'), byline=child('div','plugin-card-title-row');
      const bad=p.needsRepair || failed.has(p.id);
      const dependency=p.requires && find(p.requires);
      const waiting=dependency && !active.has(dependency.id);
      let tag=p.hasData?'记录已保留':'';
      if (p.installed) tag=!p.enabled?'已停用':waiting?'等待主插件':'已启用';
      if (!p.managed) tag='本地';
      else if (p.updateAvailable) tag='可更新';
      else if (bad) tag='需检查';
      byline.append(child('strong','plugin-card-name',p.name));
      if (tag) byline.append(child('span','plugin-tag'+(p.enabled && !bad && !waiting?'':' ext'),tag));
      info.append(byline,child('div','plugin-card-desc',p.description));
      const meta=['v'+p.version];
      if (p.managed) meta.push(space(p.bytes));
      if (waiting) meta.push((dependency.updateAvailable?'需更新':dependency.installed?'需启用':'需安装')+'「'+dependency.name+'」');
      if (p.updateAvailable) meta.push('更新后可用，保留本机数据');
      if (bad) meta.push('卸载后可重新下载');
      info.append(child('div','plugin-meta',meta.join(' · ')));
      const controls=child('div','plugin-controls');
      if (!p.installed || p.updateAvailable) {
        const loading=task?.id===p.id && task.action==='install';
        const button=action(loading?'下载中…':p.updateAvailable?'更新':'安装','install',p);
        button.title='从 GitHub 下载并验证 '+p.name;
        controls.append(button);
        if (loading) {
          const cancel=child('button','inline-link-btn','取消下载');
          cancel.type='button';
          cancel.onclick=()=>task?.controller.abort();
          controls.append(cancel);
        } else if (p.updateAvailable) controls.append(action('卸载','uninstall',p));
      } else {
        if (!bad) {
          const label=child('label','switch-row');
          const toggle=child('input','switch-input');
          toggle.type='checkbox';
          toggle.checked=p.enabled;
          toggle.disabled=!!task;
          toggle.dataset.pluginToggle=p.id;
          toggle.setAttribute('aria-label','启用 '+p.name);
          toggle.onchange=()=>change(p,'toggle',toggle.checked);
          const track=child('span','switch-track');
          track.append(child('span','switch-thumb'));
          label.append(toggle,track);
          controls.append(label);
        }
        if (p.managed) controls.append(action('卸载','uninstall',p));
      }
      row.append(info,controls);
      rows.push(row);
    }
    list.replaceChildren(...rows);
  }

  async function change(p,action,enabled) {
    if (task) return;
    if (action==='uninstall' || (action==='toggle' && !enabled)) {
      const reason=active.get(p.id)?.beforeDisable?.();
      if (reason) {
        note(reason,true);
        render();
        return;
      }
    }
    if (action==='uninstall') {
      const needs=state.plugins.filter(q=>q.requires===p.id && q.installed).map(q=>q.name);
      const note=needs.length?'\n「'+needs.join('、')+'」会保留，重新启用主插件后可用。':'';
      const retained=p.id===catalogID
        ? '书架将不再显示在线搜索。已导入的书、书签、阅读进度和本机登录资料都会保留。'
        : '已保存的生词和对话会保留。';
      if (!window.confirm('卸载「'+p.name+'」？\n\n只删除本机插件文件，重启不会自动装回。'+retained+note)) return;
    }
    const controller=new AbortController();
    task={id:p.id,action,controller};
    note(action==='install'?'正在从 GitHub 获取「'+p.name+'」…':'');
    render();
    try {
      const data=await api('/api/plugins/'+action,{
        method:'POST', signal:controller.signal,
        headers:{'Content-Type':'application/json','X-PandBooks-Action':'manage-plugin'},
        body:JSON.stringify({id:p.id,enabled})
      });
      await apply(data);
      const result=action==='install'?(p.updateAvailable?'已更新':'已安装'):action==='uninstall'?'已卸载':enabled?'已启用':'已停用';
      if (failed.has(p.id)) note(p.name+' 未能加载，请检查插件。',true);
      else if (p.id===catalogID && action==='uninstall') note('Z-Library 已卸载，已导入的书仍可在书架阅读。');
      else note(p.name+' '+result+(action==='uninstall' && find(p.id)?.hasData?'，记录已保留。':''));
    } catch(err) {
      // A connection interruption can arrive just after the atomic write.
      // Re-read the local inventory, but never retry a transfer implicitly.
      try { await apply(await api('/api/plugins')); } catch {}
      if (controller.signal.aborted) note(find(p.id)?.installed?'下载已经完成，插件已安装。':'已取消下载。');
      else note(err.message,true);
    } finally {
      task=null;
      render();
      const row=[...list.children].find(el=>el.dataset.pluginId===p.id);
      row?.querySelector('input,button')?.focus({preventScroll:true});
    }
  }
  return {apply,render,get assistant(){return active.get(assistantID);},get vocab(){return active.get(vocabID);}};
}
