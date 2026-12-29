// Go serializes time.Time with up to nine fractional digits. Browser Date
// only retains three, so edits in the same millisecond need a tie breaker.
export function atLeastAsRecent(next, previous) {
  if (!previous?.updatedAt) return true;
  if (!next?.updatedAt) return false;
  const delta = Date.parse(next.updatedAt) - Date.parse(previous.updatedAt);
  if (delta) return delta > 0;
  const fraction = value => (value.match(/\.(\d+)/)?.[1] || '').padEnd(9, '0');
  return fraction(next.updatedAt) >= fraction(previous.updatedAt);
}

export function translationPercent(done,total) {
  if (!total || !done) return 0;
  return done >= total ? 100 : Math.min(99,Math.round(done*100/total));
}

// Earlier readers wrote Go's internal deadline error into failed paragraphs.
// Display a recoverable state without rewriting the saved manuscript.
export function translationFailure(error) {
  if (/context deadline exceeded|Client\.Timeout/i.test(error || '')) return '翻译超时，待补译';
  return error ? '待补译 · '+error : '此段待补译';
}

export function chapterRevision(book, num) {
  return book?.chapters?.[num - 1]?.revision || '';
}

export function changedLiveIDs(previous, next, bookId) {
  const visible = status => status?.running && status.bookId === bookId ? status : null;
  const before = visible(previous);
  const after = visible(next);
  const oldIDs = new Set(before?.activeBlockIds || []);
  const newIDs = new Set(after?.activeBlockIds || []);
  const changed = new Set();
  for (const id of oldIDs) if (!newIDs.has(id)) changed.add(id);
  for (const id of newIDs) {
    if (!oldIDs.has(id) || before?.liveDrafts?.[id] !== after?.liveDrafts?.[id]) changed.add(id);
  }
  return changed;
}

// null indicates that the chapter layout itself changed and needs a rebuild.
export function changedTranslations(previous, next) {
  if (!previous || previous.number !== next.number ||
      previous.blocks.length !== next.blocks.length ||
      previous.titleOrig !== next.titleOrig ||
      previous.startPage !== next.startPage || previous.endPage !== next.endPage) return null;
  const changed = new Set();
  for (let i = 0; i < next.blocks.length; i++) {
    const a = previous.blocks[i], b = next.blocks[i];
    if (a.id !== b.id || a.type !== b.type || a.orig !== b.orig) return null;
    if (a.status !== b.status || a.zh !== b.zh || a.error !== b.error) changed.add(b.id);
  }
  return changed;
}

export function pollTargets(books, job, completed = []) {
  const ids = new Set(completed);
  if (job?.running && job.bookId) ids.add(job.bookId);
  for (const book of books) {
    if (book.parseStatus === 'ocr_running') ids.add(book.id);
  }
  return [...ids].map(id => {
    const book = books.find(b => b.id === id);
    const query = new URLSearchParams({ bookId: id });
    if (book?.updatedAt) query.set('since', book.updatedAt);
    return '/api/translate/status?' + query.toString();
  });
}
