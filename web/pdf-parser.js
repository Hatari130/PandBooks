/*
 * 幕间 · Book-Adaptive PDF Layout & Chapter Engine
 *
 * Designed to handle diverse PDF book formats without per-book hardcoding:
 *  - Modern university-press monographs (indented first lines, mirrored margins, footnotes, small-caps headers)
 *  - Airy / blank-line separated essays & anthologies (zero indent, wide leading, ALL-CAPS essay headers)
 *  - Multi-page hierarchical printed TOCs (Parts -> Chapters -> 1.1 Subsections)
 *  - Skewed / OCR'd scanned books (tilted baselines, jittery bounding-box font sizes, broken ligatures)
 *  - 2-page spread scans (auto mid-gutter splitting)
 */

export function cleanPdfText(raw = '') {
  let s = String(raw).replace(/\u00ad/g, '');
  s = s
    .replace(/\uFB00/g, 'ff')
    .replace(/\uFB01/g, 'fi')
    .replace(/\uFB02/g, 'fl')
    .replace(/\uFB03/g, 'ffi')
    .replace(/\uFB04/g, 'ffl')
    .replace(/[\uFB05\uFB06]/g, 'st');
  // Fix Adobe/University-Press broken ligatures: U+00A4 (¤) -> fi, U+00AE (®) -> fl
  s = s.replace(/(?<=[A-Za-z])\u00A4|\u00A4(?=[A-Za-z])/g, 'fi');
  s = s.replace(/(?<=[A-Za-z])\u00AE|\u00AE(?=[A-Za-z])/g, 'fl');
  return s;
}

export function normLoose(s = '') {
  return String(s)
    .toLowerCase()
    .replace(/<sup>[^<]{1,24}<\/sup>/gi, '')
    .replace(/[^a-z0-9\u3040-\u9fff]+/g, '');
}

function stripSupTags(s = '') {
  return String(s).replace(/<sup>([^<]{1,24})<\/sup>/gi, ' $1 ').replace(/\s+/g, ' ').trim();
}

function median(arr) {
  if (!arr || arr.length === 0) return 0;
  const s = [...arr].sort((a, b) => a - b);
  return s[Math.floor(s.length / 2)];
}

function percentile(arr, p) {
  if (!arr || arr.length === 0) return 0;
  const s = [...arr].sort((a, b) => a - b);
  const idx = Math.min(s.length - 1, Math.max(0, Math.floor(s.length * p)));
  return s[idx];
}

function isSpacedContentsWord(text = '') {
  const compact = String(text).replace(/\s+/g, '').toLowerCase();
  return /^(?:tableof)?contents$|^目次$|^目[录錄]$/.test(compact);
}

function isFrontOrJunkTitle(title = '') {
  const t = String(title).trim();
  if (!t) return true;
  if (isSpacedContentsWord(t)) return true;
  const compact = t.replace(/\s+/g, ' ').toLowerCase();
  return /^(?:cover|front\s*cover|back\s*cover|half\s*title|title\s*page|copyright|colophon|list\s+of\s+(?:illustrations|figures|tables|plates|abbreviations)|illustrations|figures|plates|front\s*matter|back\s*matter|about\s+the\s+author|also\s+by|dedication|epigraph|blank\s*page)$/i.test(compact);
}

/* ==================== Pass 1: Skew-Tolerant & Superscript-Aware Line Extraction ==================== */
export function extractGeometricLines(items) {
  const spans = [];
  for (const it of items || []) {
    if (!it.str || !it.str.trim() || !it.transform) continue;
    const x = it.transform[4];
    const y = it.transform[5];
    const fontSize = Math.max(5, Math.hypot(it.transform[0], it.transform[1]) || it.height || 10);
    spans.push({ str: cleanPdfText(it.str), x, y, w: Math.max(0, it.width || 0), fontSize, isSup: false });
  }
  if (spans.length === 0) return [];

  const bodySamples = spans.filter((s) => s.str.trim().length >= 4).map((s) => s.fontSize);
  const pageBodySize = bodySamples.length > 0 ? median(bodySamples) : 10;

  const normalSpans = [];
  const supCandidates = [];
  for (const sp of spans) {
    const t = sp.str.trim();
    if (/^(?:\d{1,3}|st|nd|rd|th|[*†‡§])$/.test(t) && sp.fontSize <= pageBodySize * 0.84) {
      supCandidates.push(sp);
    } else {
      normalSpans.push(sp);
    }
  }

  // Step A: Cluster normal spans into visual lines (tolerant of slight page skew on scanned PDFs)
  const baseTol = Math.max(3.6, pageBodySize * 0.42);
  normalSpans.sort((a, b) => (Math.abs(b.y - a.y) > baseTol ? b.y - a.y : a.x - b.x));

  const rawLines = [];
  for (const sp of normalSpans) {
    let target = null;
    // Check last few lines in case a skewed line's right half dropped 4–6pt below left half
    const lookback = Math.min(rawLines.length, 4);
    for (let k = rawLines.length - 1; k >= rawLines.length - lookback; k--) {
      const cand = rawLines[k];
      const dy = Math.abs(sp.y - cand.y);
      const sameY = dy <= Math.max(3.6, Math.min(cand.fontSize, sp.fontSize) * 0.42);
      // Skew continuation: sits cleanly to the right of cand without horizontal overlap and within ~0.58 * fontSize
      const skewCont =
        sp.x >= cand.endX - 4 &&
        dy <= Math.max(4.5, pageBodySize * 0.54) &&
        !cand.spans.some((existing) => existing.x < sp.x + sp.w && sp.x < existing.x + existing.w - 3);
      if (sameY || skewCont) {
        target = cand;
        break;
      }
    }
    if (target) {
      target.spans.push(sp);
      target.x = Math.min(target.x, sp.x);
      target.endX = Math.max(target.endX, sp.x + sp.w);
      // Use weighted/typical y anchored to leftmost spans so drift doesn't cascade
      if (sp.x <= target.x + 20) target.y = sp.y;
      target.fontSizes.push(sp.fontSize);
      target.fontSize = median(target.fontSizes);
    } else {
      rawLines.push({
        x: sp.x,
        endX: sp.x + sp.w,
        y: sp.y,
        fontSize: sp.fontSize,
        fontSizes: [sp.fontSize],
        spans: [sp]
      });
    }
  }

  // Step B: Attach elevated superscript note numbers AND leading footnote numbers to their parent line
  const orphanSups = [];
  for (const sp of supCandidates) {
    let bestLine = null;
    let bestScore = Infinity;
    let onBaseline = false;
    let leadingNote = false;
    for (const ln of rawLines) {
      const dy = sp.y - ln.y;
      // Narrow digits in OCR text often have a smaller horizontal scale.
      // When they share the baseline they belong in reading order, even
      // across a wide TOC gutter. They are not superscripts or new lines.
      if (Math.abs(dy) <= Math.max(0.6, ln.fontSize * 0.09)) {
        bestLine = ln;
        onBaseline = true;
        leadingNote = false;
        break;
      }
      // Case 1: Leading footnote number sitting just to the left of a smaller-font footnote line
      if (
        sp.x < ln.x &&
        ln.x - (sp.x + sp.w) <= ln.fontSize * 2.2 &&
        Math.abs(dy) <= Math.max(ln.fontSize * 0.85, 6.5) &&
        (ln.fontSize <= pageBodySize * 0.92 || (dy > 1 && sp.fontSize <= ln.fontSize * 0.74))
      ) {
        const sc = Math.abs(dy) + (ln.x - sp.x) * 0.1;
        if (sc < bestScore) {
          bestScore = sc;
          bestLine = ln;
          onBaseline = true;
          leadingNote = true;
        }
        continue;
      }
      // Case 2: Inline superscript sitting slightly above the baseline of a body line
      if (dy >= 0.3 && dy <= Math.max(ln.fontSize * 0.88, 6.8)) {
        if (sp.x >= ln.x - 4 && sp.x <= ln.endX + ln.fontSize * 2.4 && sp.fontSize <= ln.fontSize * 0.86) {
          if (dy < bestScore) {
            bestScore = dy;
            bestLine = ln;
            onBaseline = false;
            leadingNote = false;
          }
        }
      }
    }
    if (bestLine) {
      if (leadingNote) bestLine.leadingNote = true;
      bestLine.spans.push({ ...sp, isSup: !onBaseline });
      bestLine.x = Math.min(bestLine.x, sp.x);
      bestLine.endX = Math.max(bestLine.endX, sp.x + sp.w);
    } else {
      orphanSups.push(sp);
    }
  }

  for (const sp of orphanSups) {
    rawLines.push({
      x: sp.x,
      endX: sp.x + sp.w,
      y: sp.y,
      fontSize: sp.fontSize,
      fontSizes: [sp.fontSize],
      spans: [sp]
    });
  }

  // Sort top-to-bottom (higher y first)
  rawLines.sort((a, b) => (Math.abs(b.y - a.y) > 3.5 ? b.y - a.y : a.x - b.x));

  // Step C: Assemble x-ordered text per line
  const lines = [];
  for (const ln of rawLines) {
    ln.spans.sort((a, b) => a.x - b.x);
    // A thin scan artefact well outside the text column can share the first
    // baseline. Retain ordinary chapter numbers, list markers and drop caps.
    const start = ln.spans.findIndex(s => s.fontSize >= pageBodySize * 0.75);
    if (start > 0 && ln.spans[start].x - (ln.spans[start - 1].x + ln.spans[start - 1].w) > pageBodySize * 3 &&
        ln.spans.slice(0, start).every(s => /^[Il1i|]$/.test(s.str.trim()))) {
      ln.spans.splice(0, start);
      ln.x = ln.spans[0].x;
      ln.y = ln.spans[0].y;
    }
    let text = '';
    let plainText = '';
    let prevEndX = null;
    let prevWasSup = false;

    for (const sp of ln.spans) {
      if (sp.isSup) {
        const num = sp.str.trim();
        text = text.replace(/\s+$/, '') + `<sup>${num}</sup>`;
        plainText = plainText ? `${plainText} ${num}` : num;
        prevEndX = sp.x + sp.w;
        prevWasSup = true;
        continue;
      }
      if (!text) {
        text = sp.str.trimStart();
        plainText = sp.str.trimStart();
      } else {
        const gap = prevEndX !== null ? (sp.x - prevEndX) : 0;
        const startsPunct = /^[,.;:!?)\]}”’]/.test(sp.str.trimStart());
        const needSpace =
          (prevWasSup && !startsPunct && (gap > 0.5 || /^\s/.test(sp.str))) ||
          (!prevWasSup && !startsPunct && gap > ln.fontSize * 0.14 && !text.endsWith(' ') && !sp.str.startsWith(' ') && !/[\u3000-\u9fff]$/.test(text));
        const piece = needSpace ? sp.str.trimStart() : sp.str;
        text += (needSpace ? ' ' : '') + piece;
        plainText += (needSpace ? ' ' : '') + piece;
      }
      prevEndX = Math.max(prevEndX || 0, sp.x + sp.w);
      prevWasSup = false;
    }

    text = text.trim().replace(/ +([,.;:!?])(?=\s|$)/g, '$1');
    plainText = plainText.replace(/\s+/g, ' ').trim();
    if (text) {
      // Some books place the folio and a footnote on the very same baseline.
      // Keep the gap as evidence until surrounding pages confirm the folio.
      const [first, second] = ln.spans;
      const detachedNumber = second && /^\d{1,4}$/.test(first.str.trim()) &&
        second.x - first.x - first.w > ln.fontSize * 1.5 ? Number(first.str.trim()) : null;
      // Use the text scale when an enlarged drop cap, a detached folio or
      // a small superscript would otherwise dominate a two-piece line.
      const prose = (detachedNumber || (ln.spans.length === 2 && first.str.trim().length <= 2))
        ? ln.spans.slice(1).filter(s => !s.isSup && s.str.trim().length > 2) : [];
      lines.push({
        text,
        plainText,
        detachedNumber,
        leadingNote: Boolean(ln.leadingNote),
        x: ln.x,
        endX: ln.endX,
        y: ln.y,
        fontSize: prose.length ? median(prose.map(s => s.fontSize)) : ln.fontSize
      });
    }
  }
  return lines;
}

