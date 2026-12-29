import test from 'node:test';
import assert from 'node:assert/strict';
import {scanLines,reflowPages,digitalLines} from '../web/scan-layout.js';
import {classifyPages} from '../web/scan-ocr.js';
import {parsePdfDocument} from '../web/pdf-parser.js';
import {viewLabels,bookViews,readingStyle,readingProgress,resolveChapter,resolveBlock} from '../web/reader-state.js';

test('reading and translation views survive switching and migrate legacy records',()=>{
  assert.deepEqual(bookViews({mode:'read'}),{workspace:'read',read:'orig_only',translate:'bilingual'});
  assert.deepEqual(bookViews({mode:'zh_focus'}),{workspace:'translate',read:'orig_only',translate:'zh_focus'});
  assert.deepEqual(bookViews({mode:'read',readView:'zh_focus',translateView:'orig_only'}),{workspace:'read',read:'zh_focus',translate:'orig_only'});
  assert.deepEqual(bookViews({mode:'bad',readView:'bad',translateView:'bad'}),bookViews());
  assert.deepEqual(viewLabels('en-US','简体中文'),{orig_only:'英文',zh_focus:'中文',bilingual:'对照'});
  assert.deepEqual(viewLabels('zh','en'),{orig_only:'中文',zh_focus:'英文',bilingual:'对照'});
  assert.deepEqual(viewLabels('zh','zh-CN'),{orig_only:'原文',zh_focus:'译文',bilingual:'对照'});
  assert.deepEqual(viewLabels('auto','德语'),{orig_only:'原文',zh_focus:'德文',bilingual:'对照'});
});

const line=(text,y,x=100,right=900,height=30)=>({text,x,right,y,height});
const page=(pdfPage,...lines)=>({pdfPage,height:1400,lines});

test('Chinese scan rejoins quoted fragments on one baseline without splitting Latin words',()=>{
  const word=(text,x,y,w,h=26)=>({text,x,y,w,h});
  const rows=scanLines({width:1000,lines:[
    [word('“ 第一',235,110,78,16),word('场',317,102,25)],
    [word('他说：',100,101,90)],
    [word('A',100,145,16),word('Film',135,145,50),word('片段',200,144,60)]
  ]});
  assert.deepEqual(rows.map(l=>l.text),['他说：“第一场','A Film片段']);
  assert.equal(rows[0].right,342);
});

test('markers, indent, page numbers, chapter openers and physical page provenance',()=>{
  const pages=[
    page(1,line('电影读本',80,120,330,18),line('第 一 章',205,430,570,54),line('电影院',290,400,600,40),
      line('第一段的前半句，',400,159),line('接着写这一页的内容和',450),line('— 1 —',1310,467,531,20)),
    page(2,line('电影读本',80,120,330,18),line('后半句。',205,100,322),line('第二个独立的段落。',255,158,462),line('2',1310,467,531,20)),
    page(3,line('电影读本',80,120,330,18),line('第二章 人群',200,314,692,60),line('后来，窗外开始下雨。',350,158,528))
  ];
  const chapters=reflowPages(pages);
  assert.equal(chapters.length,2);
  assert.equal(chapters[0].titleOrig,'第一章 电影院');
  assert.deepEqual(chapters[0].paragraphs.map(p=>p.text),['第一段的前半句，接着写这一页的内容和后半句。','第二个独立的段落。']);
  assert.equal(chapters[0].paragraphs[0].endPage,2);
  assert.equal(chapters[1].startPage,3);
});

test('text-layer page geometry uses top-down points and does not need OCR',()=>{
  const p={pageWidth:500,pageHeight:800,lines:[{text:'人 与 电 影 走 进 了 我 们 的 生 活 。 这 是 正 文 。',x:50,endX:420,y:715,fontSize:15}]};
  assert.equal(digitalLines(p)[0].x,100);
  assert.equal(digitalLines(p)[0].text,'人与电影走进了我们的生活。这是正文。');
  assert.deepEqual(classifyPages([p]),[false]);
  assert.deepEqual(classifyPages([p],true),[true]);
  const blank={lines:[]};
  assert.deepEqual(classifyPages([blank,blank]),[true,true]);
  const english={lines:[{text:'Only read the text layer of ordinary English books.'}]};
  assert.equal(classifyPages([blank,english,english,english]),null);
});

