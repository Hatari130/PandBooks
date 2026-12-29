import { scanLines, digitalLines, reflowPages } from './scan-layout.js';

export function classifyPages(raw, force=false) {
  const samples = raw.map(p=>p.lines.map(l=>l.plainText || l.text).join(''));
  const counts = samples.map(s=>(s.match(/[\p{L}\p{N}]/gu)||[]).length);
  const han = samples.reduce((n,s)=>n+(s.match(/[\p{Script=Han}]/gu)||[]).length,0);
  const kana = samples.some(s=>(s.match(/[\u3040-\u30ff]/g)||[]).length>=5);
  const total = counts.reduce((n,v)=>n+v,0);
  const chinese = han>=4 && han>total*.4 && !kana;
  // Leave foreign text-layer documents (even very sparse books) with the
  // original PDF parser. One isolated scanned sheet in a Chinese book matters.
  const hasLatinProse = samples.some(s=>/\b[a-z]{2,}(?:[\s,.;:!?]+[a-z]{2,}){3,}\b/i.test(s));
  // A page-number-only layer can exceed a book-wide threshold on long scans.
  const scan = !kana && !hasLatinProse &&
    (total < Math.min(200, raw.length*14) || counts.every(n=>n<16));
  if (!force && !scan && !chinese) return null;
  return raw.map((p,i)=>force || counts[i]<16);
}

// A short section title, a blank verso and a scan can have the same text
// count. Inspect only ambiguous pages in a text-layer volume. Never replace
// an existing typeset heading merely because it has fewer than 16 characters.
async function containsImage(pdf, pageNumber, ops) {
  const page = await pdf.getPage(pageNumber);
  try {
    const list=await page.getOperatorList();
    return list.fnArray.some(fn=>fn===ops.paintImageXObject || fn===ops.paintInlineImageXObject ||
      fn===ops.paintImageMaskXObject || fn===ops.paintImageXObjectRepeat);
  } finally {
    page.cleanup?.();
  }
}

async function renderGray(page, viewport, offset, width, height, signal) {
  const canvas = document.createElement('canvas');
  canvas.width=width;
  canvas.height=height;
  const ctx = canvas.getContext('2d',{alpha:false,willReadFrequently:true});
  const task=page.render({canvasContext:ctx, viewport, transform:[1,0,0,1,-offset,0],background:'white'});
  const cancel=()=>task.cancel();
  signal?.addEventListener('abort',cancel,{once:true});
  try {
    await task.promise;
    signal?.throwIfAborted();
    const pixels=ctx.getImageData(0,0,width,height).data;
    const gray=new Uint8Array(width*height);
    for (let i=0,j=0;i<gray.length;i++,j+=4)
      gray[i]=(pixels[j]*77 + pixels[j+1]*150 + pixels[j+2]*29 + 128) >> 8;
    return gray;
  } finally {
    signal?.removeEventListener('abort',cancel);
    canvas.width=canvas.height=1;
  }
}

async function recognize(pdf,p,side,book,api,signal) {
  const page=await pdf.getPage(p.pdfPage);
  try {
    const original = page.getViewport({scale:1});
    const width=original.width/(side ? 2 : 1);
    const scale=Math.min(2050/original.height,1800/width);
    const viewport=page.getViewport({scale});
    const w=Math.round(viewport.width/(side?2:1)), h=Math.round(viewport.height);
    const path='/api/ocr/page?'+new URLSearchParams({
      bookId:book.id,revision:book.parseRevision||'',page:p.pdfPage,side,width:w,height:h
    });
    const cached=await api(path,{signal});
    if (cached?.lines) return cached;
    const gray=await renderGray(page,viewport,side===2?w:0,w,h,signal);
    return await api(path,{method:'POST',headers:{'Content-Type':'application/octet-stream'},body:gray,signal});
  } finally {
    page.cleanup?.();
  }
}

// Run only when needed. No automatic fallback to a remote OCR service.
export async function readBookPages({pdf,raw,outline,book,api,signal,onProgress,force,ops}) {
  const mask=classifyPages(raw,force);
  if (!mask) return null;
  const pages=[], read=new Set(), unread=new Set();
  let completed=0;
  if (!force && ops && raw.some(p=>p.lines.length)) {
    const images=new Map();
    for (let i=0;i<raw.length;i++) {
      if (!mask[i]) continue;
      signal?.throwIfAborted();
      const n=raw[i].pdfPage;
      if (!images.has(n)) images.set(n,await containsImage(pdf,n,ops));
      if (!images.get(n)) mask[i]=false;
    }
  }
  const total=mask.filter(Boolean).length;
  if (total) {
    const {languages}=await api('/api/ocr/languages',{signal});
    if (!languages?.some(tag=>tag.toLowerCase().startsWith('zh'))) {
      throw new Error('未安装 Windows 中文 OCR。请在系统语言选项中安装中文光学字符识别组件，或手动选择云端 OCR。');
    }
  }
  for (let i=0;i<raw.length;i++) {
    signal?.throwIfAborted();
    const p=raw[i];
    const side=raw[i-1]?.pdfPage===p.pdfPage ? 2 : raw[i+1]?.pdfPage===p.pdfPage ? 1 : 0;
    let lines;
    if (mask[i]) {
      onProgress('本机识别第 '+p.pdfPage+' / '+pdf.numPages+' 页'+(side===1?' · 左页':side===2?' · 右页':''),28+completed/total*60);
      try {
        const page=await recognize(pdf,p,side,book,api,signal);
        lines=scanLines(page);
      } catch (e) {
        signal?.throwIfAborted();
        throw new Error('第 '+p.pdfPage+' 页识别未完成 · '+e.message);
      }
      completed++;
      read.add(p.pdfPage);
    } else {
      lines=digitalLines(p);
    }
    pages.push({pdfPage:p.pdfPage,side,scanned:mask[i],height:1000*p.pageHeight/p.pageWidth,lines});
  }
  onProgress('正在整理页眉、段落和章节…',93);
  const chapters=reflowPages(pages,{bookTitle:book.titleOrig||'',outline,
    onBlank:p=>{if (p.scanned) unread.add(p.pdfPage);}});
  return {chapters,ocrPages:read.size,unreadPages:[...unread],emptyScan:!chapters.length};
}
