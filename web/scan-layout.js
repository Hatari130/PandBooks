// The reader works in top-down page coordinates normalized to 1,000 units
// across the page. Gray8 scans and embedded Chinese text can share this path.
const quantile = (values, q, fallback = 0) => {
  if (!values.length) return fallback;
  const sorted = [...values].sort((a, b) => a - b);
  return sorted[Math.floor((sorted.length - 1) * q)];
};
const median = (a, fallback) => quantile(a, .5, fallback);
const han = /[\p{Script=Han}]/u;
const terminal = /[。！？!?；…][”’」』）】》]*$/;
const contents = /^(?:目[录錄]|本书目录|目次|contents)$/i;
const numbered = /^(第[零〇一二三四五六七八九十百千万两兩壹贰叁\d０-９]{1,8}[章回编編卷部篇])(?:[\s·、：:．.]*)(.*)$/u;
const named = /^(?:自序|代序|序章|序言|前言|序|引子|楔子|导言|引言|绪论|导论|尾声|尾聲|结语|結語|后记|後記|跋|附录|附錄|致谢|参考文献|索引|终章|終章)(?:[：:\s].{1,26})?$/u;
const folio = /^[—–一·•.|\-\s]*(?:第\s*)?([0-9０-９]{1,5})(?:\s*页)?[—–一·•.|\-\s]*$/u;
const key = s => s.toLowerCase().replace(/[^\p{L}\p{N}]/gu, '');
const compact = s => s.replaceAll('\u00ad', '').replace(/[\u200b-\u200d\ufeff]/g, '')
  .replace(/^\s*第\s*([\d０-９]{1,8})\s*([章回编編卷部篇节])/u,'第$1$2')
  .replace(/\s+/g, ' ').replace(/(?<=[\p{Script=Han}，。？！；、：“”‘’（）《》「」『』])\s+(?=[\p{Script=Han}，。？！；、：“”‘’（）《》「」『』])/gu, '').trim();

function concat(a, b) {
  if (/[a-z]-$/i.test(a) && /^[a-z]/.test(b)) return a.slice(0, -1) + b;
  return a + (/[a-z0-9]$/i.test(a) && /^[a-z0-9]/i.test(b) ? ' ' : '') + b;
}

// Windows can return several lines at the same baseline (notably at quotes).
// Group by line centres, then order tokens by x. Keep Latin word breaks.
export function scanLines(page) {
  const scale = 1000 / page.width;
  const rows = [];
  for (const row of page.lines) {
    const words = row.filter(w => w.text?.trim() && w.w > 0 && w.h > 0);
    if (!words.length) continue;
    const top = Math.min(...words.map(w => w.y));
    const bottom = Math.max(...words.map(w => w.y + w.h));
    rows.push({ words, top, bottom, center: (top + bottom) / 2 });
  }
  rows.sort((a, b) => a.center - b.center);
  const merged = [];
  for (const row of rows) {
    const prev = merged.at(-1);
    if (prev && Math.abs(prev.center - row.center) < Math.max(prev.bottom - prev.top, row.bottom - row.top) * .58) {
      prev.words.push(...row.words);
      prev.top = Math.min(prev.top, row.top);
      prev.bottom = Math.max(prev.bottom, row.bottom);
      prev.center = (prev.top + prev.bottom) / 2;
    } else merged.push(row);
  }
  return merged.map(({words, top, bottom, center}) => {
    words.sort((a,b) => a.x - b.x);
    let text = '', right = 0;
    for (const word of words) {
      const t = word.text.trim();
      if (/[a-z0-9]$/i.test(text) && /^[a-z0-9]/i.test(t) && word.x - right >= (bottom - top) * .16) text += ' ';
      text += t;
      right = Math.max(right, word.x + word.w);
    }
    return { text: compact(text), x: words[0].x*scale, right: right*scale,
      y: center*scale, height: (bottom-top)*scale };
  }).filter(l => l.text);
}

