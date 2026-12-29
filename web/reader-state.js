// Reading positions are paragraph-relative, so changing the font or window
// width does not turn a saved pixel offset into a different passage.
export const defaults = Object.freeze({font:'serif', size:19, leading:2, measure:760});
const views = new Set(['orig_only','zh_focus','bilingual']);

// Older records used a single "mode" field. Keep reading and translating
// independent, including when opening a pre-upgrade book in its old workspace.
export function bookViews(saved = {}) {
  const legacy = views.has(saved.mode);
  return {
    workspace: legacy || saved.mode === 'translate' ? 'translate' : 'read',
    read: views.has(saved.readView) ? saved.readView : 'orig_only',
    translate: views.has(saved.translateView) ? saved.translateView : legacy ? saved.mode : 'bilingual',
  };
}

const names = {zh:'中文',en:'英文',ja:'日文',de:'德文',fr:'法文',ko:'韩文',es:'西语',ru:'俄文',it:'意语',pt:'葡语'};
const codes = {简体中文:'zh-CN',繁体中文:'zh-TW',中文:'zh',汉语:'zh',chinese:'zh',英文:'en',英语:'en',english:'en',日语:'ja',法语:'fr',德语:'de',韩语:'ko',西班牙语:'es',俄语:'ru',葡萄牙语:'pt',意大利语:'it'};
export function languageCode(value) {
  const lang = (value || '').trim().toLowerCase().replaceAll('_','-');
  if (Object.hasOwn(codes,lang)) return codes[lang];
  return /^[a-z]{2,3}(-[a-z0-9]{2,8})*$/.test(lang) ? lang : '';
}
function languageName(value) {
  return names[languageCode(value).split('-')[0]] || '';
}

export function viewLabels(source, target) {
  const from = languageName(source), to = languageName(target || '简体中文');
  return {orig_only:from && from !== to ? from : '原文',
    zh_focus:to && to !== from ? to : '译文', bilingual:'对照'};
}
const clamp = (n, a, b) => Math.min(b,Math.max(a,n));

export function readingStyle(saved) {
  // Only typography belongs to the book. Ignore the old per-book paper tone.
  const style = {font:saved?.font, size:saved?.size, leading:saved?.leading, measure:saved?.measure};
  if (!['serif','sans','kai'].includes(style.font)) style.font = defaults.font;
  for (const [field,min,max] of [['size',14,34],['leading',1.4,2.6],['measure',480,960]]) {
    const n=Number(style[field]);
    style[field]=Number.isFinite(n) ? clamp(n,min,max) : defaults[field];
  }
  return style;
}

// A long book can have several pages left above 99.5%. Reserve 100% for
// the end so rounding never removes it from Continue reading early.
export function progressPercent(progress) {
  return progress >= 1 ? 100 : clamp(Math.round((progress || 0)*100),0,99);
}

export function readingProgress(book, chapter, fraction) {
  let total=0, read=0;
  for (const ch of book.chapters) {
    const chars=Math.max(1,ch.origChars||ch.totalBlocks||0);
    if (ch.number<chapter) read+=chars;
    if (ch.number===chapter) read+=chars*clamp(fraction,0,1);
    total+=chars;
  }
  return total ? clamp(read/total,0,1) : 0;
}

export function resolveChapter(book, position) {
  if (!position || !book.chapters.length) return 1;
  const old = book.chapters.find(c=>c.number===position.chapter);
  if (position.page) {
    const contains=c=>c && c.startPage<=position.page && c.endPage>=position.page;
    if (!contains(old)) {
      const target = book.chapters.find(contains);
      if (target) return target.number;
    }
  }
  return old?.number || 1;
}

export function resolveBlock(blocks, pos) {
  if (!pos?.block) return null;
  const original=blocks.find(b=>b.id===pos.block);
  if (!pos.anchor || original?.orig?.startsWith(pos.anchor)) return original;
  const matches=blocks.filter(b=>b.orig?.startsWith(pos.anchor));
  return matches.find(b=>b.sourcePage===pos.page) || matches[0] || original ||
    blocks.find(b=>b.sourcePage===pos.page);
}