/* ==================== Pass 2: Book-Wide Running Header, Footer & Publisher Boilerplate Removal ==================== */
function normalizeHeaderSig(text = '') {
  let s = cleanPdfText(stripSupTags(text)).trim();
  s = s
    .replace(/^(?:p\.?|page|pp\.?)\s*\d{1,4}\b/i, '')
    .replace(/\b(?:p\.?|page|pp\.?)\s*\d{1,4}$/i, '')
    .replace(/^[-–—|·•:\s]*(?:\d{1,4}|[ivxlcdm]{1,7})[-–—|·•:\s]+/i, '')
    .replace(/[-–—|·•:\s]+(?:\d{1,4}|[ivxlcdm]{1,7})[-–—|·•:\s]*$/i, '')
    .replace(/^[-–—|·•:\s]+|[-–—|·•:\s]+$/g, '');
  return normLoose(s.replace(/^(notes?\s+to\s+pages?)\s+[\d–—-]+$/i, '$1'));
}

function isBarePageNumberLine(text = '') {
  const s = stripSupTags(text).trim();
  return /^[-–—\[\(\s]*(?:(?:p\.?|page)\s*)?(?:\d{1,4}|[ivxlcdm]{1,7})[-–—\]\)\s]*$/i.test(s);
}

function hasEdgePageNumber(text = '') {
  const s = stripSupTags(text).trim();
  // A single Roman 'I' is much more likely to be the English pronoun.
  return /^(?:\d{1,4}|[Il]\d{1,3})\s*[:·•\-|]?\s+[\p{L}]|[\p{L}]\s+[:·•\-|]?\s*(?:\d{1,4}|[Il]\d{1,3})$/u.test(s);
}