test('reader restores an anchor when paragraphs and chapter numbers shift',()=>{
  const book={chapters:[{number:1,origChars:100,startPage:2,endPage:3},{number:2,origChars:300,startPage:4,endPage:9}]};
  const pos={chapter:1,page:5,block:'c1-b1',anchor:'重排的'};
  assert.equal(resolveChapter(book,pos),2);
  assert.equal(resolveBlock([{id:'c1-b1',orig:'其他'}, {id:'c2-b3',orig:'重排的段落',sourcePage:5}],pos).id,'c2-b3');
  assert.equal(readingProgress(book,2,.5),.625);
  assert.equal(readingProgress(book,2,2),1);
  assert.equal(readingStyle({font:'unknown',size:-10}).size,14);
  assert.deepEqual(readingStyle({tone:'dark'}),readingStyle());
});

test('a two-leaf printed contents maps missing chapter headings by folio, even in spreads',()=>{
  const entry=(name,n)=>line(name+' …… '+n,150+n*60,120,882,28);
  const leaf=(phys,folio,side)=>({...page(phys,
    line('这是原本应该出现在正文里的段落。',220,150,890),
    line('— '+folio+' —',1310,467,531,20)),side});
  const result=reflowPages([
    page(1,line('目 录',125,410,570,51),entry('第 1 章 江畔',1),entry('第二章 码头',2)),
    page(1,entry('第三章 电影院',3),entry('后记',4)),
    leaf(2,1,1),leaf(2,2,2),leaf(3,3,1),leaf(3,4,2)
  ]);
  assert.deepEqual(result.map(ch=>ch.titleOrig),['第1章 江畔','第二章 码头','第三章 电影院','后记']);
  assert.deepEqual(result.map(ch=>ch.startPage),[2,2,3,3]);
  assert.ok(result[0].paragraphs[0].rects[0].right<5000);
  assert.ok(result[1].paragraphs[0].rects[0].left>5000);
  assert.equal(result.flatMap(ch=>ch.paragraphs).length,4);
});

test('multi-line footnotes do not break cross-page sentences or leak into prose',()=>{
  const pages=[
    page(7,line('第一章 海边',180,280,650,50),line('他们一直走到海边才发现，',300,158),
       line('岸上系着的小船还在等着',350),line('① 船的名称源自',1130,100,680,20),
       line('当地的习惯说法。',1160,120,420,20)),
    page(8,line('最后一位乘客上船。',180,100,510),line('第二段是新的内容。',240,162,490))
  ];
  const blocks=reflowPages(pages)[0].paragraphs;
  assert.deepEqual(blocks.map(b=>b.kind),['paragraph','footnote','paragraph']);
  assert.equal(blocks[0].text,'他们一直走到海边才发现，岸上系着的小船还在等着最后一位乘客上船。');
  assert.equal(blocks[0].endPage,8);
  assert.deepEqual(blocks[0].rects.map(r=>r.page),[7,8]);
  assert.equal(blocks[1].text,'① 船的名称源自当地的习惯说法。');
});

test('blank leaves are reported after removing page numbers and repeated edges',()=>{
  const blanks=[];
  const pages=[
    page(3,line('页眉',70,110,240,20),line('这里是正文的首段，前面是标题。',220)),
    page(4,line('页眉',70,110,240,20),line('— 4 —',1320,440,530,22))
  ];
  const text=reflowPages(pages,{onBlank:p=>blanks.push(p.pdfPage)});
  assert.deepEqual(blanks,[4]);
  assert.equal(text[0].paragraphs.length,1);
  assert.equal(pages[1].lines.length,2);
});

test('automatic detection keeps isolated mixed leaves and sparse foreign text separate',()=>{
  const zh={lines:[{text:'这里有完整的中文内容，可以直接读取文字层。'}]};
  const en={lines:[{text:'Only the final page has a few English sentences.'}]};
  const blank={lines:[]};
  assert.equal(classifyPages([...Array(20).fill(blank),en]),null);
  const stamped=Array.from({length:300},(_,i)=>({lines:[{text:String(i+1)}]}));
  assert.ok(classifyPages(stamped).every(Boolean));
  assert.deepEqual(classifyPages([...Array(20).fill(zh),blank]),[...Array(20).fill(false),true]);
  const right={offsetX:500,pageWidth:500,pageHeight:700,lines:[{text:'文字',x:555,endX:785,y:611,fontSize:14}]};
  assert.equal(digitalLines(right)[0].x,110);
});

test('landscape pages can be kept intact or split explicitly, including very short books',async()=>{
  const pdf={numPages:2,async getPage(){return {
    getViewport:()=>({width:1200,height:850}),getTextContent:async()=>({items:[]})
  }}};
  const count=async opts=>(await parsePdfDocument(pdf,{...opts,readPages:raw=>({logical:raw.length})})).logical;
  assert.equal(await count({}),4);
  assert.equal(await count({singlePage:true}),2);
  assert.equal(await count({spreadSplit:true}),4);
});
