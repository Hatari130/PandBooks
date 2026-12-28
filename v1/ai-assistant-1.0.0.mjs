const $ = id => document.getElementById(id);
const endpoint = '/api/plugins/ai-assistant/';
const json = data => ({method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(data)});

// The HTTP stream may split either a UTF-8 character or a JSON event.
// Only the final server-confirmed, persisted message commits a turn.
export async function readAssistantResponse(response, onDelta) {
  if (!response.ok) {
    const data = await response.json().catch(()=>({}));
    throw new Error(data.message || '伴读请求失败 ('+response.status+')');
  }
  if (!response.body) throw new Error('没有收到回答');
  const reader = response.body.getReader();
  const decoder = new TextDecoder();
  let pending = '';
  try {
    for (;;) {
      const {value,done} = await reader.read();
      pending += decoder.decode(value,{stream:!done});
      const lines=pending.split(/\r?\n/);
      pending=done?'':lines.pop();
      for (const line of lines) {
        if (!line.startsWith('data:')) continue;
        const ev=JSON.parse(line.slice(5).trim());
        if (ev.error) throw new Error(ev.error);
        if (ev.done && ev.message?.content) return ev.message;
        if (typeof ev.accum==='string') onDelta(ev.accum);
      }
      if (done) throw new Error('回复中断，请检查连接。问题已保留。');
    }
  } finally {
    await reader.cancel().catch(()=>{});
  }
}