function isPublisherBoilerplateLine(text = '') {
  const s = stripSupTags(text).trim();
  if (s.length > 260) return false;
  if (/\bdoi\s*[:/]?\s*10\.\d{4,9}\//i.test(s)) return true;
  if (/^downloaded\s+from\s+https?:/i.test(s)) return true;
  if (/^(?:copyright\s*©|©\s*\d{4})/i.test(s) && /press|publisher|edition|rights\s+reserved/i.test(s)) return true;
  return false;
}

function extractEdgePrintedPageNumber(lines, pageHeight) {
  if (!lines || lines.length === 0) return null;
  const h = pageHeight || 800;
  const candidates = [];
  if (lines[0] && lines[0].y / h > 0.78) candidates.push(lines[0].plainText);
  if (lines[1] && lines[1].y / h > 0.80) candidates.push(lines[1].plainText);
  const last = lines[lines.length - 1];
  if (last && last.y / h < 0.22) candidates.push(last.plainText);
  const prev = lines[lines.length - 2];
  if (prev && prev.y / h < 0.18) candidates.push(prev.plainText);

  // Always prefer a stand-alone folio over a chapter number or note marker.
  candidates.sort((a, b) => Number(isBarePageNumberLine(b)) - Number(isBarePageNumberLine(a)));
  for (const raw of candidates) {
    const s = stripSupTags(raw).trim();
    if (!s || s.length > 110) continue;
    // Bare Arabic page number (e.g. "28", "- 28 -", "p. 28")
    const bare = s.match(/^[-–—\[\(\s]*(?:(?:p\.?|page)\s*)?(\d{1,4})[-–—\]\)\s]*$/i);
    if (bare) {
      const n = parseInt(bare[1], 10);
      if (n >= 1 && n <= 2000) return n;
    }
    // Edge page number paired with running header (e.g. "42 Film as Film" or "Technology and Technique 43")
    const lead = s.match(/^(\d{1,4})(?:\s*[:·•\-|]\s*|\s+)[A-Za-z\u3040-\u9fff]/);
    if (lead) {
      const n = parseInt(lead[1], 10);
      if (n >= 1 && n <= 2000) return n;
    }
    const trail = s.match(/[A-Za-z\u3040-\u9fff](?:\s+|\s*[:·•\-|]\s*)(\d{1,4})$/);
    if (trail) {
      const n = parseInt(trail[1], 10);
      if (n >= 1 && n <= 2000) return n;
    }
  }
  return null;
}

export function stripBookRunningHeadersFooters(rawPages, knownTitles = []) {
  if (!rawPages || rawPages.length === 0) return;

  // Record each page's printed page number BEFORE stripping headers/footers (for exact TOC calibration!)
  for (const rp of rawPages) {
    rp.printedPageNum = extractEdgePrintedPageNumber(rp.lines, rp.pageHeight);
  }

  const titleSigs = new Set();
  for (const rawT of knownTitles) {
    const t = String(rawT || '').trim();
    if (!t) continue;
    const base = normLoose(t);
    if (base.length >= 4) titleSigs.add(base);
    const noPrefix = normLoose(
      t.replace(/^(?:chapter\s+\w+|part\s+\w+|\d+(?:\.\d+)?[.)、:\s]+|第[一二三四五六七八九十百\d]+[章节讲篇部]\s*)/i, '')
    );
    if (noPrefix.length >= 4) titleSigs.add(noPrefix);
    const beforeColon = normLoose(t.split(/[:：,(\[]/)[0]);
    if (beforeColon.length >= 5) titleSigs.add(beforeColon);
  }

  const allSizes = [];
  for (const rp of rawPages) {
    for (const ln of rp.lines) {
      if (ln.plainText.length > 22) allSizes.push(ln.fontSize);
    }
  }
  const globalBodySize = allSizes.length > 0 ? median(allSizes) : 10;

  const topFreq = new Map();
  const botFreq = new Map();
  const headerRows = new Map();
  const rowKey = (l, h) => Math.round(l.y / h * 100);
  const bump = (map, sig) => {
    if (!sig || sig.length < 3) return;
    map.set(sig, (map.get(sig) || 0) + 1);
  };

  for (const rp of rawPages) {
    const lines = rp.lines;
    if (lines.length < 2) continue;
    const h = rp.pageHeight || 800;

    // Learn the vertical band occupied by folios. This does not rely on the
    // OCR spelling a running title the same way on every page.
    const first = lines[0];
    if (first.y > h * 0.89 && first.y - lines[1].y > globalBodySize * 1.55 &&
        first.plainText.length < 85 && hasEdgePageNumber(first.plainText)) {
      const row = rowKey(first, h);
      headerRows.set(row, (headerRows.get(row) || 0) + 1);
    }

    if (lines[0].y > h * 0.78 && lines[0].plainText.length < 120) {
      bump(topFreq, normalizeHeaderSig(lines[0].plainText));
      if (
        lines.length >= 3 &&
        lines[1].y > h * 0.74 &&
        lines[0].y - lines[1].y <= lines[0].fontSize * 1.75 &&
        lines[0].plainText.length + lines[1].plainText.length < 150
      ) {
        bump(topFreq, normalizeHeaderSig(`${lines[0].plainText} ${lines[1].plainText}`));
      }
    }

    const last = lines[lines.length - 1];
    if (last.y < h * 0.24 && last.plainText.length < 130) {
      bump(botFreq, normalizeHeaderSig(last.plainText));
      if (lines.length >= 3) {
        const prev = lines[lines.length - 2];
        if (
          prev.y < h * 0.28 &&
          prev.y - last.y <= last.fontSize * 1.75 &&
          prev.plainText.length + last.plainText.length < 180
        ) {
          bump(botFreq, normalizeHeaderSig(`${prev.plainText} ${last.plainText}`));
        }
      }
    }
  }

  const shouldDropCandidate = (text, fontSize, yFrac, isTop, freqMap, isWrappedPair, isolated) => {
    const trimmed = stripSupTags(text).trim();
    if (!trimmed) return true;
    if (!isTop && yFrac < 0.28 && isPublisherBoilerplateLine(trimmed)) return true;
    if (trimmed.length > 140) return false;
    if (/[.?!。？！]$/.test(trimmed) && !isBarePageNumberLine(trimmed)) {
      return false;
    }

    const inOuter20 = isTop ? yFrac > 0.80 : yFrac < 0.20;
    const inOuter24 = isTop ? yFrac > 0.76 : yFrac < 0.24;
    if (!inOuter24) return false;

    if (!isWrappedPair && inOuter20 && isBarePageNumberLine(trimmed)) {
      return fontSize < globalBodySize * 1.24 && (isolated || !isTop);
    }

    const sig = normalizeHeaderSig(trimmed);
    const freq = sig ? (freqMap.get(sig) || 0) : 0;
    const numbered = hasEdgePageNumber(trimmed);
    const known = titleSigs.has(sig);
    // A large chapter opener can have exactly the same signature as its running title.
    if (fontSize >= globalBodySize * 1.38 || (fontSize >= globalBodySize * 1.24 && !(freq >= 2 && numbered))) return false;
    // Never discard a body line merely because its neighbour is a page number.
    if (isWrappedPair) return (known || freq >= 2) && (numbered || freq >= 3);
    if (freq >= 3 || (freq >= 2 && (numbered || known || isolated))) return true;
    if (known && (numbered || (isolated && fontSize < globalBodySize * 0.95))) return true;
    if (!isolated || !numbered || !inOuter20 || trimmed.length > 75) return false;
    // Small numbered notes can be the only lines at the bottom of a page.
    if (!isTop && /^\d+[\s.)]/.test(trimmed)) return false;
    return isTop ? yFrac > 0.89 : yFrac < 0.12;
  };

  for (const [pageIdx, rp] of rawPages.entries()) {
    const lines = rp.lines;
    if (!lines.length) continue;
    const h = rp.pageHeight || 800;
    // Page numbers in a TOC are data, not running furniture.
    if (lines.slice(0, 6).some((l) => isSpacedContentsWord(l.plainText)) &&
        lines.filter((l) => /\d{1,4}$/.test(l.plainText)).length >= 2) continue;
    if (lines.length === 1) {
      if (isBarePageNumberLine(lines[0].plainText) && (lines[0].y < h * 0.15 || lines[0].y > h * 0.88)) lines.pop();
      continue;
    }
    const bottom = lines.at(-1);
    const folio = bottom.detachedNumber;
    if (folio && bottom.y < h * 0.15 && bottom.fontSize < globalBodySize * 0.94 &&
        (rawPages[pageIdx - 1]?.printedPageNum === folio - 1 || rawPages[pageIdx + 1]?.printedPageNum === folio + 1)) {
      bottom.text = bottom.text.replace(/^\d+\s+/, '');
      bottom.plainText = stripSupTags(bottom.text);
      rp.printedPageNum = folio;
    }

    // A noisy scan may contain a small ornament above the header, or OCR
    // may mistake 1/0 for I/O. Require a consistent band and an isolated line.
    const headerIdx = lines.findIndex((l, i) => i < 2 && i + 1 < lines.length &&
      (i === 0 || lines[0].plainText.length < 10) &&
      (headerRows.get(rowKey(l, h)) || 0) >= Math.max(5, rawPages.length * 0.08) &&
      l.fontSize <= globalBodySize * 1.42 && l.y - lines[i + 1].y > globalBodySize * 1.5 &&
      l.plainText.length < 85 && (hasEdgePageNumber(l.plainText) ||
        /^(?:[IlioO\d]{2,4})\s+[:·]?[\s\p{L}]|[\s:][IlioO\d]{2,4}$/u.test(l.plainText)));
    let strippedTop = headerIdx >= 0;
    if (strippedTop) {
      lines.splice(0, headerIdx + 1);
    } else if (lines.length > 1 && lines[0].y > h * 0.89 && lines[0].fontSize <= globalBodySize * 0.88 &&
        lines[0].y - lines[1].y > globalBodySize * 2 && lines[0].plainText.length < 78 &&
        /^[a-z][\p{L}\s,.-]+$/u.test(lines[0].plainText)) {
      lines.shift();
      strippedTop = true;
    }
    // Strip top running header
    if (!strippedTop && lines.length >= 3 && lines[0].y - lines[1].y <= lines[0].fontSize * 1.75) {
      const pairText = `${lines[0].plainText} ${lines[1].plainText}`;
      const pairFont = Math.max(lines[0].fontSize, lines[1].fontSize);
      if (shouldDropCandidate(pairText, pairFont, lines[0].y / h, true, topFreq, true)) {
        lines.splice(0, 2);
        strippedTop = true;
      }
    }
    if (!strippedTop && lines.length >= 2) {
      const gap = lines[0].y - lines[1].y;
      if (shouldDropCandidate(lines[0].plainText, lines[0].fontSize, lines[0].y / h, true, topFreq, false, gap > globalBodySize * 1.6)) {
        lines.shift();
      }
    }

    // Strip bottom publisher boilerplate (can wrap across 2-3 lines like Amsterdam Univ Press DOI footers)
    for (let k = 0; k < 3 && lines.length >= 2; k++) {
      const last = lines[lines.length - 1];
      if (last.y / h >= 0.26) break;
      if (isPublisherBoilerplateLine(last.plainText)) {
        lines.pop();
        // Only consume adjacent imprint lines when an actual DOI follows them.
        if (/^doi\b/i.test(last.plainText) && /(?:press|publishers?),?\s+\d{4}\.?$/i.test(lines.at(-1).plainText)) {
          const imprint = lines.pop();
          const citation = lines.at(-1);
          if (citation && citation.y - imprint.y < imprint.fontSize * 1.6 &&
              Math.abs(citation.fontSize - imprint.fontSize) <= imprint.fontSize * 0.1 &&
              /:\s*$/.test(citation.plainText) && !/^\d+[.\s]/.test(citation.plainText)) lines.pop();
        }
        continue;
      }
      if (lines.length >= 3) {
        const prev = lines[lines.length - 2];
        if (prev.y / h < 0.28 && prev.y - last.y <= last.fontSize * 1.8 &&
            /^(?:doi|downloaded from|copyright|©)/i.test(prev.plainText) &&
            isPublisherBoilerplateLine(`${prev.plainText} ${last.plainText}`)) {
          lines.splice(lines.length - 2, 2);
          continue;
        }
      }
      break;
    }

    // Strip bottom running footer / bare page number
    let strippedBot = false;
    if (lines.length >= 3) {
      const last = lines[lines.length - 1];
      const prev = lines[lines.length - 2];
      if (prev.y - last.y <= last.fontSize * 1.75) {
        const pairText = `${prev.plainText} ${last.plainText}`;
        const pairFont = Math.max(prev.fontSize, last.fontSize);
        if (shouldDropCandidate(pairText, pairFont, last.y / h, false, botFreq, true)) {
          lines.splice(lines.length - 2, 2);
          strippedBot = true;
        }
      }
    }
    if (!strippedBot && lines.length >= 2) {
      const last = lines[lines.length - 1];
      const gap = lines.at(-2).y - last.y;
      if (shouldDropCandidate(last.plainText, last.fontSize, last.y / h, false, botFreq, false, gap > globalBodySize * 1.6)) {
        lines.pop();
      }
    }
  }
}

/* ==================== Pass 3: Book-Wide Typography Profiler ==================== */
export function profileBookTypography(rawPages) {
  const longFontSizes = [];
  const normalDys = [];
  const indentDeltas = [];
  let totalBodyLines = 0;
  let bigGapCount = 0;

  for (const rp of rawPages) {
    const lines = rp.lines || [];
    if (lines.length < 5) continue;
    const bodyLines = lines.filter((l) => l.plainText.length >= 24);
    if (bodyLines.length < 4) continue;

    for (const l of bodyLines) longFontSizes.push(l.fontSize);
    const pageColLeft = percentile(bodyLines.map((l) => l.x), 0.12);
    const pageColRight = percentile(bodyLines.map((l) => l.endX), 0.88);
    const colW = Math.max(80, pageColRight - pageColLeft);

    const pageDys = [];
    for (let i = 1; i < bodyLines.length; i++) {
      const dy = bodyLines[i - 1].y - bodyLines[i].y;
      if (dy > 4 && dy < 60) pageDys.push(dy);
    }
    const pMedDy = median(pageDys);
    if (pMedDy > 0) {
      for (const d of pageDys) {
        if (d <= pMedDy * 1.25) normalDys.push(d);
        else if (d >= pMedDy * 1.38) bigGapCount++;
      }
    }

    for (const l of bodyLines) {
      totalBodyLines++;
      const dx = l.x - pageColLeft;
      if (dx >= 5 && dx <= colW * 0.14) {
        indentDeltas.push(dx);
      }
    }
  }

  const bodySize = longFontSizes.length > 0 ? median(longFontSizes) : 10;
  const q25 = percentile(longFontSizes, 0.25);
  const q75 = percentile(longFontSizes, 0.75);
  const bodySizeIQR = Math.max(0, q75 - q25);
  const isNoisyOCR = bodySizeIQR > bodySize * 0.08 || (percentile(longFontSizes, 0.92) - percentile(longFontSizes, 0.08)) > bodySize * 0.22;

  const medianDy = normalDys.length > 0 ? median(normalDys) : bodySize * 1.3;
  const indentRatio = totalBodyLines > 0 ? indentDeltas.length / totalBodyLines : 0;
  const typicalIndent = indentDeltas.length >= 8 ? median(indentDeltas) : bodySize * 1.0;
  const hasIndentedParas = indentRatio >= 0.015;
  const hasBlankLineParas = totalBodyLines > 0 && (bigGapCount / totalBodyLines) >= 0.015;

  // Learned indent threshold: ~62% of the book's observed first-line indent (min 5.5pt, max 1.15*bodySize)
  const indentMin = hasIndentedParas
    ? Math.max(5.5, Math.min(typicalIndent * 0.65, bodySize * 1.05))
    : Math.max(6.5, bodySize * 0.72);

  return {
    bodySize,
    bodySizeIQR,
    isNoisyOCR,
    medianDy,
    typicalIndent,
    indentMin,
    hasIndentedParas,
    hasBlankLineParas
  };
}

/* ==================== Pass 4: Footnote Separation & Adaptive Paragraph Builder ==================== */
function splitPageBodyAndFootnotes(lines, pageHeight, profile) {
  if (!lines || lines.length < 4) return { bodyLines: lines || [], footnotes: [] };

  const bodySize = profile.bodySize;
  const smallThresh = bodySize * 0.89;
  const footnoteStartRe = /^(?:<sup>)?(?:\d{1,3}|[*†‡§]{1,3})(?:<\/sup>)?[\s.)]+\S/;

  // Scan upward from bottom of page for contiguous smaller-font footnote lines
  let fnStartIdx = lines.length;
  for (let i = lines.length - 1; i >= 1; i--) {
    const ln = lines[i];
    if (ln.y > pageHeight * 0.58) break;
    const isSmall = ln.fontSize <= smallThresh;
    if (isSmall) {
      fnStartIdx = i;
    } else {
      break;
    }
  }

  if (fnStartIdx >= lines.length || fnStartIdx === 0) {
    return { bodyLines: lines, footnotes: [] };
  }

  const candFn = lines.slice(fnStartIdx);
  const gapAbove = lines[fnStartIdx - 1].y - candFn[0].y;
  const startsWithNum = footnoteStartRe.test(candFn[0].plainText) || footnoteStartRe.test(candFn[0].text);
  const hasAnyNum = candFn.some((l) => footnoteStartRe.test(l.plainText));

  // OCR can misread the first marker. A second numbered note or a note
  // sharing the baseline with the folio still identifies the small-print area.
  if (!(startsWithNum || (hasAnyNum && gapAbove > profile.medianDy * 1.08) ||
      (candFn[0].detachedNumber && gapAbove > profile.medianDy * 1.5))) {
    return { bodyLines: lines, footnotes: [] };
  }

  // Group footnote lines into individual note strings
  const notes = [];
  let cur = '';
  for (const ln of candFn) {
    const txt = ln.text.trim();
    if (!txt) continue;
    if (footnoteStartRe.test(ln.plainText) && cur) {
      notes.push(cur.trim());
      cur = txt;
    } else if (!cur) {
      cur = txt;
    } else if (cur.endsWith('-') && /^[a-z]/.test(txt)) {
      cur = cur.slice(0, -1) + txt;
    } else {
      cur += ' ' + txt;
    }
  }
  if (cur.trim()) notes.push(cur.trim());

  return {
    bodyLines: lines.slice(0, fnStartIdx),
    footnotes: notes
  };
}