export function digitalLines(page) {
  const scale = 1000 / page.pageWidth;
  return page.lines.map(l => ({
    text: compact(l.text), x:(l.x-(page.offsetX||0))*scale, right:(l.endX-(page.offsetX||0))*scale,
    y:(page.pageHeight-l.y-l.fontSize*.4)*scale, height:l.fontSize*scale
  })).filter(l => l.text);
}

function stripFurniture(pages, em, bookTitle) {
  const seen = new Map();
  for (const p of pages) {
    const signatures = new Set();
    for (const line of p.lines) {
      const edge = line.y < p.height*.125 ? 'top' : line.y > p.height*.88 ? 'bottom' : '';
      if (!edge) continue;
      const number = line.text.match(folio);
      if (number) {
        p.folio = Number(number[1].normalize('NFKC'));
        line.drop = true;
        continue;
      }
      if (line.height > em*1.15 || line.text.length > 46) continue;
      const label = key(line.text.replace(/^[\d\s.·-]+|[\d\s.·-]+$/gu, ''));
      if (!label) continue;
      line.furniture = edge + ':' + label;
      signatures.add(line.furniture);
      if (label === key(bookTitle) && line.height < em*.92) line.drop = true;
    }
    for (const id of signatures) seen.set(id,(seen.get(id)||0)+1);
  }
  for (const p of pages) {
    p.lines = p.lines.filter(l => !l.drop && !(l.furniture && seen.get(l.furniture)>=2 &&
      (l.height<em*.9 || l.y<p.height*.078 || l.y>p.height*.94)));
  }
}

function chapterLabel(line, em, first) {
  const t = line.text;
  if (t.length > 42 || /[，,。；;！？!?]$/.test(t) || /[.…·]{2,}\s*\d+$/.test(t)) return '';
  const m = t.match(numbered);
  const display = line.height >= em*1.26;
  const center = Math.abs((line.x+line.right)/2 - 500)<100;
  if (m && (display || center || (first && t.length<=20))) {
    if (!display && /[，。；：]/.test(m[2])) return '';
    return m[1] + (m[2] ? ' ' + m[2] : '');
  }
  if (named.test(t) && (first || display || center)) return t;
  if (first && display && center && t.length<=25 && han.test(t) && !/[，。；：]/.test(t)) return t;
  return '';
}

function pageMetrics(p, book) {
  const body = p.lines.filter(l => l.text.length>=8 && l.height>=book.em*.86 && l.height<book.em*1.25);
  const left = body.length >= 3 ? quantile(body.map(l=>l.x), .12) : book.left;
  const right = body.length >= 4 ? quantile(body.map(l=>l.right), .90) : book.right;
  const gaps = [];
  for (let i=1;i<body.length;i++) {
    const gap = body[i].y-body[i-1].y;
    if (gap > book.em*.95 && gap < book.em*2.7) gaps.push(gap);
  }
  return { left, right, step:median(gaps,book.em*1.72) };
}

