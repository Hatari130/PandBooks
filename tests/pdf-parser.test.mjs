import test from 'node:test';
import assert from 'node:assert/strict';
import {
  buildChaptersFromPages, buildPageStructure, detectPrintedContents, extractCleanOutline,
  extractGeometricLines, joinPageMarkdowns, parsePdfDocument, stripBookRunningHeadersFooters
} from '../web/pdf-parser.js';

const profile = { bodySize: 10, medianDy: 13, typicalIndent: 16, indentMin: 9, isNoisyOCR: false };
const span = (str, x, y, scale = 10, width = str.length * 5) =>
  ({ str, transform: [scale, 0, 0, scale, x, y], width, height: scale });
const line = (text, y, fontSize = 10, x = 35, endX = 365) =>
  ({ text, plainText: text, fontSize, x, endX, y });
const page = (pdfPage, text, topHead = '', printedPageNum = null) =>
  ({ pdfPage, text, topHead, printedPageNum, plainLines: text.split('\n').map(s => s.replace(/^#+\s*/, '')) });

test('small digits on the baseline stay in the TOC, elevated digits attach to prose', () => {
  const lines = extractGeometricLines([
    span('9.', 30, 440), span('1', 40, 440, 6, 3), span('Long heading', 47, 440),
    span('97', 330, 440, 7), span('A sentence.', 30, 410), span('4', 85, 414, 6)
  ]);
  assert.deepEqual(lines.map(l => l.text), ['9.1 Long heading 97', 'A sentence.<sup>4</sup>']);
});

test('an isolated folio cannot take a line of prose or a numbered footnote with it', () => {
  const raw = ['I am still reading the page', 'The previous paragraph ends with I', '67 A bibliographic note.']
    .map((s, i) => ({ pageHeight: 600, lines: [
      line('I remember the picture', 540), line('A line below the first one ' + i, 527),
      line(s, 62, i === 2 ? 8 : 10), line(String(i + 31), 52, 7)
    ] }));
  // Avoid manufacturing a repeated header in the fixture.
  raw[1].lines[0] = line('I still remember the original', 540);
  raw[2].lines[0] = line('My recollection starts here', 540);
  stripBookRunningHeadersFooters(raw);
  assert.deepEqual(raw.map(p => p.lines.length), [3, 3, 3]);
  assert.deepEqual(raw.map(p => p.printedPageNum), [31, 32, 33]);
  assert.equal(raw[2].lines.at(-1).text, '67 A bibliographic note.');
});

test('large chapter title survives matching running heads and wraps once', () => {
  const body = [line('Here is the beginning of some prose.', 430), line('This is another sentence.', 417)];
  const pages = [
    { pageHeight: 600, lines: [line('1 THE CAMERA', 530, 18), line('IN MOTION', 508, 18, 76), ...body] },
    ...[2, 3, 4].map(n => ({ pageHeight: 600, lines: [line('The Camera in Motion ' + n, 561, 8), ...body] }))
  ];
  stripBookRunningHeadersFooters(pages, ['The Camera in Motion']);
  assert.deepEqual(pages.map(p => p.lines.length), [4, 2, 2, 2]);
  const result = buildPageStructure(pages[0].lines, 600, 400, profile);
  assert.equal(result.topHead, '1 THE CAMERA IN MOTION');
  assert.match(result.markdown, /^## 1 THE CAMERA IN MOTION\n\nHere is/);
});

test('a folio printed beside a footnote is removed without losing the note', () => {
  const notes = extractGeometricLines([
    span('22', 34, 35, 10), span('2', 64, 35, 5, 3), span('See the example.', 70, 35, 8)
  ]);
  const pages = [
    { pageHeight: 600, lines: [line('First line from the main body text.', 460), line('Next line', 447), line('Last one', 74), ...notes] },
    { pageHeight: 600, lines: [line('Next page', 452), line('23', 35, 8)] }
  ];
  stripBookRunningHeadersFooters(pages);
  assert.equal(pages[0].printedPageNum, 22);
  assert.deepEqual(buildPageStructure(pages[0].lines, 600, 400, profile).footnotes, ['2 See the example.']);
});

test('page breaks cannot insert footnotes in the middle of a word or a sentence', () => {
  const joined = joinPageMarkdowns([
    { text: 'The cam-', footnotes: ['1 First note.'] },
    { text: 'era pans', footnotes: ['2 Second note.'] },
    { text: 'toward the right.\n\nA new paragraph.' }
  ]);
  assert.equal(joined, 'The camera pans toward the right.\n\n> [!NOTE] 1 First note.\n\n> [!NOTE] 2 Second note.\n\nA new paragraph.');
  assert.equal(joinPageMarkdowns([{text: '> The cam-'}, {text: '> era moves.'}]), '> The camera moves.');
});

test('raised endnote labels remain attached to the notes, even when text is full-size', () => {
  const items = [span('Previous paragraph.', 30, 525, 12)];
  for (let i = 1; i <= 3; i++) {
    const y = 490 - i * 14;
    items.push(span(String(i), 30, y + 5, 7, 3), span('Note text.', 37, y, 12));
  }
  const lines = extractGeometricLines(items);
  const result = buildPageStructure(lines, 600, 400, { ...profile, bodySize: 12 });
  assert.deepEqual(result.markdown.split('\n\n'), [
    'Previous paragraph.', '> [!NOTE] 1 Note text.', '> [!NOTE] 2 Note text.', '> [!NOTE] 3 Note text.'
  ]);
});

test('CJK prose joins without artificial spaces and does not swallow a new chapter', () => {
  const pages = [
    page(1, '## 第一章 光影\n\n画面在此'),
    page(2, '继续。\n\n## 第二章 声音\n\n下一章。')
  ];
  const out = buildChaptersFromPages(pages, [], 2);
  assert.deepEqual(out.map(c => c.markdown), ['画面在此继续。', '下一章。']);
});

test('an imprint with a DOI is separated from a genuine note directly above it', () => {
  const p = { pageHeight: 660, lines: [
    line('Some unbroken main text begins here', 540), line('Another sentence.', 527),
    line('With a reference.', 160), line('1 See the first source.', 122, 8),
    line('Research in Film. City:', 82, 8), line('University Press, 2024', 71, 8),
    line('doi 10.5678/paper', 60, 8)
  ] };
  stripBookRunningHeadersFooters([p]);
  assert.deepEqual(buildPageStructure(p.lines, 660, 400, profile).footnotes, ['1 See the first source.']);
});

test('printed TOC matches actual openers, keeps unlisted preface and excludes back index', () => {
  const pages = Array.from({ length: 23 }, (_, i) => page(i + 1, 'Ordinary text on page ' + (i + 1) + '.', '', i - 1));
  pages[0] = page(1, 'CONTENTS\nThe Opening 1\nThe second\nstory 6\nThe Last Essay 13\nIndex 20');
  pages[1] = page(2, '## PREFACE\n\nImportant prefatory words.', 'PREFACE');
  pages[2] = page(3, '## 1 The Opening\n\nStart here.', '1 The Opening');
  pages[7] = page(8, '## 2 The second story\n\nAnother chapter.', '2 The second story');
  pages[17] = page(18, '## 3 The Last Essay\n\nEnd here.', '3 The Last Essay');
  pages[21] = page(22, '## Index\n\nIndex content.', 'Index');
  const out = detectPrintedContents(pages);
  assert.deepEqual(out.map(c => c.startPage), [2, 3, 8, 18]);
  assert.equal(out[1].titleOrig, '1 The Opening');
  assert.equal(out[2].titleOrig, '2 The second story');
  assert.match(out[2].markdown, /page 17/);
  assert.equal(out[3].endPage, 21);
  assert.doesNotMatch(out[3].markdown, /Index|The Last Essay/);
});

test('a mid-page essay heading divides text at the exact block, preserving both sides', () => {
  const pages = [page(1, '## INTRODUCTION\n\nFirst page.'), page(2,
    'End of first essay.\n\n## A SECOND ESSAY\n\nBeginning of second essay.'), page(3, 'Conclusion of this essay.')];
  const out = buildChaptersFromPages(pages, [], 3);
  assert.deepEqual(out.map(c => [c.startPage, c.endPage]), [[1, 2], [2, 3]]);
  assert.match(out[0].markdown, /End of first essay\.$/);
  assert.match(out[1].markdown, /^Beginning of second essay/);
  assert.doesNotMatch(out[0].markdown, /Beginning/);
});

test('two bookmarks on the same physical spread can address different halves', async () => {
  const toc = await extractCleanOutline({
    getOutline: async () => [{title: 'First chapter', dest: [0]}, {title: 'Second chapter', dest: [0]}]
  });
  const out = buildChaptersFromPages([
    page(1, '## First chapter\n\nLeft side.', 'First chapter'),
    page(1, '## Second chapter\n\nRight side.', 'Second chapter')
  ], toc, 1);
  assert.deepEqual(out.map(c => c.markdown), ['Left side.', 'Right side.']);
});

test('image-only PDF signals OCR fallback and releases each page', async () => {
  let cleaned = 0;
  const result = await parsePdfDocument({
    numPages: 2, getOutline: async () => [], getMetadata: async () => ({}),
    getPage: async () => ({ getViewport: () => ({width: 410, height: 600}),
      getTextContent: async () => ({items: []}), cleanup: () => cleaned++ })
  });
  assert.equal(cleaned, 2);
  assert.equal(result.emptyScan, true);
  assert.deepEqual(result.chapters, []);
});
