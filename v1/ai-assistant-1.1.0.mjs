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

export function activate({state,api,esc,renderRichText,openSettings,showToast,modelInfo,reader,chooseEngine}) {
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
  const withChapter=$('ai-with-chapter'), withHistory=$('ai-with-history');
  let scope=null, messages=[], quote='', busy=null, epoch=0, contextKey='';
  let historyLoading=false, lastChapter=0;
  const drafts=new Map();
  const book=()=>state.activeBookId || '';
  const chapter=()=>book() && state.activeChapter?.number===state.activeChapterNum ? state.activeChapterNum : 0;
  const open=()=>!panel.classList.contains('hidden');
  const connected=()=>!!state.connection?.configured;
  const status = text => {
    $('ai-notice').textContent=text;
    $('ai-notice').hidden=!text;
  };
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
    const direct=connected();
    const info=modelInfo();
    const name=info.agent+(info.model?' · '+info.model:'');
    const active=busy!==null;
    const cli=state.clis.find(c=>c.key===state.settings?.cliProvider);
    $('ai-engine-tag').textContent = direct ? name+' ▾' : 'AI 设置';
    $('ai-engine-tag').title = direct ? name+' · 点击切换模型或设置' : '设置通用模型 API 或本机 CLI';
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
    $('btn-ai-send').textContent=direct?'发送':'去设置';
    $('btn-ai-send').disabled=active || (direct && (!input.value.trim() || historyLoading));
    $('btn-ai-send').hidden=!!busy?.controller;
    $('btn-ai-stop').hidden=!busy?.controller;
    $('btn-ai-clear').disabled=active || historyLoading || !messages.length;
    $('ai-engine-tag').disabled=active;
    panel.querySelectorAll('.ai-chip-btn,#btn-ai-quote-clear,.ai-context input').forEach(b=>b.disabled=active);
    $('ai-footnote').textContent=direct
      ? (state.settings.engineMode==='cli' ? (cli?.hint || '单次运行') : '提问及勾选的内容会发给当前 API')
      : state.connection?.translationOnly ? '当前服务只支持翻译。提问需要通用模型或本机 CLI。'
        : state.connection?.missing ? '未找到所选 CLI。可改用通用模型 API，或检查程序路径。'
        : '设置通用模型 API 或本机 CLI 后即可在这里提问。';
    const indicator=$('ai-state');
    const verified=direct && state.verifiedChannel===state.connection.channel;
    indicator.textContent=busy?.controller?'回答中':direct?(verified?'已收过回复':'尚未测试'):'未连接';
    indicator.classList.toggle('received',!!verified);
    showScope();
  }

  function resize() {
    input.style.height='auto';
    input.style.height=Math.min(130,input.scrollHeight+2)+'px';
    $('btn-ai-send').disabled=!!busy || (connected() && (!input.value.trim() || historyLoading));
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
      const emptyTitle=connected()?'想聊点什么？':'AI 伴读';
      const blurb=book()?'在原文中选中一段文字，点「问 AI」，也可以直接输入问题。':'打开一本书后，可以划选原文提问。';
      list.innerHTML=`<div class="ai-empty"><strong>${emptyTitle}</strong><p>${blurb}</p>
        <small>按书保留最近 20 轮对话。清空只影响本机记录。</small></div>`;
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
      if (input.value || quote) drafts.set(scope,{question:input.value,quote});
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
    const key=state.connection?.channel+'|'+state.settings?.engineMode+'|'+state.connection?.configured;
    if (key!==contextKey) {
      if (contextKey && busy?.controller) stop('已更改连接，原问题保留在输入框。');
      contextKey=key;
      if (!busy) status('');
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
  function requestBody() {
    return {bookId:book(),chapterNum:chapter(),question:input.value.trim(),quote,
      includeChapter:!!chapter() && withChapter.checked,
      includeHistory:withHistory.checked,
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
    if (busy) return;
    if (!connected()) return openSettings('engine');
    if (historyLoading || !input.value.trim()) return;
    const req=requestBody();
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
      status(err.message || '伴读请求失败，请检查当前连接。');
    } finally {
      clearInterval(request.ticker);
      if (request===busy) {
        busy=null;
        sync();
        input.focus();
      }
    }
  }

  async function clear() {
    if (busy || !messages.length) return;
    if (!window.confirm('清空「'+title()+'」在本机的伴读记录？')) return;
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
    busy=null;
    observer.disconnect();
    drafts.clear();
    $('btn-plugin-ai').onclick=null;
    panel.replaceChildren();
  }
  return {show,close,reset,changed,sync,open,setPrompts,dispose};
}