function endsWithTerminalPunct(text = '') {
  const clean = String(text)
    .replace(/<sup>[^<]{1,24}<\/sup>\s*$/gi, '')
    .replace(/\s+$/, '');
  return /[.?!。？！"”’\])…:;]$/.test(clean);
}

function looksLikeMidSentenceFragment(text = '') {
  const t = stripSupTags(text).trim();
  if (!t) return true;
  if (/^[a-z]/.test(t)) return true;
  if (/[,;\-–—]$/.test(t)) return true;
  if (/\b(?:of|the|a|an|in|on|to|for|with|and|or|but|if|as|by|from|that|which|who|are|is|was|were|into|than|then)\s*$/i.test(t)) {
    return true;
  }
  return false;
}

function isSceneBreakLine(text = '') {
  const s = stripSupTags(text).trim();
  return /^(?:[*•·▪■◆\-–—]\s*){3,}$/.test(s);
}

function isAllCapsHeading(text = '') {
  const s = stripSupTags(text).trim();
  if (s.length < 4 || s.length > 82) return false;
  if (/[.?!。？！,;]$/.test(s)) return false;
  const letters = s.replace(/[^A-Za-z]/g, '');
  if (letters.length < 3) return false;
  const upper = letters.replace(/[^A-Z]/g, '');
  return upper.length / letters.length >= 0.88;
}

// Group wrapped headings before indents are interpreted as quotations.
// Preserve the original lines separately for printed-contents recognition.
function groupDisplayHeadings(lines, profile) {
  const out = [];
  const large = (l) => l && l.fontSize >= profile.bodySize * (profile.isNoisyOCR ? 1.4 : 1.24);
  const label = /^(?:ch\s*apter\s+[\divxlc]+|part\s+(?:[\divxlc]+|one|two|three|four|five|six)|第[一二三四五六七八九十百\d]+[章节講讲篇部])$/i;
  for (let i = 0; i < lines.length; i++) {
    const first = lines[i];
    const t = first.plainText;
    const above = i === 0 || lines[i - 1].y - first.y > profile.medianDy * 1.3;
    const numbered = /^\d{1,2}\.?$/.test(t) && isAllCapsHeading(lines[i + 1]?.plainText);
    const standalone = label.test(t);
    const display = large(first) && t.length <= 108 && /\p{L}{2}/u.test(t) && !/https?:\/\//i.test(t);
    if ((!above && !display) || !(display || numbered || standalone || isAllCapsHeading(t))) {
      out.push(first);
      continue;
    }
    let j = i;
    while (j + 1 < lines.length && j - i < 4) {
      const next = lines[j + 1];
      const gap = lines[j].y - next.y;
      const followsLabel = standalone && j === i && next.plainText.length < 82 &&
        !/[.。?!]$/.test(next.plainText) && (isAllCapsHeading(next.plainText) ||
          (gap >= profile.medianDy * 1.4 && next.y - (lines[j + 2]?.y || 0) >= profile.medianDy * 1.4));
      if (followsLabel && gap <= profile.medianDy * 3.6) {
        j++;
        continue;
      }
      if (gap > Math.max(profile.medianDy * 1.5, lines[j].fontSize * 1.65)) break;
      if (!((display && large(next) && Math.abs(first.fontSize - next.fontSize) < first.fontSize * 0.16) ||
          (isAllCapsHeading(next.plainText) && (numbered || isAllCapsHeading(lines[j].plainText))))) break;
      j++;
    }
    const below = j + 1 === lines.length || lines[j].y - lines[j + 1].y >= profile.medianDy * 1.15;
    if (j > i || (above && (display || standalone || below || (i === 0 && isAllCapsHeading(t))))) {
      const joined = lines.slice(i, j + 1).map((l) => l.plainText).join(' ');
      out.push({ ...first, text: joined, plainText: joined, displayHeading: true });
      i = j;
    } else {
      out.push(first);
    }
  }
  return out;
}

function isHeadingLine(ln, idx, lines, colLeft, colRight, pageHeight, profile, prevCur) {
  if (ln.displayHeading) return true;
  const txt = ln.plainText.trim();
  if (!txt || txt.length > 105 || !/\p{L}{2}/u.test(txt) || /https?:\/\//i.test(txt)) return false;
  if (isSceneBreakLine(txt)) return false;
  if (looksLikeMidSentenceFragment(txt)) return false;

  const colW = Math.max(80, colRight - colLeft);
  const dyAbove = idx > 0 ? (lines[idx - 1].y - ln.y) : 999;
  const dyBelow = idx + 1 < lines.length ? (ln.y - lines[idx + 1].y) : 999;
  const isolatedAbove = idx === 0 || dyAbove >= profile.medianDy * 1.28;
  const isolatedBelow = idx === lines.length - 1 || dyBelow >= profile.medianDy * 1.15;

  // Guard: if previous line ended mid-sentence with normal spacing, this cannot be a heading!
  if (prevCur && !endsWithTerminalPunct(prevCur) && dyAbove < profile.medianDy * 1.6) {
    return false;
  }

  // Signal 1: Significantly larger font size (tightened on noisy OCR PDFs)
  const sizeRatio = profile.isNoisyOCR ? 1.42 : 1.22;
  if (ln.fontSize >= profile.bodySize * sizeRatio && (isolatedAbove || isolatedBelow || idx <= 1)) {
    return true;
  }

  // Signal 2: Centered short section title with generous vertical spacing (e.g. "3.3 Presence")
  const lineCenter = (ln.x + ln.endX) / 2;
  if (txt.length < 72 && ln.fontSize > profile.bodySize * 1.06 &&
      dyAbove >= profile.medianDy * 1.65 && dyBelow >= profile.medianDy * 1.65 &&
      idx + 1 < lines.length && !endsWithTerminalPunct(txt)) return true;
  const colCenter = (colLeft + colRight) / 2;
  const isCentered =
    Math.abs(lineCenter - colCenter) <= colW * 0.14 &&
    (ln.endX - ln.x) <= colW * 0.72 &&
    (ln.x - colLeft) >= profile.bodySize * 1.4;
  if (isCentered && txt.length < 75 && !/[.?!。？！]$/.test(txt) && dyAbove >= profile.medianDy * 1.45 &&
      idx + 1 < lines.length && dyBelow >= profile.medianDy * 1.15) {
    return true;
  }

  // Signal 3: Numbered section header (e.g. "1.2 Mise-en-sonore", "Chapter 3", "PART 1")
  const numberedSec = /^(?:part\s+[0-9ivxlc]+|chapter\s+[0-9ivxlc]+|\d{1,2}\.\d{1,2}\s+\S|第[一二三四五六七八九十百0-9]+[章节讲篇部])/i.test(txt);
  if (numberedSec && txt.length < 85 && isolatedAbove) {
    return true;
  }

  // Signal 4: Standalone ALL-CAPS essay/section heading with clear spacing (e.g. "THE TRACKING SHOT IN KAPO")
  if (isAllCapsHeading(txt) && (idx <= 1 || dyAbove >= profile.medianDy * 1.45) && isolatedBelow) {
    return true;
  }

  return false;
}

export function buildPageStructure(lines, pageHeight, pageWidth, profile) {
  if (!lines || lines.length === 0) {
    return {
      markdown: '',
      rawLines: [],
      plainLines: [],
      topHead: '',
      firstParaIndented: false,
      firstIsSpecial: false,
      footnotes: []
    };
  }

  const rawLines = lines.map((l) => l.text.trim()).filter(Boolean);
  const plainLines = lines.map((l) => l.plainText.trim()).filter(Boolean);

  const { bodyLines: prose, footnotes } = splitPageBodyAndFootnotes(lines, pageHeight, profile);
  const bodyLines = groupDisplayHeadings(prose, profile);
  const endnotes = bodyLines.filter(l => l.leadingNote && /^\d+\s/.test(l.plainText)).length >= 3;
  if (bodyLines.length === 0) {
    return {
      markdown: footnotes.map((f) => `> ${f}`).join('\n\n'),
      rawLines,
      plainLines,
      topHead: '',
      firstParaIndented: false,
      firstIsSpecial: true,
      footnotes: []
    };
  }

  // Compute this page's text column bounds (adapts automatically to odd/even mirrored margins!)
  const longLines = bodyLines.filter((l) => l.plainText.length >= 20);
  const colSample = longLines.length >= 3 ? longLines : bodyLines;
  const lefts = colSample.map((l) => l.x);
  const typicalLeft = percentile(lefts, 0.3);
  // Ignore sparse marginalia when estimating the body margin. OCR specks
  // outside the left edge must not turn an entire page into a blockquote.
  const colLeft = percentile(lefts.filter((x) => x >= typicalLeft - profile.bodySize * 2.4), 0.12);
  const colRight = percentile(colSample.map((l) => l.endX), 0.88);
  const colWidth = Math.max(80, colRight - colLeft);

  // Detect top opener title (large font, or top ALL-CAPS essay opener)
  let topHead = '';
  const firstLn = bodyLines[0].plainText.length <= 2 && bodyLines[1]?.displayHeading ? bodyLines[1] : bodyLines[0];
  if (
    firstLn &&
    firstLn.plainText.length >= 3 &&
    firstLn.plainText.length < 95 &&
    !looksLikeMidSentenceFragment(firstLn.plainText)
  ) {
    const bigTop = firstLn.fontSize >= profile.bodySize * (profile.isNoisyOCR ? 1.42 : 1.24);
    const capsTop = isAllCapsHeading(firstLn.plainText) && (bodyLines.length < 2 || (firstLn.y - bodyLines[1].y) >= profile.medianDy * 0.95);
    if (firstLn.displayHeading || bigTop || capsTop) {
      topHead = firstLn.plainText;
      // Merge 2-line chapter title if line 2 shares the same heading style
      if (
        !firstLn.displayHeading && bodyLines[1] &&
        bodyLines[1].plainText.length < 85 &&
        (firstLn.y - bodyLines[1].y) <= firstLn.fontSize * 1.9 &&
        ((bigTop && bodyLines[1].fontSize >= profile.bodySize * 1.2) || (capsTop && isAllCapsHeading(bodyLines[1].plainText)))
      ) {
        topHead = `${topHead} ${bodyLines[1].plainText}`.trim();
      }
    }
  }

  // Pre-detect multi-line blockquote runs (2+ consecutive lines indented deeper than first-line indent or smaller font + indented)
  const isQuoteLine = new Array(bodyLines.length).fill(false);
  const quoteIndentMin = Math.max(profile.bodySize * 1.15, profile.typicalIndent * 1.35);
  let i = 0;
  while (i < bodyLines.length) {
    const dx = bodyLines[i].x - colLeft;
    const inset = (l) => l.x - colLeft >= profile.indentMin && colRight - l.endX > profile.bodySize * 0.85;
    const isDeepIndent = (dx >= quoteIndentMin || inset(bodyLines[i])) && dx <= colWidth * 0.45 &&
      (bodyLines[i].endX - bodyLines[i].x) >= colWidth * 0.25;
    if (!isDeepIndent || bodyLines[i].displayHeading) {
      i++;
      continue;
    }
    let j = i + 1;
    while (j < bodyLines.length) {
      const dxj = bodyLines[j].x - colLeft;
      const dyj = bodyLines[j - 1].y - bodyLines[j].y;
      if (bodyLines[j].displayHeading) break;
      if (dyj > profile.medianDy * 1.85) break;
      if (Math.abs(dxj - dx) <= Math.max(6, profile.bodySize * 0.7) || (dxj >= quoteIndentMin && dxj <= colWidth * 0.55)) {
        j++;
      } else {
        break;
      }
    }
    if (j - i >= 2 && (dx >= quoteIndentMin || (j - i >= 3 && inset(bodyLines[i + 1])))) {
      for (let k = i; k < j; k++) isQuoteLine[k] = true;
    }
    i = j;
  }

  const blocks = [];
  let cur = '';
  let curKind = 'paragraph'; // 'paragraph' | 'blockquote' | 'heading'
  let prevLine = null;
  let firstParaIndented = false;
  let firstIsSpecial = false;
  let sawFirstBlock = false;

  const flush = () => {
    const t = cur.trim();
    if (!t) {
      cur = '';
      return;
    }
    if (curKind === 'heading') {
      blocks.push(`## ${t}`);
    } else if (curKind === 'blockquote') {
      blocks.push(`> ${t}`);
    } else {
      blocks.push(t);
    }
    cur = '';
  };

  for (let idx = 0; idx < bodyLines.length; idx++) {
    const ln = bodyLines[idx];
    const txt = ln.text.trim();
    if (!txt) continue;

    if (ln.endX < colLeft - profile.bodySize && txt.length <= 3 && !/\p{L}{2}/u.test(txt) && !/^\d+$/.test(txt)) continue;
    if (/^(?:abstract|摘要|要旨)$/i.test(txt) && idx <= 2 && (!cur || curKind === 'heading')) {
      flush();
      blocks.push('## ' + txt);
      firstIsSpecial = true;
      sawFirstBlock = true;
      prevLine = null;
      continue;
    }
    if (endnotes && ln.leadingNote && /^\d+\s/.test(ln.plainText)) {
      flush();
      cur = '> [!NOTE] ' + txt;
      curKind = 'paragraph';
      prevLine = ln;
      if (!sawFirstBlock) firstIsSpecial = true;
      sawFirstBlock = true;
      continue;
    }

    if (isSceneBreakLine(ln.plainText)) {
      flush();
      if (!sawFirstBlock) {
        firstIsSpecial = true;
        sawFirstBlock = true;
      }
      blocks.push('---');
      prevLine = null;
      continue;
    }

    if (!isQuoteLine[idx] && isHeadingLine(ln, idx, bodyLines, colLeft, colRight, pageHeight, profile, cur)) {
      // Merge consecutive multi-line heading (e.g. 2-line chapter title)
      if (curKind === 'heading' && cur && prevLine && (prevLine.y - ln.y) <= Math.max(prevLine.fontSize * 1.9, profile.medianDy * 1.45)) {
        cur += ' ' + ln.plainText;
        prevLine = ln;
        continue;
      }
      flush();
      if (!sawFirstBlock) {
        firstIsSpecial = true;
        sawFirstBlock = true;
      }
      curKind = 'heading';
      cur = ln.plainText;
      prevLine = ln;
      continue;
    }

    if (curKind === 'heading') {
      flush();
      prevLine = null;
    }

    const lineKind = isQuoteLine[idx] ? 'blockquote' : 'paragraph';

    if (!cur) {
      if (!sawFirstBlock) {
        sawFirstBlock = true;
        firstIsSpecial = lineKind !== 'paragraph';
        const dx0 = ln.x - colLeft;
        firstParaIndented = lineKind === 'paragraph' && dx0 >= profile.indentMin && dx0 <= colWidth * 0.24;
      }
      curKind = lineKind;
      cur = txt;
      prevLine = ln;
      continue;
    }

    const dy = prevLine ? (prevLine.y - ln.y) : profile.medianDy;
    const kindChanged = lineKind !== curKind;
    const isParaGap = dy > Math.max(profile.medianDy * 1.30, profile.bodySize * 1.38);

    const dx = ln.x - colLeft;
    const nextLine = idx + 1 < bodyLines.length ? bodyLines[idx + 1] : null;
    const nextReturnsToMargin = !nextLine || (nextLine.x - colLeft) < profile.indentMin;
    const isIndented =
      lineKind === 'paragraph' &&
      dx >= profile.indentMin &&
      dx <= colWidth * 0.24 &&
      (nextReturnsToMargin || endsWithTerminalPunct(cur) || prevLine.endX < colRight - profile.bodySize * 2.5);

    const prevWasShort = lineKind === 'paragraph' &&
      prevLine &&
      prevLine.endX < colRight - Math.max(colWidth * 0.15, profile.bodySize * 3.8) &&
      endsWithTerminalPunct(cur) &&
      /^(?:[A-Z0-9"“‘'(\[—–\u3040-\u9fff]|<i>|<em>)/.test(ln.plainText);

    if (kindChanged || isParaGap || isIndented || prevWasShort) {
      flush();
      curKind = lineKind;
      cur = txt;
    } else if (cur.endsWith('-') && /^[a-z]/.test(ln.plainText)) {
      cur = cur.slice(0, -1) + txt;
    } else if (/[\u3040-\u9fff]$/.test(cur) && /^[\u3040-\u9fff]/.test(ln.plainText)) {
      cur += txt;
    } else {
      cur += ' ' + txt;
    }
    prevLine = ln;
  }
  flush();

  return {
    markdown: blocks.join('\n\n'),
    rawLines,
    plainLines,
    topHead,
    firstParaIndented,
    firstIsSpecial,
    footnotes
  };
}

/* ==================== Cross-Page Paragraph Joining + Footnote Re-attachment ==================== */
export function joinPageMarkdowns(pages) {
  const outBlocks = [];
  let pendingFootnotes = [];

  const flushFootnotes = () => {
    if (pendingFootnotes.length === 0) return;
    for (const fn of pendingFootnotes) {
      outBlocks.push(`> [!NOTE] ${fn}`);
    }
    pendingFootnotes = [];
  };

  for (const p of pages) {
    const raw = (p.text || '').trim();
    const pageBlocks = raw ? raw.split(/\n\s*\n+/).map((s) => s.trim()).filter(Boolean) : [];

    if (pageBlocks.length > 0) {
      const first = pageBlocks[0];
      const prev = outBlocks.at(-1) || '';
      const continuesQuote = prev.startsWith('> ') && !first.startsWith('> [!NOTE]') &&
        ((first.startsWith('> ') && !prev.startsWith('> [!NOTE]')) || (!p.firstParaIndented && /^[a-z]/.test(first)));
      const continuesProse = !p.firstIsSpecial && !p.firstParaIndented &&
        !first.startsWith('>') && !prev.startsWith('>');
      const canJoin = prev && (continuesProse || continuesQuote) && !endsWithTerminalPunct(prev) &&
        !first.startsWith('#') && !prev.startsWith('#') && first !== '---' && prev !== '---';

      if (canJoin) {
        const next = continuesQuote ? first.replace(/^>\s*/, '') : first;
        const dehyphenate = prev.endsWith('-') && /^[a-z]/.test(next);
        const sep = /[\u3040-\u9fff]$/.test(prev) && /^[\u3040-\u9fff]/.test(next) ? '' : ' ';
        outBlocks[outBlocks.length - 1] = dehyphenate ? prev.slice(0, -1) + next : prev + sep + next;
        // The same paragraph can span more than two pages.
        if (pageBlocks.length > 1 || endsWithTerminalPunct(outBlocks.at(-1))) flushFootnotes();
        for (let k = 1; k < pageBlocks.length; k++) {
          outBlocks.push(pageBlocks[k]);
        }
      } else {
        flushFootnotes();
        for (const blk of pageBlocks) {
          outBlocks.push(blk);
        }
      }
    }

    if (p.footnotes && p.footnotes.length > 0) {
      pendingFootnotes.push(...p.footnotes);
      // If the page ended cleanly on a complete sentence, emit footnotes right away
      const lastBlk = outBlocks[outBlocks.length - 1] || '';
      if (endsWithTerminalPunct(lastBlk)) {
        flushFootnotes();
      }
    }
  }
  flushFootnotes();

  return outBlocks.join('\n\n');
}

/* ==================== 4-Tier Hierarchy-Aware Chapter Builder ==================== */
function isJunkOutline(entries, numPages) {
  if (!entries || entries.length < 2) return true;
  let filenameLike = 0;
  for (const e of entries) {
    const t = e.title.trim();
    if (/^[A-Za-z0-9_-]{14,}$/.test(t) || (/(cover|back|part\s*\d+|scan)/i.test(t) && !/\s/.test(t))) {
      filenameLike++;
    }
  }
  if (filenameLike >= Math.ceil(entries.length * 0.4)) return true;
  if (numPages > 35 && entries.length <= 3) return true;
  return false;
}

function isSubsectionTitle(title = '') {
  return /^\d{1,2}\.\d{1,2}(?:\.\d+)?\s+\S/.test(String(title).trim());
}

function isMajorNumberedChapter(title = '') {
  return /^(?:chapter\s+[0-9ivxlc]+|\d{1,2}\.?\s+[A-Za-z\u3040-\u9fff]|第[一二三四五六七八九十百0-9]+[章节讲篇])/i.test(String(title).trim()) &&
    !isSubsectionTitle(title);
}

function isBackOrFrontSection(title = '') {
  return /^(?:preface|foreword|acknowledg?ments?|introduction|prologue|epilogue|conclusion|afterword|postscript|notes|endnotes|references|bibliography|selected\s+bibliography|filmography|appendix|appendices|序[章言]?|前言|导[论言]|引言|结[论语]|后记|参考文献|注释)\b/i.test(String(title).trim());
}

function filterToTopLevelChapters(entries) {
  const majorCount = entries.filter((e) => isMajorNumberedChapter(e.title)).length;
  const subCount = entries.filter((e) => isSubsectionTitle(e.title)).length;
  if (majorCount >= 3 && subCount >= 3) {
    return entries.filter((e) => !isSubsectionTitle(e.title));
  }
  return entries;
}

function parseTOCLineCandidates(lines) {
  const parsed = [];
  let bufTitle = '';
  for (const raw of lines) {
    const line = String(raw || '').replace(/\s+/g, ' ').trim();
    if (!line || isSpacedContentsWord(line)) continue;
    if (/^[ivxlcdm]{1,8}$/i.test(line)) continue;
    // Skip PART divider headers in TOC so they don't glue onto the next chapter title
    if (/^part\s+(?:[0-9ivxlc]+|one|two|three|four|five|six)\b/i.test(line) && !/\d{1,4}\s*$/.test(line)) {
      bufTitle = '';
      continue;
    }
    // Skip bare roman numeral front-matter rows (e.g. "List of Figures viii")
    if (/\s+[ivxlc]{1,6}$/i.test(line) && !/^chapter\s+/i.test(line) &&
        (isFrontOrJunkTitle(line.replace(/\s+[ivxlc]{1,6}$/i, '')) || isBackOrFrontSection(line))) {
      bufTitle = '';
      continue;
    }
    // Standalone page number line following a title line
    if (/^\d{1,4}$/.test(line) && bufTitle) {
      parsed.push({ title: bufTitle.replace(/[~·….\-–—\s]+$/, '').trim(), printedPage: parseInt(line, 10) });
      bufTitle = '';
      continue;
    }

    // Handle OCR-merged double entries on a single line, e.g. "The World and Its Image 71 6 'How' Is 'What' 116"
    // Require whitespace before the page number AND real letters in each title so "17.2 Title 150" is NEVER split at ".2"!
    const multiParts = [];
    const multiRe = /(.+?)\s+(?:[~·….\-–—]+\s*)?(\d{1,4})(?=\s+(?:\d{1,2}\.?\s+)?[A-Z‘'“"\u3040-\u9fff]|$)/g;
    let m;
    let lastEnd = 0;
    while ((m = multiRe.exec(line)) !== null) {
      const tPart = m[1].replace(/[~·….\-–—\s]+$/, '').trim();
      const pg = parseInt(m[2], 10);
      if (tPart.length >= 3 && /[A-Za-z\u3040-\u9fff]{2}/.test(tPart) && pg >= 1) {
        multiParts.push({ title: tPart, printedPage: pg });
        lastEnd = multiRe.lastIndex;
      }
    }
    if (multiParts.length >= 2 && lastEnd >= line.length - 2) {
      if (bufTitle) {
        multiParts[0].title = `${bufTitle} ${multiParts[0].title}`.trim();
        bufTitle = '';
      }
      parsed.push(...multiParts);
      continue;
    }

    const single = line.match(/^(.+?)\s*[~·….\-–—\s]{1,}\s*(\d{1,4})$/);
    if (single) {
      const titlePart = (bufTitle ? `${bufTitle} ${single[1]}` : single[1]).replace(/[~·….\-–—\s]+$/, '').trim();
      const pg = parseInt(single[2], 10);
      if (titlePart.length >= 2 && pg >= 1) {
        parsed.push({ title: titlePart, printedPage: pg });
      }
      bufTitle = '';
    } else if (line.length < 78 && !/^\d+$/.test(line)) {
      bufTitle = bufTitle ? `${bufTitle} ${line}` : line;
    } else {
      bufTitle = '';
    }
  }
  return parsed;
}

// Bookmarks and printed page numbers suggest boundaries. Prefer a nearby
// typeset heading when the printed TOC is wrong or its OCR is incomplete.
function titleKey(title = '') {
  return normLoose(title.replace(/^(?:ch\s*apter\s+[\divxlc]+\b|\d{1,2}(?:\.\s*|[)\s:]+))\s*/i, ''));
}

function similarTitle(a, b) {
  const x = titleKey(a), y = titleKey(b);
  if (!x || !y) return false;
  if (x === y) return true;
  if (Math.min(x.length, y.length) < 6) return false;
  // Overlapping letter pairs tolerate broken words and occasional OCR errors.
  const pairs = new Map();
  for (let i = 1; i < x.length; i++) {
    const pair = x.slice(i - 1, i + 1);
    pairs.set(pair, (pairs.get(pair) || 0) + 1);
  }
  let hits = 0;
  for (let i = 1; i < y.length; i++) {
    const pair = y.slice(i - 1, i + 1);
    if (pairs.get(pair)) {
      pairs.set(pair, pairs.get(pair) - 1);
      hits++;
    }
  }
  return 2 * hits / (x.length + y.length - 2) >= 0.73;
}

function matchOpener(pages, title, expected, min, max) {
  const number = title.match(/^(\d{1,2})[. )]/)?.[1];
  for (let d = 0; d <= 8; d++) {
    for (const i of d ? [expected - d, expected + d] : [expected]) {
      if (i < min || i > max) continue;
      const head = pages[i]?.topHead;
      if (!head || isSubsectionTitle(head)) continue;
      const n = head.match(/^(\d{1,2})[. )]/)?.[1];
      if (number && n && number !== n) continue;
      if (similarTitle(title, head) || (d <= 1 && n && n === number)) return i;
    }
  }
  return expected;
}

function makeChapter(title, pages) {
  const nonempty = pages.filter((p) => p.text?.trim() || p.footnotes?.length);
  if (!nonempty.length) return null;
  let markdown = joinPageMarkdowns(nonempty);
  const blocks = markdown.split(/\n\n/);
  // A page may contain a stray OCR ornament before a numbered heading.
  const pos = blocks[0].replace(/^#+\s*/, '').length <= 2 && blocks[1]?.startsWith('## ') ? 1 : 0;
  const head = blocks[pos].replace(/^#+\s*/, '').trim();
  const exact = normLoose(title) === normLoose(head);
  const same = similarTitle(title, head);
  const numbered = head.match(/^(\d{1,2})[. )]/)?.[1];
  const matchingNumber = numbered && numbered === title.match(/^(\d{1,2})[. )]/)?.[1];
  const isDisplay = blocks[pos].startsWith('## ');
  const hasSubtitle = titleKey(title).length >= 8 && titleKey(head).startsWith(titleKey(title)) &&
    titleKey(head).length > titleKey(title).length && /[:(（]/.test(head);
  if (blocks.length > pos + 1 && (exact || (isDisplay && (same || (matchingNumber && !isSubsectionTitle(head)) || hasSubtitle)))) {
    // Use the physical opener for damaged TOC text, but keep clean mixed-case
    // bookmark labels when they differ only in punctuation or capitalisation.
    if (isDisplay && !exact && !titleKey(title).startsWith(titleKey(head)) &&
        (hasSubtitle || (numbered && !isMajorNumberedChapter(title)) || matchingNumber)) {
      title = hasSubtitle && !matchingNumber ? head.replace(/^\d{1,2}\s+/, '') : head;
    } else if (isDisplay && numbered && same && !isMajorNumberedChapter(title) && !hasSubtitle) {
      title = numbered + ' ' + title;
    }
    markdown = blocks.slice(pos + 1).join('\n\n');
  }
  return { titleOrig: title, startPage: nonempty[0].pdfPage, endPage: nonempty.at(-1).pdfPage, markdown };
}

function chaptersFromStarts(pages, starts, afterContents = -1) {
  if (!starts.length) return [];
  const byIndex = new Map(starts.map((e) => [e.index, e.title]));
  const first = starts[0].index;
  let end = pages.length;
  for (let i = Math.max(0, afterContents + 1); i < pages.length; i++) {
    const p = pages[i];
    const heading = p.topHead || p.plainLines?.[0]?.trim() || '';
    if (i > starts.at(-1).index && i > pages.length * 0.75 &&
        (normLoose(heading) === 'index' || /^(?:also available from\b|printed (?:in|by)\s*$)/i.test(heading))) {
      end = i;
      break;
    }
    if (byIndex.has(i) || !p.topHead) continue;
    // Preserve unlisted prefaces and part introductions (including epigraphs).
    if ((i < first && /^(?:preface|foreword|introduction|prologue|acknowledg[e]?ments?|序言|前言|序章|导论)$/i.test(heading)) ||
        (/^part\s+(?:[ivxlc\d]+|one|two|three|four|five|six)\b/i.test(heading) &&
          p.text.split('\n\n').length > 1 && i + 2 >= first)) {
      byIndex.set(i, heading);
    }
  }
  const entries = [...byIndex].filter(([i]) => i >= 0 && i < end).sort(([a], [b]) => a - b);
  return entries.map(([i, title], n) => {
    const next = entries[n + 1]?.[0] ?? end;
    return makeChapter(title, pages.slice(i, next));
  }).filter(Boolean);
}

export function detectPrintedContents(logicalPages) {
  const maxScan = Math.min(logicalPages.length, 20);
  let tocIdx = -1;
  for (let i = 0; i < maxScan; i++) {
    const lines = logicalPages[i].plainLines || logicalPages[i].rawLines || [];
    if (lines.slice(0, 6).some((ln) => isSpacedContentsWord(ln))) {
      tocIdx = i;
      break;
    }
  }
  if (tocIdx < 0) return null;

  // Gather ALL consecutive TOC pages (up to 6 pages, catching 3-4 page academic TOCs!)
  const candLines = [...(logicalPages[tocIdx].plainLines || logicalPages[tocIdx].rawLines || [])];
  let lastTocIdx = tocIdx;
  for (let next = tocIdx + 1; next < Math.min(logicalPages.length, tocIdx + 6); next++) {
    const nextLines = logicalPages[next].plainLines || logicalPages[next].rawLines || [];
    if (/^(?:figures|illustrations|tables|plates|list of (?:figures|illustrations|tables)|插图目录)$/i.test(nextLines[0]?.trim())) break;
    const numEnding = nextLines.filter((l) => /\d{1,4}\s*$/.test(l.trim())).length;
    if (numEnding >= 3) {
      candLines.push(...nextLines);
      lastTocIdx = next;
    } else {
      break;
    }
  }

  let parsed = parseTOCLineCandidates(candLines).filter(
    (it) => it.printedPage <= logicalPages.length + 40 && !isFrontOrJunkTitle(it.title)
  );

  // Drop sub-sections (1.1, 1.2) when major chapters (1, 2, 3...) exist
  parsed = filterToTopLevelChapters(parsed);

  // Enforce monotonically non-decreasing printed page numbers (and deduplicate same-page entries)
  const mono = [];
  for (const item of parsed) {
    if (mono.length === 0) {
      mono.push(item);
      continue;
    }
    const prev = mono[mono.length - 1];
    if (item.printedPage > prev.printedPage) {
      mono.push(item);
    } else if (item.printedPage === prev.printedPage && isMajorNumberedChapter(item.title) && !isMajorNumberedChapter(prev.title)) {
      mono[mono.length - 1] = item;
    }
  }
  if (mono.length < 3) return null;

  // Calibrate printedPage -> logicalIndex using EXACT printed page numbers observed on margins!
  const pageNumOffsetVotes = new Map();
  const exactPrintedMap = new Map();
  for (let li = lastTocIdx + 1; li < logicalPages.length; li++) {
    const pn = logicalPages[li].printedPageNum;
    if (!pn || pn < 1) continue;
    const off = li - pn;
    if (off >= -20 && off <= 45) {
      // Extra weight when consecutive pages advance by +1 (proves true sequential page numbering!)
      const prevPn = li > 0 ? logicalPages[li - 1].printedPageNum : null;
      const nextPn = li + 1 < logicalPages.length ? logicalPages[li + 1].printedPageNum : null;
      const sequential = (prevPn && pn === prevPn + 1) || (nextPn && nextPn === pn + 1);
      pageNumOffsetVotes.set(off, (pageNumOffsetVotes.get(off) || 0) + (sequential ? 4 : 1));
      if (sequential && !exactPrintedMap.has(pn)) {
        exactPrintedMap.set(pn, li);
      }
    }
  }

  let bestOffset = null;
  let bestVotes = 0;
  for (const [off, cnt] of pageNumOffsetVotes.entries()) {
    if (cnt > bestVotes) {
      bestVotes = cnt;
      bestOffset = off;
    }
  }

  // Fallback to title-based offset voting ONLY if printed page numbers weren't reliably detected
  const findTitlePages = (title, minIdx, maxIdx) => {
    const cleanNeedle = normLoose(
      title.replace(/^(?:chapter\s+\w+|\d+[.)\s]+)/i, '')
    );
    if (cleanNeedle.length < 4) return [];
    const probe = cleanNeedle.slice(0, Math.min(20, cleanNeedle.length));
    const hits = [];
    for (let li = Math.max(lastTocIdx + 1, minIdx); li <= Math.min(logicalPages.length - 1, maxIdx); li++) {
      const topChunk = normLoose((logicalPages[li].plainLines || logicalPages[li].rawLines || []).slice(0, 6).join(' '));
      if (topChunk.includes(probe)) {
        hits.push(li);
      }
    }
    return hits;
  };

  if (bestOffset === null || bestVotes < 12) {
    const titleVotes = new Map();
    for (const item of mono.slice(0, 10)) {
      const hits = findTitlePages(item.title, lastTocIdx + 1, logicalPages.length - 1);
      for (const li of hits) {
        const off = li - item.printedPage;
        if (off >= -12 && off <= 35) {
          titleVotes.set(off, (titleVotes.get(off) || 0) + 1);
          break;
        }
      }
    }
    let tBest = null;
    let tMax = 0;
    for (const [off, cnt] of titleVotes.entries()) {
      if (cnt > tMax) {
        tMax = cnt;
        tBest = off;
      }
    }
    if (tBest !== null) bestOffset = tBest;
  }
  if (bestOffset === null) {
    bestOffset = (lastTocIdx + 1) - mono[0].printedPage;
  }

  const resolvedStarts = mono.map((item) => {
    // 1. Exact sequential printed page number hit (or adjacent printed page ±1)
    if (exactPrintedMap.has(item.printedPage)) {
      return exactPrintedMap.get(item.printedPage);
    }
    if (exactPrintedMap.has(item.printedPage + 1)) {
      return Math.max(lastTocIdx + 1, exactPrintedMap.get(item.printedPage + 1) - 1);
    }
    if (exactPrintedMap.has(item.printedPage - 1)) {
      return Math.min(logicalPages.length - 1, exactPrintedMap.get(item.printedPage - 1) + 1);
    }
    // 2. Global calibrated offset with ±1 local title snap
    const expected = Math.max(lastTocIdx + 1, item.printedPage + bestOffset);
    const localHits = findTitlePages(item.title, expected - 1, expected + 1);
    if (localHits.length > 0) return localHits[0];
    return expected;
  });

  const starts = [];
  for (const [i, item] of mono.entries()) {
    if (/^index$/i.test(item.title)) continue;
    const min = (starts.at(-1)?.index ?? lastTocIdx) + 1;
    const max = Math.min(logicalPages.length, resolvedStarts[i + 1] ?? logicalPages.length) - 1;
    const index = matchOpener(logicalPages, item.title, resolvedStarts[i], min, max);
    if (index >= min && index < logicalPages.length) starts.push({ title: item.title, index });
  }
  const slices = chaptersFromStarts(logicalPages, starts, lastTocIdx);
  return slices.length >= 2 ? slices : null;
}

export function buildChaptersFromPages(logicalPages, tocEntries, numPages) {
  // Tier 1: Use logical-page indexes so an opener on the right half of a
  // spread does not steal the last paragraphs on the left.
  const cleanToc = filterToTopLevelChapters((tocEntries || [])
    .filter((e) => e.pdfPage >= 1 && e.pdfPage <= numPages)
    .filter((e) => !isFrontOrJunkTitle(e.title) && normLoose(e.title) !== 'index'))
    .sort((a, b) => a.pdfPage - b.pdfPage);

  if (!isJunkOutline(cleanToc, numPages)) {
    const starts = [];
    let cursor = 0;
    for (const item of cleanToc) {
      while (cursor < logicalPages.length && logicalPages[cursor].pdfPage < item.pdfPage) cursor++;
      if (logicalPages[cursor]?.pdfPage !== item.pdfPage) continue;
      const hasRight = logicalPages[cursor + 1]?.pdfPage === item.pdfPage;
      const index = hasRight ? matchOpener(logicalPages, item.title, cursor, cursor, cursor + 1) : cursor;
      if (!starts.length || index > starts.at(-1).index) starts.push({ title: item.title, index });
    }
    const out = chaptersFromStarts(logicalPages, starts);
    if (out.length >= 2) return out;
  }
  // Tier 2: Multi-Page Printed Table of Contents Parser
  const printedChaps = detectPrintedContents(logicalPages);
  if (printedChaps && printedChaps.length >= 2) {
    return printedChaps;
  }

  // Tier 3: Some continuous manuscripts start a new essay halfway down
  // the page. Split on block boundaries, keeping both pieces on that page.
  const chapterLabel = /^(?:(?:chapter|part|section)\s+(?:[0-9ivxlc]+|one|two|three|four|five|six)\b|\d{1,2}\.\s+[A-Z]|(?:introduction|preface|foreword|prologue|epilogue|conclusion|afterword|notes|bibliography|references)\b|第[一二三四五六七八九十百0-9]+[章节講讲篇部]|序章|导[论言]|终章|后记)/i;
  const detected = [];
  let cur = { title: '正文导引', pages: [] };
  const finish = () => {
    const chapter = makeChapter(cur.title, cur.pages);
    if (chapter) detected.push(chapter);
  };
  for (const page of logicalPages) {
    const blocks = (page.text || '').split(/\n\n/);
    let start = 0;
    const append = (end) => {
      if (end <= start) return;
      cur.pages.push({
        ...page, text: blocks.slice(start, end).join('\n\n'),
        firstIsSpecial: start > 0 || page.firstIsSpecial,
        footnotes: end === blocks.length ? page.footnotes : []
      });
      start = end;
    };
    for (const [i, block] of blocks.entries()) {
      const isHeading = /^#{1,3}\s/.test(block);
      const title = block.replace(/^#+\s*/, '').trim();
      if (!title || title.length > 126 || isFrontOrJunkTitle(title) || isSubsectionTitle(title)) continue;
      const labelled = chapterLabel.test(title) && !/[.?!。？！]$/.test(title);
      const caps = isAllCapsHeading(title) && title.length >= 6;
      const pageOpener = i === 0 && (labelled || caps || (page.topHead && cur.pages.length >= 3));
      if (!(pageOpener || (isHeading && (labelled || caps)))) continue;
      append(i);
      finish();
      cur = { title, pages: [] };
    }
    append(blocks.length);
  }
  finish();
  if (detected.length >= 2 && detected.length <= Math.max(45, Math.floor(logicalPages.length / 2))) return detected;
  // Tier 4: Balanced ~16-page reading sections fallback
  const nonEmpty = logicalPages.filter((p) => p.text && p.text.trim());
  if (nonEmpty.length <= 22) {
    return [{
      titleOrig: '正文全文',
      startPage: 1,
      endPage: numPages,
      markdown: joinPageMarkdowns(nonEmpty)
    }];
  }

  const out = [];
  const step = 16;
  for (let i = 0; i < nonEmpty.length; i += step) {
    const chunk = nonEmpty.slice(i, i + step);
    const s = chunk[0].pdfPage;
    const e = chunk[chunk.length - 1].pdfPage;
    out.push({
      titleOrig: `第 ${out.length + 1} 节 (P.${s}–${e})`,
      startPage: s,
      endPage: e,
      markdown: joinPageMarkdowns(chunk)
    });
  }
  return out;
}

/* ==================== Smart Outline Flattener (Preserves Top-Level Chapter Hierarchy) ==================== */
export async function extractCleanOutline(pdf) {
  const tocEntries = [];
  try {
    const outline = await pdf.getOutline();
    if (!Array.isArray(outline) || outline.length === 0) return tocEntries;

    const resolvePage = async (item) => {
      try {
        let dest = item.dest;
        if (typeof dest === 'string') dest = await pdf.getDestination(dest);
        if (Array.isArray(dest) && Number.isInteger(dest[0]) && dest[0] >= 0) return dest[0] + 1;
        if (Array.isArray(dest) && dest[0]) {
          return (await pdf.getPageIndex(dest[0])) + 1;
        }
      } catch {
        // ignore
      }
      return 0;
    };

    const topItems = [];
    for (const item of outline) {
      const title = (item.title || '').replace(/\s+/g, ' ').trim();
      if (!title) continue;
      const pdfPage = await resolvePage(item);
      topItems.push({ title, pdfPage, children: item.items || [] });
    }

    // If top-level only has a few Part/Book wrappers (<= 5) that hold real chapter children, unwrap 1 level
    const meaningfulTop = topItems.filter((it) => !isFrontOrJunkTitle(it.title));
    const hasPartWrappers =
      meaningfulTop.length <= 6 &&
      meaningfulTop.some((it) => it.children.length >= 2);

    if (hasPartWrappers) {
      for (const it of topItems) {
        if (it.children.length >= 2) {
          for (const ch of it.children) {
            const cTitle = (ch.title || '').replace(/\s+/g, ' ').trim();
            if (!cTitle) continue;
            const cPage = await resolvePage(ch);
            if (cPage > 0) tocEntries.push({ title: cTitle, pdfPage: cPage });
          }
        } else if (it.pdfPage > 0) {
          tocEntries.push({ title: it.title, pdfPage: it.pdfPage });
        }
      }
    } else {
      for (const it of topItems) {
        if (it.pdfPage > 0) tocEntries.push({ title: it.title, pdfPage: it.pdfPage });
      }
    }
  } catch {
    // ignore outline error
  }
  return tocEntries;
}

/* ==================== Top-Level Pipeline ==================== */
export async function parsePdfDocument(pdf, options = {}) {
  const { bookTitle = '', spreadSplit = false, onProgress = () => {}, readPages, forceScan, signal } = options;
  const numPages = pdf.numPages;

  let metaTitle = '';
  let metaAuthor = '';
  try {
    const meta = await pdf.getMetadata();
    metaTitle = meta?.info?.Title || '';
    metaAuthor = meta?.info?.Author || '';
  } catch {
    // ignore
  }

  const tocEntries = await extractCleanOutline(pdf);

  let autoSpread = Boolean(spreadSplit);
  if (!autoSpread && !options.singlePage && numPages > 0) {
    let wideCount = 0;
    // Short scans are often two or three full spreads. Count distinct
    // physical pages so the final page is never overrepresented.
    const samplePages = numPages <= 4 ? Array.from({length:numPages}, (_,i)=>i+1)
      : [...new Set([2, 3, Math.min(numPages, 6), Math.min(numPages, 12)])];
    for (const sp of samplePages) {
      if (sp < 1 || sp > numPages) continue;
      const pg = await pdf.getPage(sp);
      const vp = pg.getViewport({ scale: 1 });
      if (vp.width > vp.height * 1.18) wideCount++;
    }
    if (wideCount >= Math.ceil(samplePages.length * 0.6)) {
      autoSpread = true;
    }
  }

  // Pass 1: Extract geometric lines page by page
  const rawLogicalPages = [];
  for (let pno = 1; pno <= numPages; pno++) {
    signal?.throwIfAborted();
    if (pno === 1 || pno % 5 === 0 || pno === numPages) {
      onProgress(`正在检查文字层与页面 (${pno} / ${numPages} 页)…`, 16 + (pno / numPages) * (readPages ? 12 : 70));
    }
    const page = await pdf.getPage(pno);
    const vp = page.getViewport({ scale: 1 });
    const tc = forceScan && readPages ? {items:[]} : await page.getTextContent();
    const items = tc.items || [];
    page.cleanup?.();

    const isSpread = spreadSplit || (autoSpread && vp.width > vp.height * 1.12);
    if (isSpread) {
      const midX = vp.width / 2;
      const leftItems = items.filter((it) => it.transform && it.transform[4] < midX);
      const rightItems = items.filter((it) => it.transform && it.transform[4] >= midX);
      rawLogicalPages.push({ pdfPage: pno, pageHeight: vp.height, pageWidth: midX, lines: extractGeometricLines(leftItems) });
      rawLogicalPages.push({ pdfPage: pno, pageHeight: vp.height, pageWidth: midX, offsetX: midX, lines: extractGeometricLines(rightItems) });
    } else {
      rawLogicalPages.push({ pdfPage: pno, pageHeight: vp.height, pageWidth: vp.width, lines: extractGeometricLines(items) });
    }
  }

  if (readPages) {
    const result = await readPages(rawLogicalPages, tocEntries);
    if (result) return { metaTitle, metaAuthor, numPages, ...result };
  }

  // Pass 2: Book-wide running headers, footers & DOI boilerplate removal
  onProgress('正在剔除页眉页脚并分析全书排版参数…', 88);
  const knownTitles = [bookTitle, metaTitle, ...tocEntries.map((e) => e.title)].filter(Boolean);
  stripBookRunningHeadersFooters(rawLogicalPages, knownTitles);

  // Pass 3: Book-wide typography profiling (body size, line leading, indent style, OCR jitter)
  const profile = profileBookTypography(rawLogicalPages);

  // Pass 4: Adaptive paragraph, blockquote, heading & footnote reconstruction
  const logicalPages = [];
  let totalChars = 0;
  for (const rp of rawLogicalPages) {
    const res = buildPageStructure(rp.lines, rp.pageHeight, rp.pageWidth, profile);
    totalChars += res.markdown.length;
    logicalPages.push({
      pdfPage: rp.pdfPage,
      printedPageNum: rp.printedPageNum || null,
      text: res.markdown,
      rawLines: res.rawLines,
      plainLines: res.plainLines,
      topHead: res.topHead,
      firstParaIndented: res.firstParaIndented,
      firstIsSpecial: res.firstIsSpecial,
      footnotes: res.footnotes
    });
  }

  if (totalChars < Math.min(200, numPages * 22)) {
    return { metaTitle, metaAuthor, numPages, emptyScan: true, chapters: [], profile };
  }

  onProgress('正在智能切分章节与合并跨页断句…', 95);
  const chapters = buildChaptersFromPages(logicalPages, tocEntries, numPages);
  return { metaTitle, metaAuthor, numPages, emptyScan: false, chapters, profile };
}
