// Provider forms are driven by the Go registry. Only the selected service is
// committed. Unsaved edits live in this drawer and are discarded on close.
const $ = id => document.getElementById(id);
const SAVED = '••••••••';
const shortcuts = [['deepseek','DeepSeek'],['doubao','豆包'],['qwen-mt','Qwen-MT'],['deepl','DeepL']];
const requiredURL = p => !p.baseUrl;
const optionalKey=p=> ['ollama','immersive','libretranslate'].includes(p.key);

export function createTranslationSettings({state,api,clearConnectionTest,showToast}) {
  const selector=$('set-provider'), secret=$('set-api-key'), endpoint=$('set-base-url');
  const identity=$('set-api-id'), region=$('set-api-region'), source=$('set-api-source');
  const model=$('set-model'), list=$('set-api-model-select'), fetchModels=$('btn-fetch-api-models');
  const drafts=new Map();
  let draft, selected, saved=false, request=null;
  $('language-options').replaceChildren(...Array.from(source.options).slice(1).map(o=>new Option(o.text,o.text)));

  const fields = () => ({
    provider:selected.key, baseUrl:endpoint.value.trim(), apiKey:saved ? SAVED : secret.value.trim(),
    apiId:identity.value.trim(), apiRegion:region.value.trim(), model:model.value.trim(), apiSourceLang:source.value
  });

  function resetModels(){
    request?.abort();
    request=null;
    fetchModels.disabled=false;
    fetchModels.textContent='拉取列表';
    $('api-model-datalist').replaceChildren();
    list.classList.add('hidden');
    list.replaceChildren();
  }
  function updateKey(note=''){
    $('api-key-clear').hidden=!(saved || secret.value);
    secret.placeholder=saved?'已保存，输入新密钥可替换':optionalKey(selected)?'可选，无需认证时留空':'粘贴'+(selected.keyLabel || ' API Key');
    $('api-key-note').textContent=note;
    $('api-key-note').hidden=!note;
  }
  function resetKey(message){
    const existed=saved || secret.value;
    saved=false;
    secret.value='';
    resetModels();
    clearConnectionTest();
    updateKey(existed ? message : '');
  }
  function address(open) {
    const toggle=$('api-address-toggle');
    toggle.hidden=draft.engineMode!=='api' || requiredURL(selected);
    $('api-endpoint').hidden=!open;
    toggle.setAttribute('aria-expanded',String(open));
    let host='';
    try {host=new URL(endpoint.value).host;} catch {}
    toggle.textContent=open?'收起接口地址':host || '编辑接口地址';
    toggle.title='更改接口地址';
  }
  function mode(mode) {
    if (!selected) return;
    const isAPI=mode==='api', textOnly=isAPI && selected.translationOnly;
    $('api-source-wrap').hidden=!textOnly;
    $('model-options').hidden=!!textOnly;
    $('temperature-wrap').hidden=!!textOnly || mode==='cli' || ['claude','grok','kimi'].includes(selected.key);
    $('btn-test-api').textContent=isAPI?'测试翻译':'测试对话';
    $('translation-privacy').textContent=isAPI
      ? '测试仅发送示例短句。开始翻译后才会向所选服务发送原文，可能产生费用。密钥由 Windows 加密保存在本机。'
      : '仅在点击后发送一句测试语，不含书籍内容，可能消耗模型额度。';
    address(!$('api-endpoint').hidden);
  }
  function choose(key,initial=null) {
    if (!initial && key===selected?.key) return;
    if (!initial && selected) drafts.set(selected.key,fields());
    const p=state.presets.find(p=>p.key===key) || {key,name:'原有兼容接口',baseUrl:''};
    selected=p;
    draft.provider=key;
    selector.value=key;
    const profile=state.settings.apiProfiles?.[key];
    const values=initial || drafts.get(key) || (key===state.settings.provider ? state.settings : profile && {
      ...profile,apiKey:profile.hasKey ? SAVED : ''
    }) || p;
    resetModels();
    clearConnectionTest();
    endpoint.value=values.baseUrl ?? p.baseUrl;
    model.value=values.model ?? p.model ?? '';
    identity.value=p.idLabel ? values.apiId || '' : '';
    region.value=values.apiRegion || p.region || '';
    saved=values.apiKey===SAVED;
    secret.value=saved?'':values.apiKey || '';
    updateKey();
    $('api-id-wrap').hidden=!p.idLabel;
    $('api-region-wrap').hidden=p.key!=='microsoft' && p.key!=='tencent';
    $('api-region-wrap').querySelector('label').textContent=p.region?'服务区域':'服务区域（可选）';
    region.placeholder=p.region || '例如 eastasia';
    identity.labels[0].textContent=p.idLabel || '应用 ID';
    secret.labels[0].textContent=p.keyLabel || ('API Key'+(optionalKey(p)?'（可选）':''));
    $('api-model-wrap').hidden=!!p.translationOnly && !p.model;
    model.labels[0].textContent=p.key==='azure-openai'?'部署名称':'模型';
    fetchModels.hidden=!!p.translationOnly || ['claude','azure-openai'].includes(key);
    const retired=p.key==='deepseek' && endpoint.value===p.baseUrl && ['deepseek-chat','deepseek-reasoner'].includes(model.value);
    const hint=retired?'这是旧版模型名称。如服务提示模型不可用，请拉取列表，或输入 '+p.model+'。':p.hint;
    $('provider-hint').hidden=!hint;
    $('provider-hint').textContent=hint || '';
    $('provider-guide').hidden=!p.guide;
    $('provider-guide').title=p.guide || '';
    for (const chip of $('preset-chips').children) {
      const active=chip.dataset.preset===key;
      chip.classList.toggle('is-active',active);
      chip.setAttribute('aria-pressed',String(active));
    }
    address(requiredURL(p) || endpoint.value!==p.baseUrl);
    mode(draft.engineMode);
  }

  function populate(st){
    draft=st;
    drafts.clear();
    selector.replaceChildren();
    for (const [title,only] of [['专用翻译',true],['通用模型',false]]) {
      const group=document.createElement('optgroup');
      group.label=title;
      for (const p of state.presets.filter(x=>!!x.translationOnly===only)) {
        const stored=state.settings.apiProfiles?.[p.key]?.hasKey || (p.key===state.settings.provider && state.settings.apiKey);
        group.append(new Option(p.name+(stored?' · 已保存':''),p.key));
      }
      selector.append(group);
    }
    if (!state.presets.some(p=>p.key===st.provider)) selector.append(new Option('原有兼容接口',st.provider));
    $('preset-chips').replaceChildren(...shortcuts.map(([key,name])=>{
      const b=document.createElement('button');
      b.type='button';
      b.className='preset-chip';
      b.dataset.preset=key;
      b.textContent=name;
      b.onclick=()=>choose(key);
      return b;
    }));
    source.value=st.apiSourceLang || 'auto';
    if (!source.value) source.value='auto';
    choose(st.provider || 'deepseek',st);
  }

  selector.onchange=()=>choose(selector.value);
  $('api-key-clear').onclick=()=>resetKey('保存设置后清除此服务的密钥。');
  secret.oninput=()=>{saved=false;updateKey();resetModels();};
  identity.oninput=()=>{if(saved) resetKey('应用 ID 已变更，请填写对应密钥。');};
  endpoint.oninput=()=>resetKey('接口地址已变更，请填写对应密钥。');
  $('api-address-toggle').onclick=()=>{
    address($('api-endpoint').hidden);
    if (!$('api-endpoint').hidden) endpoint.focus();
  };
  $('provider-guide').onclick=async()=>{
    if (!selected?.guide) return;
    try { await api('/api/open-url',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({url:selected.guide})}); }
    catch(err) {showToast(err.message);}
  };
  fetchModels.onclick=async()=>{
    resetModels();
    const controller=request=new AbortController();
    fetchModels.disabled=true;
    fetchModels.textContent='拉取中…';
    try {
      const res=await api('/api/settings/models',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(fields()),signal:controller.signal});
      if (request!==controller) return;
      const ids=(res.models||[]).map(m=>m.id);
      $('api-model-datalist').replaceChildren(...ids.map(id=>new Option(id,id)));
      list.replaceChildren(new Option('选择可用模型（'+ids.length+'）',''),...ids.map(id=>new Option(id,id)));
      list.value=ids.includes(model.value)?model.value:'';
      list.classList.remove('hidden');
    } catch(err){if(request===controller) showToast(err.message);}
    finally {if(request===controller){request=null;fetchModels.disabled=false;fetchModels.textContent='拉取列表';}}
  };
  list.onchange=()=>{if(list.value){model.value=list.value;clearConnectionTest();}};
  $('settings-drawer').addEventListener('drawerclose',()=>{
    resetModels();
    secret.value='';
    if (draft) draft.apiKey='';
    draft=null;selected=null;
    saved=false;
    drafts.clear();
  });
  return {fields,choose,populate,mode};
}