// Identify contiguous printed contents leaves. Use their folios only when
// at least two entries map monotonically into the subsequent logical pages.
// A physical landscape PDF can have two independent printed page numbers.
function indexPrintedContents(pages) {
  const labels=new Map(), skip=new Set();
  const entry = /^(.*?)(?:[.．·•…‥—_\s-]+|(?<=[\p{Script=Han}）】》]))([0-9０-９]{1,4})$/u;
  for (let k=0;k<pages.length;k++) {
    if (!pages[k].lines.slice(0,3).some(l=>contents.test(l.text))) continue;
    const items=[];
    let end=k;
    for (;end<pages.length;end++) {
      const lines=pages[end].lines.filter(l=>!contents.test(l.text));
      const rows=[];
      for (const l of lines) {
        const m=l.text.match(entry);
        if (!m || !m[1] || m[1].length>48 || terminal.test(m[1])) continue;
        const parts=m[1].match(numbered);
        const title=parts ? parts[1]+(parts[2]?' '+parts[2]:'') : m[1].trim();
        rows.push({title, folio:Number(m[2].normalize('NFKC'))});
      }
      if (rows.length<2 || rows.length<lines.length*.6) break;
      items.push(...rows);
    }
    if (!items.length) {
      // A short, unpaginated index can consist only of chapter names.
      const lines=pages[k].lines.filter(l=>!contents.test(l.text));
      if (lines.length>=2 && lines.every(l=>numbered.test(l.text) && !terminal.test(l.text)) &&
          pages.slice(k+1).some(p=>p.lines.length)) skip.add(k);
      continue;
    }
    if (!pages.slice(end).some(p=>p.lines.length)) break;
    for (let i=k;i<end;i++) skip.add(i);
    const positions=new Map();
    for (let i=end;i<pages.length;i++) {
      const n=pages[i].folio;
      if (n && !positions.has(n)) positions.set(n,i);
    }
    let previous=end-1;
    const matches=[];
    for (const {title,folio} of items) {
      const i=positions.get(folio);
      if (i>previous && pages[i].lines.length) {
        matches.push([i,title]);
        previous=i;
      }
    }
    if (matches.length>=2) for (const [i,title] of matches) labels.set(i,title);
    k=end-1;
  }
  return {labels,skip};
}
// Capture a small rectangle per logical page occupied by this paragraph.
// A spread can contain two separate rectangles on the same PDF page.
function recordLine(block, p, line, start) {
  const unit = v=>Math.max(0,Math.min(10000,Math.round(v*10000)));
  const part = p.side ? .5 : 1, offset = p.side===2 ? .5 : 0;
  const left=unit(offset+line.x/1000*part), right=unit(offset+line.right/1000*part);
  const top=unit((line.y-line.height*.57)/p.height), bottom=unit((line.y+line.height*.57)/p.height);
  if (!(left<right && top<bottom)) return;
  const rects=block.rects ||= [];
  const prev=rects.at(-1);
  if (start || !prev) {
    rects.push({page:p.pdfPage,left,right,top,bottom});
  } else {
    prev.left=Math.min(prev.left,left);
    prev.right=Math.max(prev.right,right);
    prev.bottom=Math.max(prev.bottom,bottom);
  }
}

