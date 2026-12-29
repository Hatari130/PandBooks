import test from 'node:test';
import assert from 'node:assert/strict';
import { atLeastAsRecent, changedLiveIDs, changedTranslations, chapterRevision, pollTargets, translationPercent, translationFailure } from '../web/reader-sync.js';

test('unfinished paragraphs never round to a finished book, old timeouts are readable',()=>{
  assert.equal(translationPercent(0,0),0);
  assert.equal(translationPercent(999,1000),99);
  assert.equal(translationPercent(1000,1000),100);
  assert.equal(translationFailure("context deadline exceeded"),"翻译超时，待补译");
  assert.match(translationFailure("请检查连接"),/请检查连接/);
});

test('ignore late status and save responses even within one millisecond', () => {
  const a = {updatedAt: '2026-12-26T19:30:00.115001+08:00'};
  const b = {updatedAt: '2026-12-26T11:30:00.1150009Z'};
  assert.equal(atLeastAsRecent(a, b), true);
  assert.equal(atLeastAsRecent(b, a), false);
  assert.equal(atLeastAsRecent(b, b), true);
  assert.equal(atLeastAsRecent({}, b), false);
});

test('idle library does not poll, active OCR and translation use independent revisions', () => {
  const book = {id: 'a', parseStatus: 'ready', updatedAt: '2026-12-26T19:30:00.115001+08:00'};
  const scan = {id: 'b', parseStatus: 'ocr_running', updatedAt: 'rev2'};
  assert.deepEqual(pollTargets([book], {running: false}), []);
  const paths = pollTargets([book, scan], {running: true, bookId: 'a'});
  const queries = paths.map(path => new URL(path, 'http://localhost').searchParams);
  assert.deepEqual(queries.map(q => [q.get('bookId'), q.get('since')]), [['a', book.updatedAt], ['b', 'rev2']]);
  assert.equal(pollTargets([scan], {running: true, bookId: 'b'}).length, 1);
});

test('a job completed before the first poll still refreshes its book once', () => {
  const book = {id: 'a', updatedAt: 'rev3'};
  const final = {running: false, bookId: 'a'};
  assert.deepEqual(pollTargets([book], final, ['a', 'a']), ['/api/translate/status?bookId=a&since=rev3']);
  assert.deepEqual(pollTargets([book], final), []);
});

test('only touch changed draft rows, including the end of a stream', () => {
  const before = {running: true, bookId: 'a', activeBlockIds: ['x','y','z'], liveDrafts: {x:'1', y:'2'}};
  const after = {...before, activeBlockIds: ['x','y','n'], liveDrafts: {x:'1', y:'3'}};
  assert.deepEqual(changedLiveIDs(before, after, 'a'), new Set(['z','y','n']));
  assert.deepEqual(changedLiveIDs(before, after, 'b'), new Set());
  assert.deepEqual(changedLiveIDs(after, {running:false}, 'a'), new Set(['x','y','n']));
});

test('force retranslation and errors refresh even with unchanged translated count', () => {
  const prev = {number: 1, blocks: [{id:'a', orig:'original', zh:'first'}, {id:'b', status:'error', error:'1'}]};
  const next = structuredClone(prev);
  next.blocks[0].zh = 'second';
  next.blocks[1].error = '2';
  assert.deepEqual(changedTranslations(prev, next), new Set(['a','b']));
  assert.deepEqual(changedTranslations(prev, prev), new Set());
  next.blocks[0].orig = 'different';
  assert.equal(changedTranslations(prev, next), null);
  assert.equal(chapterRevision({chapters:[{revision:'x'},{revision:'y'}]}, 2), 'y');
});
