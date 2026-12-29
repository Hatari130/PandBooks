import test from 'node:test';
import assert from 'node:assert/strict';
import { shelfEntry, shelfSelection } from '../web/home.js';
import { progressPercent } from '../web/reader-state.js';

const book = (id, day, extra = {}) => ({
  id, titleOrig:id, createdAt:'2026-03-0'+day+'T00:00:00Z',
  parseStatus:'ready', chapters:[{number:1}], ...extra
});
const record = (progress, updated = 1) => ({position:{chapter:1, progress}, updated});
const titles = entries => entries.map(b => b.title);

test('the shelf distinguishes unopened, opening, unfinished and completed books', () => {
  const b = book('title',1);
  assert.equal(shelfEntry(b).status,'unread');
  assert.equal(shelfEntry(b,record(0)).status,'reading');
  assert.equal(shelfEntry(b,record(.999)).status,'reading');
  assert.equal(progressPercent(.999),99);
  assert.equal(progressPercent(1),100);
  assert.equal(shelfEntry(b,record(1)).status,'finished');
  assert.equal(shelfEntry(b,record(.321)).label,'已读 32%');
});

test('incomplete books stay on the shelf and cannot replace a saved reading position', () => {
  for (const fields of [{parseStatus:'error'}, {parseStatus:'ocr_running'}, {chapters:[]}]) {
    const item = shelfEntry(book('paused',1,fields),record(.35,10));
    assert.equal(item.position,null);
    assert.equal(item.status,'pending');
    assert.equal(shelfSelection([item],'all','','added').length,1);
    assert.deepEqual(shelfSelection([item],'reading','','read'),[]);
  }
});

test('recent reading is independent of library order, edits, translation dates and additions', () => {
  const entries = [
    shelfEntry(book('Book 2', 1), record(.2,5)),
    shelfEntry(book('Book 10',2,{updatedAt:'2026-05-27T00:00:00Z'}),record(.5,2)),
    shelfEntry(book('Book 1',3))
  ];
  const order = key => titles(shelfSelection(entries,'all','',key));
  assert.deepEqual(order('read'),['Book 2','Book 10','Book 1']);
  assert.deepEqual(order('added'),['Book 1','Book 10','Book 2']);
  assert.deepEqual(order('title'),['Book 1','Book 2','Book 10']);
  assert.deepEqual(titles(entries),['Book 2','Book 10','Book 1']);
});

test('author, original and translated title searches respect the selected shelf category', () => {
  const entries = [
    shelfEntry(book('Letter',1,{titleZh:'海边的信',author:'Lin'}),{...record(1),bookmarks:[{chapter:1}]}),
    shelfEntry(book('Letters',2,{author:'Zhang'}),record(.1)),
    shelfEntry(book('New',3,{author:'Lin'}))
  ];
  const find = (category,q) => titles(shelfSelection(entries,category,q,'added'));
  assert.deepEqual(find('all','  LIN '),['New','Letter']);
  assert.deepEqual(find('marked','海边'),['Letter']);
  assert.deepEqual(find('unread','lin'),['New']);
  assert.deepEqual(find('reading','letteR'),['Letters']);
  assert.deepEqual(find('finished',''),['Letter']);
  assert.deepEqual(find('marked','zhang'),[]);
});