export function reflowPages(input, {bookTitle='', outline=[], onBlank}={}) {
  const pages = input.map(p=>({...p, lines:p.lines.map(l=>({...l,text:compact(l.text)})).filter(l=>l.text)}));
  const all = pages.flatMap(p=>p.lines);
  const prose = all.filter(l=>l.text.length>=8 && l.right-l.x>250);
  const em = median((prose.length ? prose : all).map(l=>l.height).filter(h=>h>5),26);
  const book = { em, left: quantile(prose.map(l=>l.x),.12,120), right:quantile(prose.map(l=>l.right),.9,880) };
  stripFurniture(pages,em,bookTitle);
  const printed=indexPrintedContents(pages);
  const chapters = [];
  const byPage = new Map();
  for (const mark of outline) {
    if (mark.title && mark.pdfPage && !contents.test(compact(mark.title)) && !byPage.has(mark.pdfPage))
      byPage.set(mark.pdfPage,compact(mark.title));
  }
  let chapter, last, previousLine;
  const open = (title,page) => {
    if (chapter && !chapter.paragraphs.length) {
      if (key(chapter.titleOrig) === key(title)) return;
      chapter.paragraphs.push({kind:'heading',text:chapter.titleOrig,page:chapter.startPage,endPage:chapter.startPage});
    }
    chapter = {titleOrig:title, startPage:page, endPage:page, paragraphs:[]};
    chapters.push(chapter);
    last = previousLine = null;
  };
  const append = (kind, text, page) => {
    if (!chapter) open('正文',page);
    chapter.endPage=page;
    last={kind,text,page,endPage:page};
    chapter.paragraphs.push(last);
  };
  let firstBody = true;
  for (let k=0;k<pages.length;k++) {
    const p = pages[k], n = p.pdfPage;
    const lines = p.lines;
    if (!lines.length) {
      onBlank?.(p);
      continue;
    }
    if (printed.skip.has(k)) continue;
    const metrics = pageMetrics(p,book);
    let prevOnPage = null, footnote=null;
    const mark = (outline.length>=2 && byPage.get(n)) || printed.labels.get(k);
    byPage.delete(n);
    if (mark && !chapterLabel(lines[0],em,true) && key(mark)!==key(bookTitle)) {
      open(mark,n);
      if (key(lines[0].text)===key(mark)) lines.shift();
    }
    for (let i=0;i<lines.length;i++) {
      let l=lines[i];
      const t=l.text;
      let label = chapterLabel(l,em,i===0);
      if (label && !numbered.test(label) && key(label)===key(bookTitle) && firstBody && lines.length<=2) continue;
      if (label && numbered.test(label) && !label.match(numbered)[2]) {
        const sub = lines[i+1];
        if (sub && !numbered.test(sub.text) && sub.text.length<=24 && !terminal.test(sub.text) &&
            (sub.height>em*1.15 || Math.abs((sub.x+sub.right)/2-500)<75)) {
          label+=' '+sub.text;
          l=sub;
          i++;
        }
      }
      if (label) {
        open(label,n);
        prevOnPage=l;
        firstBody=false;
        continue;
      }
      firstBody=false;
      const indent=l.x-metrics.left;
      const gap = prevOnPage ? l.y-prevOnPage.y : 0;
      const note = l.y>p.height*.68 && l.height<em*.86 && /^(?:[①-⑳㉑-㉟*†]|\[?\d{1,3}[.\]、]|注[：:])/.test(t);
      // Keep notes separately. Do not let a bottom-of-page footnote
      // interrupt a body paragraph that continues on the next page.
      if (note || (footnote && l.height<em*.88 && gap<metrics.step*1.4)) {
        if (!chapter) open('正文',n);
        if (note) {
          footnote={kind:'footnote',text:t,page:n,endPage:n};
          chapter.paragraphs.push(footnote);
          chapter.endPage=n;
        } else footnote.text=concat(footnote.text,t);
        recordLine(footnote,p,l,note);
        prevOnPage=l;
        continue;
      }
      footnote=null;
      const heading = t.length<40 && !terminal.test(t) &&
        (l.height>em*1.24 || /^(?:第[一二三四五六七八九十百\d]+节|[一二三四五六七八九十]+、)/.test(t));
      const kind = heading ? 'heading' : 'paragraph';
      const newLine = !last || kind!=='paragraph' || last.kind!=='paragraph' ||
        (indent > em*.82 && indent < em*4.3) || gap>metrics.step*1.42 ||
        /^(?:[•◆●]|[（(][一二三四五六七八九十\d]+[)）]|\d+[.、]\D)/.test(t) ||
        (previousLine && (previousLine.right < previousLine.margin - em*1.65 ||
          (!prevOnPage && terminal.test(last.text) && previousLine.right < previousLine.margin-em*.7)));
      if (newLine) {
        if (chapter && chapter.titleOrig.startsWith('正文') && n-chapter.startPage>=20) open('正文 · 第 '+n+' 页',n);
        append(kind,t,n);
      } else {
        last.text=concat(last.text,t);
        last.endPage=n;
        chapter.endPage=n;
      }
      recordLine(last,p,l,newLine || !prevOnPage);
      previousLine={right:l.right,margin:metrics.right};
      prevOnPage=l;
    }
  }
  if (chapter && !chapter.paragraphs.length) {
    const only=chapters.pop();
    const prior=chapters.at(-1);
    if (prior) {
      prior.paragraphs.push({kind:'heading',text:only.titleOrig,page:only.startPage,endPage:only.startPage});
      prior.endPage=only.startPage;
    } else {
      chapters.push({...only,titleOrig:'正文',paragraphs:[
        {kind:'paragraph',text:only.titleOrig,page:only.startPage,endPage:only.startPage}
      ]});
    }
  }
  return chapters;
}