export function activate({state,api,esc,renderRichText,openSettings,showToast,modelInfo,applyTranslation,reader,handoff,chooseEngine}) {
  $('ai-side-panel').innerHTML=`
      <div class="ai-side-header">
        <div class="ai-side-title-group">
          <span class="ai-side-title">AI 伴读</span>
          <button id="ai-engine-tag" class="ai-engine-pill" type="button" title="AI 连接设置">AI 设置</button>
        </div>
        <div class="drawer-head-actions">
          <button id="btn-ai-clear" class="ai-icon-text-btn" type="button" title="清空当前书籍对话记录">清空</button>
          <button id="btn-ai-close" class="drawer-close" type="button" title="收起右侧 AI 侧边栏">×</button>
        </div>
      </div>

      <div class="ai-route">
        <div class="pill-seg full-seg" id="ai-mode" role="group" aria-label="对话方式">
          <button type="button" class="seg-btn" id="ai-direct">直接对话</button>
          <button type="button" class="seg-btn" id="ai-manual">复制问答</button>
        </div>
        <div class="ai-scope-line"><div id="ai-scope"></div><span id="ai-state" role="status"></span></div>
      </div>
      <div id="ai-chat-list" class="ai-chat-list" role="log" aria-label="伴读记录"></div>
      <div id="ai-notice" role="status" hidden></div>

      <div class="ai-composer">
        <div id="ai-quote-bar" class="ai-quote-bar hidden">
          <span id="ai-quote-text" class="ai-quote-text"></span>
          <button id="btn-ai-quote-clear" class="ai-quote-close" type="button" title="移除引用">×</button>
        </div>

        <div id="ai-quick-general" class="ai-quick-chips">
          <button type="button" class="ai-chip-btn" data-ai-prompt="请用三句话梳理本章开头的要点。">梳理开篇</button>
          <button type="button" class="ai-chip-btn" data-ai-prompt="这段内容有哪些值得了解的人物、概念或背景？">人物与背景</button>
          <button type="button" class="ai-chip-btn" data-ai-prompt="请根据本章开头，给我三个带着读下去的问题。">阅读提示</button>
        </div>
        <div id="ai-quick-quote" class="ai-quick-chips hidden">
          <button type="button" class="ai-chip-btn" data-ai-prompt="请解释选段里的人物、概念或历史背景。">了解背景</button>
          <button type="button" class="ai-chip-btn" data-ai-prompt="用通俗的话解释一下这段话。">通俗解释</button>
          <button type="button" class="ai-chip-btn" data-ai-prompt="请将选段翻译为简体中文，只输出译文。">翻译选段</button>
        </div>
        <div class="ai-context">
          <label title="包含书名、章节名和最多约 3000 字的章节开头"><input type="checkbox" id="ai-with-chapter" /> 附本章开头</label>
          <label title="只附同一工具和模型的最近四轮对话"><input type="checkbox" id="ai-with-history" checked /> 带上最近 4 轮</label>
        </div>
        <div class="ai-input-row">
          <textarea id="ai-chat-input" rows="2" maxlength="16000" aria-label="伴读问题" placeholder="输入问题…"></textarea>
          <button id="btn-ai-send" class="hero-pill-btn sm" type="button">发送</button>
          <button id="btn-ai-stop" class="studio-pill-btn sm" type="button" hidden>停止</button>
        </div>
        <div id="ai-footnote"></div>
      </div>`;
  $('ai-engine-tag').onclick=chooseEngine;
  const panel=$('ai-side-panel'), input=$('ai-chat-input'), list=$('ai-chat-list');
  const dialog=$('handoff'), preview=$('handoff-prompt'), answer=$('handoff-answer'), target=$('handoff-app');
  const withChapter=$('ai-with-chapter'), withHistory=$('ai-with-history');
  let scope=null, messages=[], quote='', mode='', busy=null, epoch=0, contextKey='';
  let transfer=null, lastTarget='', historyLoading=false, lastChapter=0;
  const drafts=new Map();
  const book=()=>state.activeBookId || '';
  const chapter=()=>book() && state.activeChapter?.number===state.activeChapterNum ? state.activeChapterNum : 0;
  const open=()=>!panel.classList.contains('hidden');
  const automatic=()=>mode!=='manual' && state.connection?.configured;
  const status = text => {
    $('ai-notice').textContent=text;
    $('ai-notice').hidden=!text;
  };
  const hint = text => { $('handoff-tip').textContent=text; };
  const title = () => state.activeBook?.titleOrig || state.activeBook?.titleZh || '书房';
  const showScope = () => {
    $('ai-scope').textContent=book() ? '本书 · '+title() : '书房对话 · 未关联书籍';
    $('ai-scope').title=$('ai-scope').textContent;
  };

  function sync() {
    if (chapter() && lastChapter!==chapter()) {
      withChapter.checked=false;
      if (lastChapter && !busy) quote='';
      lastChapter=chapter();
    }
    const direct=automatic();
    const info=modelInfo();
    const name=info.agent+(info.model?' · '+info.model:'');
    const active=busy!==null;
    const cli=state.clis.find(c=>c.key===state.settings?.cliProvider);
    $('ai-engine-tag').textContent = direct ? name+' ▾' : 'AI 设置';
    $('ai-engine-tag').title = direct ? name+' · 点击切换工具或设置' : '选择 AI 连接方式';
    $('ai-direct').textContent=state.connection?.configured ? '直接对话':'配置直连';
    for (const [id,selected] of [['ai-direct',direct],['ai-manual',!direct]]) {
      $(id).setAttribute('aria-pressed',String(!!selected));
      $(id).classList.toggle('is-active',!!selected);
      $(id).disabled=active;
    }
    $('ai-quote-bar').classList.toggle('hidden',!quote);
    $('ai-quote-text').textContent=quote;
    $('ai-quote-text').title=quote;
    $('ai-quick-general').classList.toggle('hidden',!!quote || !chapter());
    $('ai-quick-quote').classList.toggle('hidden',!quote);
    withChapter.parentElement.hidden=!chapter();
    if (!chapter()) withChapter.checked=false;
    withHistory.parentElement.hidden=!direct;
    input.placeholder=quote?'想了解选段中的什么？':'输入问题…';
    input.readOnly=active;
    $('btn-ai-send').textContent=direct?'发送':'预览';
    $('btn-ai-send').disabled=active || !input.value.trim() || historyLoading;
    $('btn-ai-send').hidden=!!busy?.controller;
    $('btn-ai-stop').hidden=!busy?.controller;
    $('btn-ai-clear').disabled=active || historyLoading || !messages.length;
    $('ai-engine-tag').disabled=active;
    panel.querySelectorAll('.ai-chip-btn,#btn-ai-quote-clear,.ai-context input').forEach(b=>b.disabled=active);
    $('ai-footnote').textContent=direct
      ? (state.settings.engineMode==='cli' ? (cli?.hint || '单次运行') : '提问及勾选的内容会发给当前 API')
      : '只生成预览。复制、发送和粘贴回答均由你操作。';
    const indicator=$('ai-state');
    const verified=direct && state.verifiedChannel===state.connection.channel;
    indicator.textContent=busy?.controller?'回答中':direct?(verified?'已收过回复':'尚未测试'):'手动发送';
    indicator.classList.toggle('received',!!verified);
    showScope();
  }

  function resize() {
    input.style.height='auto';
    input.style.height=Math.min(130,input.scrollHeight+2)+'px';
    $('btn-ai-send').disabled=!!busy || !input.value.trim() || historyLoading;
  }
  // Follow the newest response as the panel or composer changes height,
  // unless the reader has deliberately scrolled up to an earlier turn.
  let followLatest=true;
  const nearEnd=()=>list.scrollHeight-list.scrollTop-list.clientHeight<48;
  list.addEventListener('scroll',()=>{followLatest=nearEnd();},{passive:true});
  const observer=new ResizeObserver(()=>{
    if (open() && followLatest) list.scrollTop=list.scrollHeight;
  });
  observer.observe(list);

  function render(scroll=true) {
    if (!messages.length) {
      const direct=automatic();
      const emptyTitle=direct?'想聊点什么？':'把问题带到网页或应用';
      let blurb=direct ? (book()?'在正文里选择一段文字，点击「问 AI」，也可以直接输入问题。':'打开一本书后，可以划选原文提问。')
        : '在这里写下问题，点「预览」后复制。可以打开豆包或 DeepSeek 网页自行发送，再把回答贴回这里。';
      if (!direct && !state.connection?.configured && state.settings.engineMode!=='manual') {
        blurb='当前直连未就绪。'+blurb;
      }
      list.innerHTML=`<div class="ai-empty"><strong>${emptyTitle}</strong><p>${blurb}</p>
        <small>本机最多保留 20 轮，按书分开。清空只影响 PandBooks 中的记录。</small></div>`;
      return;
    }
    list.innerHTML=messages.map(m=>`<article class="ai-msg ${m.role==='user'?'is-user':'is-assistant'}">
        ${m.source?'<div class="ai-source">'+esc(m.source)+'</div>':''}
        ${m.quote?'<div class="ai-msg-quote">'+esc(m.quote)+'</div>':''}
        <div class="ai-msg-body">${renderRichText(m.content || '')}</div>
      </article>`).join('');
    if (scroll) {
      followLatest=true;
      list.scrollTop=list.scrollHeight;
    }
  }
  function stop(message='') {
    if (!busy?.controller) return;
    const request=busy;
    busy=null;
    clearInterval(request.ticker);
    request.controller.abort();
    messages=request.before;
    render();
    sync();
    status(message);
  }

  function reset() {
    if (scope===book()) { sync();return; }
    stop();
    epoch++;
    busy=null;
    historyLoading=false;
    if (scope!==null && (!scope || state.books.some(b=>b.id===scope))) {
      const handoff=transfer && (answer.value || preview.value!==transfer.original)
        ? {transfer,answer:answer.value,preview:preview.value,target:target.value} : null;
      if (input.value || quote || handoff) drafts.set(scope,{question:input.value,quote,handoff});
      else drafts.delete(scope);
    }
    scope=book();
    lastChapter=0;
    const draft=drafts.get(scope);
    drafts.delete(scope);
    input.value=draft?.question || '';
    quote=draft?.quote || '';
    withChapter.checked=false;
    messages=[];
    transfer=draft?.handoff?.transfer || null;
    if (dialog.open) dialog.close();
    preview.value=draft?.handoff?.preview || '';
    answer.value=draft?.handoff?.answer || '';
    if (draft?.handoff) lastTarget=draft.handoff.target;
    status('');
    if (open()) loadHistory();
    else list.replaceChildren();
  }
  async function loadHistory() {
    const id=book(), token=++epoch;
    historyLoading=true;
    list.textContent='正在读取本机记录…';
    sync();
    try {
      const result=await api(endpoint+'history?bookId='+encodeURIComponent(id));
      if (token!==epoch || id!==book()) return;
      messages=result.messages || [];
      render();
    } catch(err) {
      if (token!==epoch) return;
      messages=[];
      list.textContent='';
      status(err.message);
    } finally {
      if (token===epoch) {
        historyLoading=false;
        sync();
        resize();
      }
    }
  }
  function changed() {
    const key=state.connection?.channel+'|'+state.settings?.engineMode+'|'+state.settings?.manualTarget+'|'+state.connection?.configured;
    if (key!==contextKey) {
      if (contextKey && busy?.controller) stop('已更改连接，原问题保留在输入框。');
      contextKey=key;
      mode=state.connection?.configured?'direct':'manual';
      lastTarget=state.settings?.manualTarget || '';
      if (!messages.length && open()) render();
    }
    sync();
  }
  function close() {
    stop('已停止，本次问题已保留。');
    reader.anchorLayout(panel,()=>panel.classList.add('hidden'));
    $('btn-plugin-ai').classList.remove('is-active');
    $('btn-plugin-ai').setAttribute('aria-expanded','false');
  }
  function show(selection='', question='') {
    if (!open()) {
      reset();
      reader.anchorLayout(panel,()=>panel.classList.remove('hidden'));
      $('btn-plugin-ai').classList.add('is-active');
      $('btn-plugin-ai').setAttribute('aria-expanded','true');
      loadHistory();
    }
    if ((selection || question) && busy) return showToast('请先停止当前提问');
    if (selection) {
      quote=selection;
      withChapter.checked=false;
    }
    if (question) input.value=question;
    sync();
    resize();
    input.focus();
  }
  function switchMode(next) {
    if (next==='direct' && !state.connection?.configured) {
      openSettings('engine');
      return;
    }
    mode=next;
    status('');
    sync();
    if (!messages.length) render();
    input.focus();
  }

  function requestBody() {
    return {bookId:book(),chapterNum:chapter(),question:input.value.trim(),quote,
      includeChapter:!!chapter() && withChapter.checked,
      includeHistory:!!automatic() && withHistory.checked,
      channel:state.connection?.channel};
  }

  function appendTurn(req,msg,before=messages) {
    messages=[...before,{role:'user',content:req.question,quote:req.quote},msg].slice(-40);
    input.value=quote='';
    withChapter.checked=false;
    drafts.delete(book());
    status('');
    render();
    sync();
    resize();
  }

  async function send() {
    if (busy || historyLoading || !input.value.trim()) return;
    const req=requestBody();
    if (!automatic()) return prepare(req);
    const request={controller:new AbortController(),before:messages};
    busy=request;
    messages=[...messages,{role:'user',content:req.question,quote},{role:'assistant',content:'正在等待回答…'}];
    render();
    const pending=list.lastElementChild;
    pending.classList.add('pending-turn');
    const started=Date.now();
    const provider=modelInfo().agent;
    const waiting=()=>{
      const elapsed=Math.floor((Date.now()-started)/1000);
      pending.querySelector('.ai-msg-body').textContent='等待 '+provider+' 回复'+(elapsed?' · '+elapsed+' 秒':'…');
    };
    waiting();
    request.ticker=setInterval(waiting,1000);
    status('');
    sync();
    try {
      const response=await fetch(endpoint+'ask',{...json(req),signal:request.controller.signal});
      const result=await readAssistantResponse(response,text=>{
        if (request!==busy) return;
        clearInterval(request.ticker);
        const follow=nearEnd();
        pending.querySelector('.ai-msg-body').innerHTML=renderRichText(text);
        if (follow) list.scrollTop=list.scrollHeight;
      });
      if (request===busy && req.bookId===book()) {
        state.verifiedChannel=req.channel;
        appendTurn(req,result,request.before);
      }
    } catch(err) {
      if (request!==busy) return;
      messages=request.before;
      render();
      status(err.message+' 可切换到「复制问答」。');
    } finally {
      clearInterval(request.ticker);
      if (request===busy) {
        busy=null;
        sync();
        input.focus();
      }
    }
  }

  async function prepare(req,block=null) {
    if (busy || dialog.open) return;
    const key=JSON.stringify([req,block?.id]);
    const reuse=transfer?.key===key;
    if (!reuse && transfer && (answer.value.trim() || preview.value!==transfer.original) &&
        !window.confirm('还有未保存的问答。放弃这份草稿，准备新问题？')) return;
    const task={};
    busy=task;
    sync();
    try {
      if (!reuse) {
        const result=await api(endpoint+'preview',json(req));
        if (busy!==task || req.bookId!==book() || req.chapterNum!==chapter()) return;
        transfer={req,key,block,original:result.prompt};
        preview.value=result.prompt;
        answer.value='';
      }
      handoff.setup(lastTarget,id=>lastTarget=id,saveAnswer);
      $('handoff-title').textContent=block?'复制翻译这段文字':'复制问答';
      $('handoff-answer-label').textContent=block?'粘贴译文':'粘贴回答';
      $('handoff-save').textContent=block?'填入译文草稿':book()?'记入本书':'记入书房';
      $('handoff-destination').textContent=block?'确认后仍可编辑，手动保存译文':title()+' · 仅保存在本机';
      $('handoff-save').disabled=false;
      dialog.showModal();
      if (reuse) answer.focus();
      else $('handoff-copy').focus();
    } catch(err) {
      if (busy===task) {
        if (open()) status(err.message);
        else showToast(err.message);
      }
    } finally {
      if (busy===task) {busy=null;sync();}
    }
  }
  function translate(block) {
    if (!block || !chapter()) return;
    if (state.editingBlockId) return showToast('请先保存或取消正在编辑的段落');
    if (busy) return showToast('请先停止当前提问');
    return prepare({bookId:book(),chapterNum:chapter(),quote:block.orig,
      question:'请将选段翻译成'+(state.settings.targetLang || '简体中文')+'，只输出译文。'},
      {id:block.id,orig:block.orig,revision:state.activeBook.parseRevision});
  }
  async function saveAnswer() {
    const item=transfer;
    if (!item || item.req.bookId!==book() || item.req.chapterNum!==chapter()) {
      return hint('阅读位置已改变，请返回原来的章节再保存。');
    }
    const reply=answer.value.trim();
    if (!reply) {hint('请先粘贴回答。');answer.focus();return;}
    if (item.block) {
      if (!applyTranslation(item.block,reply)) return hint('此段已改变或正在编辑。请保留译文并重新打开原段落。');
    } else {
      const req={...item.req};
      if (preview.value!==item.original) {
        req.question=preview.value.trim();
        req.quote='';
      }
      const save=$('handoff-save');
      save.disabled=true;
      try {
        const result=await api(endpoint+'record',json({...req,target:target.value,reply}));
        if (item!==transfer || req.bookId!==book()) return;
        appendTurn(req,result.message);
        showToast('已保存到本机伴读记录');
      } catch(err) {
        hint(err.message);
        return;
      } finally {
        save.disabled=false;
      }
    }
    transfer=null;
    preview.value=answer.value='';
    dialog.close();
    if (item.block) $('editor-'+item.block.id)?.focus();
    else input.focus();
  }

  async function clear() {
    if (busy || !messages.length) return;
    if (!window.confirm('清空「'+title()+'」在 PandBooks 中的伴读记录？外部应用的历史不受影响。')) return;
    const task={};
    busy=task;
    sync();
    try {
      await api(endpoint+'clear',json({bookId:book()}));
      if (task!==busy) return;
      messages=[];
      status('');
      render();
      input.focus();
    } catch(err) {
      if (task===busy) status(err.message);
    } finally {
      if (task===busy) {busy=null;sync();}
    }
  }
  $('btn-plugin-ai').onclick=()=>open()?close():show();
  $('btn-ai-close').onclick=close;
  $('btn-ai-clear').onclick=clear;
  $('btn-ai-send').onclick=send;
  $('btn-ai-stop').onclick=()=>stop('已停止。问题仍在输入框中。');
  $('ai-direct').onclick=()=>switchMode('direct');
  $('ai-manual').onclick=()=>switchMode('manual');
  $('btn-ai-quote-clear').onclick=()=>{quote='';sync();input.focus();};
  input.oninput=resize;
  input.onkeydown=e=>{
    if (e.key==='Enter' && !e.isComposing && e.keyCode!==229 && !e.shiftKey) {
      e.preventDefault();
      if (!e.repeat) send();
    }
  };
  panel.querySelectorAll('[data-ai-prompt]').forEach(b=>b.onclick=()=>{
    input.value=b.dataset.aiPrompt;
    withChapter.checked=!quote && !!chapter();
    resize();
    input.focus();
    input.select();
  });
  function setPrompts(prompts) {
    const area=$('ai-quick-quote');
    for(const old of area.querySelectorAll('[data-pack]')) old.remove();
    for(const prompt of prompts) {
      const button=document.createElement('button');
      button.type='button';
      button.className='ai-chip-btn';
      button.textContent=prompt.label;
      button.dataset.pack='reading-prompts';
      button.title=prompt.question;
      button.onclick=()=>{
        input.value=prompt.question;
        withChapter.checked=false;
        resize();input.focus();input.select();
      };
      area.append(button);
    }
    sync();
  }
  function dispose() {
    if (open()) close();
    stop();
    epoch++;
    busy=transfer=null;
    observer.disconnect();
    drafts.clear();
    $('btn-plugin-ai').onclick=null;
    panel.replaceChildren();
  }
  return {show,close,reset,changed,sync,translate,open,setPrompts,dispose};
}
