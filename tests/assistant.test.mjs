import test from 'node:test';
import assert from 'node:assert/strict';
import { readAssistantResponse } from '../plugin-packages/v1/ai-assistant-1.1.0.mjs';

function stream(parts) {
  return new Response(new ReadableStream({
    start(controller) {
      for (const part of parts) controller.enqueue(part);
      controller.close();
    }
  }),{headers:{'Content-Type':'text/event-stream'}});
}

test('assistant streaming respects UTF-8, CRLF and the confirmed final message', async () => {
  const raw=new TextEncoder().encode('data: {"accum":"一段🌲"}\r\n\r\ndata: {"done":true,"message":{"role":"assistant","content":"确认"}}');
  const chunks=Array.from(raw,b=>Uint8Array.of(b));
  const seen=[];
  const result=await readAssistantResponse(stream(chunks),text=>seen.push(text));
  assert.deepEqual(seen,['一段🌲']);
  assert.equal(result.content,'确认');
});

test('assistant stream cannot promote a draft, error or malformed event', async () => {
  for(const body of ['data: {"accum":"半句"}\n\n','data: {"error":"调用中断"}\n\n','data: {"done":true}\n','data: {']) {
    await assert.rejects(readAssistantResponse(new Response(body),()=>{}));
  }
  const error=new Response(JSON.stringify({message:'未启用'}),{status:403});
  await assert.rejects(readAssistantResponse(error,()=>{}),/未启用/);
});
