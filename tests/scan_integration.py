"""Exercise real image-only PDFs, native system OCR and the full local reader."""
import difflib
import json
import os
import shutil
from pathlib import Path
from urllib.parse import parse_qs, urlparse
from xml.etree import ElementTree
from zipfile import ZipFile

from playwright.async_api import expect

from scan_fixture import TITLE, CHAPTERS, build_scan


async def manuscript(page, base, book):
    sections = []
    for ch in book['chapters']:
        response = await page.request.get(base+'/api/chapters/get', params={
            'bookId': book['id'], 'num': ch['number']})
        assert response.ok, await response.text()
        sections.append((await response.json())['chapter'])
    return sections


async def select_pdf(page, file, method='pdf_local'):
    await page.locator('#file-input').set_input_files(file)
    dialog = page.locator('#pdf-import-dialog')
    await expect(dialog).to_be_visible()
    await expect(dialog.locator('[value=pdf_local]')).to_be_checked()
    await expect(dialog.locator('#chk-spread-split')).not_to_be_checked()
    if method != 'pdf_local':
        await dialog.locator(f'[value={method}]').check()
    await dialog.locator('#pdf-confirm').click()


async def import_scan(page, base, file, method='pdf_local'):
    async with page.expect_response("**/api/books/finalize-parse", timeout=120000) as result:
        await select_pdf(page, file, method)
    reply = await result.value
    assert reply.ok, await reply.text()
    book = (await reply.json())['book']
    assert book['parseStatus'] == 'ready', book
    await expect(page.locator('.sheet-page-range')).to_be_visible(timeout=20000)
    await expect(page.locator('html')).to_have_attribute('data-workspace', 'read')
    await expect(page.locator('#btn-translate-book')).to_be_hidden()
    await expect(page.locator('#btn-export-menu')).to_be_enabled()
    assert not await page.locator('.block-placeholder').count()
    return book, await manuscript(page, base, book)


def check_layout(book, sections, spread=False):
    expected = ''.join(''.join(p) for _, p in CHAPTERS)
    actual = ''.join(b['orig'] for ch in sections for b in ch['blocks'])
    compare = difflib.SequenceMatcher(None, expected, actual, autojunk=False)
    matched = sum(m.size for m in compare.get_matching_blocks())
    stats = dict(pages=book['pageCount'], scanned=book.get('ocrPages', 0),
                 starts=[c['startPage'] for c in sections],
                 paragraphs=[len(c['blocks']) for c in sections],
                 expected=len(expected), actual=len(actual), matched=matched,
                 similarity=round(compare.ratio()*100, 3))
    print('READ', json.dumps(stats), flush=True)
    if compare.ratio() < .999:
        print('DIFF', [(expected[i:j][:14], actual[x:y][:14]) for tag, i, j, x, y
                       in compare.get_opcodes() if tag != 'equal'][:16], flush=True)
    assert [c['titleOrig'] for c in sections] == [t for t, _ in CHAPTERS]
    assert book['sourceLang'] == 'zh' and not book.get('unreadPages')
    assert compare.ratio() > .95
    assert TITLE not in actual
    assert stats['starts'] == ([1, 2, 3] if spread else [1, 3, 5])
    assert stats['paragraphs'] == [len(p) for _, p in CHAPTERS]
    if not spread:
        assert all(sum(b['sourceEnd'] > b['sourcePage'] for b in ch['blocks']) == 1 for ch in sections)
    return stats


async def select_chapter(page, n):
    await page.locator('[data-chap-num="'+str(n)+'"]').click()
    await expect(page.locator('.sheet-chapter-title')).to_have_text(CHAPTERS[n-1][0])


async def proofread(page, sections, art):
    edits = 0
    for ch, (title, paras) in zip(sections, CHAPTERS, strict=True):
        await select_chapter(page, ch['number'])
        for block, original in zip(ch['blocks'], paras, strict=True):
            if block['orig'] == original:
                continue
            # Only the test knows the reference. Enter corrections through the
            # reader, never by modifying stored manuscript files directly.
            row = page.locator('#blk-'+block['id'])
            await row.hover()
            await row.locator('[data-correct]').click()
            await expect(page.locator('#source-canvas')).to_be_visible()
            await expect(page.locator('#source-highlights span').first).to_be_visible()
            await expect(page.locator('#source-page')).to_have_value(str(block['sourcePage']))
            await expect(page.locator('#proof-text')).to_have_value(block['orig'])
            if edits == 0:
                await page.screenshot(path=art/'compare.png')
            await page.locator('#proof-text').fill(original)
            await page.locator('#proof-save').click()
            await expect(row.locator('.block-orig')).to_have_text(original)
            await expect(row.locator('[data-correct]')).to_have_class('proof-button is-corrected')
            edits += 1
    print('PASS source comparison, corrected paragraphs', edits, flush=True)
    return edits


async def verify_exports(page, base, book, art):
    await page.locator('#btn-export-menu').click()
    await expect(page.locator('[data-export="epub_orig"]')).to_be_visible()
    await expect(page.locator('[data-export="md_orig"]')).to_be_visible()
    await expect(page.locator('[data-export="epub_zh"]')).to_be_hidden()
    await page.locator('#btn-export-menu').click()
    for fmt in ('epub_orig', 'md_orig'):
        response = await page.request.post(base+'/api/export', data={
            'bookId': book['id'], 'format': fmt, 'reveal': False})
        assert response.ok, await response.text()
        path = Path((await response.json())['fullPath'])
        with ZipFile(path) as z:
            assert z.testzip() is None
            if fmt == 'epub_orig':
                epub = art/path.name
                assert z.namelist()[0] == 'mimetype' and z.getinfo('mimetype').compress_type == 0
                assert not any(name.endswith(('.jpg', '.png', '.jpeg')) for name in z.namelist())
                for name in z.namelist():
                    if name.endswith(('.xml', '.opf', '.ncx', '.xhtml')):
                        ElementTree.fromstring(z.read(name))
                assert b'<dc:language>zh-CN</dc:language>' in z.read('OEBPS/content.opf')
                for i, (title, paragraphs) in enumerate(CHAPTERS, 1):
                    tree = ElementTree.fromstring(z.read(f'OEBPS/ch_{i:03d}.xhtml'))
                    assert tree.find('.//{*}h1').text == title
                    assert [''.join(n.itertext()) for n in tree.findall('.//{*}p')] == paragraphs
            else:
                body = z.read('complete.md').decode('utf-8')
                assert len(z.namelist()) == len(CHAPTERS)+1
                for title, paragraphs in CHAPTERS:
                    assert '# '+title in body
                    assert all(p in body for p in paragraphs)
        shutil.copyfile(path, art/path.name)
    print('PASS corrected EPUB and Markdown match the entire original; EPUB uses text, no page images', flush=True)
    return epub


async def reimport_edition(page, base, epub):
    async with page.expect_response("**/api/books/upload") as result:
        await page.locator('#file-input').set_input_files(epub)
    reply = await result.value
    assert reply.ok, await reply.text()
    data = await reply.json()
    book = data['book']
    assert book['titleOrig'] == TITLE and book['sourceLang'] == 'zh' and book['sourceFormat'] == 'epub', book
    assert not data['needsLocalPdfParse']
    chapters = await manuscript(page, base, book)
    assert [c['titleOrig'] for c in chapters] == [name for name, _ in CHAPTERS], book
    for ch, (_, paragraphs) in zip(chapters, CHAPTERS, strict=True):
        assert [block['orig'] for block in ch['blocks']] == paragraphs, ch
    await expect(page.locator('.sheet-chapter-title')).to_have_text(CHAPTERS[0][0])
    await expect(page.locator('#btn-source-page')).to_be_hidden()
    await expect(page.locator('#btn-reparse-options')).to_be_hidden()
    await expect(page.locator('.read-row')).to_have_count(len(CHAPTERS[0][1]))
    await page.locator('.read-row [data-correct]').first.click()
    await expect(page.locator('#proof-text')).to_have_value(CHAPTERS[0][1][0])
    await expect(page.locator('#source-view')).to_be_hidden()
    await page.locator('#source-close').click()
    print('PASS EPUB imported back as Chinese text, 3 chapters and all 18 paragraphs', flush=True)


async def test_reader(page, art):
    await select_chapter(page, 1)
    await page.locator('#btn-reader-style').click()
    await page.locator('[data-font="sans"]').click()
    await page.locator('#read-size').fill('22')
    await page.locator('#read-leading').fill('2.1')
    await page.locator('#read-measure').fill('680')
    await expect(page.locator('.read-row .block-orig').first).to_have_css('font-size', '22px')
    await page.screenshot(path=art/'style.png')
    await page.locator('#btn-style-close').click()
    await page.locator('#btn-next-chapter').click()
    await expect(page.locator('.sheet-chapter-title')).to_have_text(CHAPTERS[1][0])
    await page.locator('#blocks-scroll').evaluate('(box)=>box.scrollTop=462')
    await expect(page.locator('#reader-location')).not_to_contain_text('·  0%')
    async with page.expect_response("**/api/reader/record") as saved:
        await page.locator('#btn-bookmark').click()
    assert (await saved.value).ok
    await expect(page.locator('#btn-bookmark')).to_have_attribute('aria-pressed', 'true')
    await page.reload(wait_until='networkidle')
    await expect(page.locator('.sheet-chapter-title')).to_have_text(CHAPTERS[1][0])
    await expect(page.locator('.read-row .block-orig').first).to_have_css('font-size', '22px')
    await expect(page.locator('#paper-sheet')).to_have_attribute('data-font', 'sans')
    await expect(page.locator('#reader-tones, #btn-paper-tone')).to_have_count(0)
    offset = await page.locator('#blocks-scroll').evaluate('s=>s.scrollTop')
    assert abs(offset-462) < 20, offset
    await page.keyboard.press('Alt+Home')
    await expect(page.locator('#continue-meta')).to_contain_text(CHAPTERS[1][0])
    await expect(page.locator('#continue-meta')).to_contain_text('页')
    await expect(page.locator('#continue-percent')).to_contain_text('%')
    await expect(page.locator('#shelf-books .shelf-cover img')).to_have_count(1)
    await page.locator('[data-filter="marked"]').click()
    await expect(page.locator('#shelf-books .shelf-card')).to_have_count(1)
    await page.locator('[data-filter="all"]').click()
    await page.locator('#continue-book').click()
    await expect(page.locator('.sheet-chapter-title')).to_have_text(CHAPTERS[1][0])
    await expect(page.locator('#btn-bookmark')).to_have_attribute('aria-pressed','true')
    restored = await page.locator('#blocks-scroll').evaluate('s=>s.scrollTop')
    assert abs(restored-offset)<20, (offset,restored)
    print('PASS scanned book: saved chapter, original page, bookmark filter and reading offset on Continue',flush=True)
    await page.keyboard.press('Control+f')
    await page.locator('#reader-query').fill('七排九座')
    await expect(page.locator('#reader-hits .reader-entry')).to_have_count(1)
    await page.locator('#reader-hits .reader-entry').click()
    await expect(page.locator('mark.reader-hit')).to_have_text('七排九座')
    await page.screenshot(path=art/'search.png')
    await page.locator('[data-tab="marks"]').click()
    await page.locator('.reader-mark-row .reader-entry').click()
    await expect(page.locator('.sheet-chapter-title')).to_have_text(CHAPTERS[1][0])
    await expect(page.locator('#btn-bookmark')).to_have_attribute('aria-pressed', 'true')
    await page.locator('[data-tab="contents"]').click()
    await page.locator('#btn-reader-focus').click()
    await expect(page.locator('#dock-island')).to_be_hidden()
    await expect(page.locator('#btn-bookmark')).to_have_attribute('aria-pressed', 'true')
    await page.evaluate("Promise.all(document.getAnimations().filter(a=>a.effect.getTiming().iterations!==Infinity).map(a=>a.finished.catch(()=>{})))")
    await page.screenshot(path=art/'focus.png')
    await page.keyboard.press('Escape')
    await expect(page.locator('#dock-island')).to_be_visible()
    await page.locator('#btn-reader-style').click()
    await page.locator('#btn-reader-reset').click()
    await page.locator('#btn-style-close').click()
    await page.locator('#btn-reader-workspace').click()
    await expect(page.locator('#btn-translate-chapter')).to_be_visible()
    await page.screenshot(path=art/'translate.png')
    await page.locator('#btn-workspace-read').click()
    await expect(page.locator('#btn-translate-chapter')).to_be_hidden()
    await expect(page.locator('#btn-bookmark')).to_have_attribute('aria-pressed', 'true')
    print('PASS reading progress after reload, layout, search, bookmarks, focus and translation toggle', flush=True)


async def pause_and_resume(page, base, path):
    # Pause at a known point, after the first page is durably cached but
    # before rendering the second one. The normal UI must resume after reload.
    async def stop_at_second(route):
        params = parse_qs(urlparse(route.request.url).query)
        if params.get('page') == ['2'] and route.request.method == 'GET':
            await page.locator('#btn-stop-scan').click()
            await route.abort()
        else:
            await route.continue_()

    await page.route('**/api/ocr/page?*', stop_at_second)
    async with page.expect_response("**/api/books/finalize-parse", timeout=60000) as result:
        await select_pdf(page, path)
    data = await (await result.value).json()
    assert data['book']['parseStatus'] == 'error' and '暂停' in data['book']['parseMessage'], data
    await page.unroute('**/api/ocr/page?*', stop_at_second)
    await expect(page.locator('#btn-local-scan')).to_be_visible()
    await page.reload(wait_until='networkidle')
    await expect(page.locator('#book-parse-msg')).to_contain_text('暂停')
    async with page.expect_response("**/api/books/finalize-parse", timeout=120000) as result:
        await page.locator('#btn-reparse-toc').click()
    reply = await result.value
    assert reply.ok, await reply.text()
    book = (await reply.json())['book']
    assert book['id'] == data['book']['id'] and book['parseStatus'] == 'ready'
    await expect(page.locator('.sheet-page-range')).to_be_visible()
    await expect(page.locator('#btn-reader-workspace')).to_be_enabled()
    print('PASS pause after first scan, reopen and resume from cache', flush=True)
    return book, await manuscript(page, base, book)


async def check_scans(page, base, folder):
    page.on('dialog', lambda d: d.accept())
    requests = []
    page.on('request', lambda r: requests.append((r.method, r.url)))
    art = Path(os.getenv('PANDBOOKS_SCAN_ARTIFACTS') or folder)
    art.mkdir(parents=True, exist_ok=True)
    await page.set_viewport_size({"width": 1226, "height": 763})
    await page.screenshot(path=art/'library.png')
    path = build_scan(folder/(TITLE+'.pdf'))
    shutil.copyfile(path, art/(TITLE+'（扫描样本）.pdf'))
    book, sections = await pause_and_resume(page, base, path)
    stats = check_layout(book, sections)
    assert stats['scanned'] == 6 and book['translatedCount'] == 0
    # Keep a separate uncorrected reader edition for honest comparison.
    raw = await page.request.post(base+'/api/export', data={
        'bookId': book['id'], 'format': 'epub_orig', 'reveal': False})
    assert raw.ok, await raw.text()
    raw_edition = art/(TITLE+'（OCR 初稿）.epub')
    shutil.copyfile(Path((await raw.json())['fullPath']), raw_edition)
    with ZipFile(raw_edition) as archive:
        for i, ch in enumerate(sections, 1):
            tree = ElementTree.fromstring(archive.read(f'OEBPS/ch_{i:03d}.xhtml'))
            assert [''.join(p.itertext()) for p in tree.findall('.//{*}p')] == [b['orig'] for b in ch['blocks']]
    print('PASS uncorrected EPUB captures actual native OCR before any proofing', flush=True)
    await page.locator('#btn-source-page').click()
    await expect(page.locator('#source-canvas')).to_be_visible()
    await expect(page.locator('#source-highlights span')).to_have_count(1)
    await page.locator('#source-canvas').click()
    await expect(page.locator('#source-sheet')).to_have_class('zoomed')
    await page.locator('#source-next').click()
    await expect(page.locator('#source-page')).to_have_value('2')
    await expect(page.locator('#source-canvas')).to_be_visible()
    await page.locator('#source-close').click()
    await page.locator('[data-correct-title]').click()
    await expect(page.locator('#proof-text')).to_have_value(CHAPTERS[0][0])
    await page.locator('#proof-text').fill('第一章 河岸的电影院')
    await page.locator('#proof-text').press('Control+Enter')
    await expect(page.locator('.sheet-chapter-title')).to_have_text('第一章 河岸的电影院')
    await page.locator('[data-correct-title]').click()
    await page.locator('#proof-revert').click()
    await page.locator('#proof-save').click()
    await expect(page.locator('.sheet-chapter-title')).to_have_text(CHAPTERS[0][0])
    edits = await proofread(page, sections, art)
    # Re-recognition reads saved OCR boxes, then matches corrections by source.
    async with page.expect_response("**/api/books/finalize-parse") as result:
        await page.locator('#btn-reparse-toc').click()
    response = await result.value
    assert response.ok, await response.text()
    data = await response.json()
    book = data['book']
    assert data['unmatched'] == 0 and book['translatedCount'] == 0
    assert sum(c.get('correctedCount', 0) for c in book['chapters']) == edits
    assert sum(m == 'POST' and '/api/ocr/page?' in u for m, u in requests) == 6
    await expect(page.locator('#btn-reparse-toc')).to_be_enabled()
    corrected = await manuscript(page, base, book)
    for ch, (_, paragraphs) in zip(corrected, CHAPTERS, strict=True):
        assert [b['orig'] for b in ch['blocks']] == paragraphs
    epub = await verify_exports(page, base, book, art)
    await test_reader(page, art)
    await select_chapter(page, 1)
    await expect(page.locator('#toast')).not_to_have_class('toast is-visible')
    await page.evaluate("Promise.all(document.getAnimations().filter(a=>a.effect.getTiming().iterations!==Infinity).map(a=>a.finished.catch(()=>{})))")
    await page.screenshot(path=art/'read.png')
    await page.set_viewport_size({"width": 886, "height": 563})
    await page.locator('#btn-theme-toggle').click()
    await expect(page.locator('html')).to_have_attribute('data-theme', 'dark')
    await expect(page.locator('#blocks-scroll')).to_have_css('background-color', 'rgb(32, 35, 43)')
    await page.evaluate("Promise.all(document.getAnimations().filter(a=>a.effect.getTiming().iterations!==Infinity).map(a=>a.finished.catch(()=>{})))")
    await page.screenshot(path=art/'compact.png')
    for name in ['#btn-next-chapter', '#btn-source-page', '#btn-reader-style', '#btn-reader-focus',
                 '#btn-export-menu', '#btn-toggle-dock', '#btn-plugin-vocab']:
        await expect(page.locator(name)).to_be_in_viewport(ratio=.98)
    await page.locator('#btn-toggle-dock').click()
    await expect(page.locator('#dock-island')).to_have_class('dock-island is-collapsed')
    await page.locator('#btn-toggle-dock').click()
    await expect(page.locator('#dock-island')).to_have_class('dock-island')
    await page.locator('#btn-theme-toggle').click()
    await expect(page.locator('html')).to_have_attribute('data-theme', 'light')
    await page.set_viewport_size({"width": 1226, "height": 763})
    await reimport_edition(page, base, epub)
    spread = build_scan(folder/'双页对开.pdf', spread=True)
    spread_book, parts = await import_scan(page, base, spread)
    spread_stats = check_layout(spread_book, parts, spread=True)
    assert spread_stats['scanned'] == 3
    text = build_scan(folder/'中文文字层.pdf', text_layer=True)
    text_book, parts = await import_scan(page, base, text)
    text_stats = check_layout(text_book, parts)
    assert text_stats['scanned'] == 0
    mixed = build_scan(folder/'混合文字层.pdf', text_layer=True, scan_pages=(2, 5))
    mixed_book, parts = await import_scan(page, base, mixed)
    mixed_stats = check_layout(mixed_book, parts)
    assert mixed_stats['scanned'] == 2 and not mixed_book.get('forceScan')
    before = sum(m == 'POST' and '/api/ocr/page?' in u for m, u in requests)
    async with page.expect_response("**/api/books/finalize-parse") as result:
        await page.locator('#btn-reparse-toc').click()
    reply = await result.value
    assert reply.ok and (await reply.json())['book']['ocrPages'] == 2
    assert sum(m == 'POST' and '/api/ocr/page?' in u for m, u in requests) == before
    print('PASS mixed book uses OCR only on two image-only pages, including after reparse', flush=True)
    for method, layout, count in [('scan','single',6), ('auto','auto',2)]:
        await expect(page.locator('#btn-reparse-toc')).to_be_enabled()
        await page.locator('#btn-reparse-options').click()
        await expect(page.locator('#reparse-dialog')).to_be_visible()
        if method == 'auto':
            await expect(page.locator('#reparse-form [name="method"][value="scan"]')).to_be_checked()
            await expect(page.locator('#reparse-form [name="layout"][value="single"]')).to_be_checked()
        await page.locator(f'#reparse-form [name="method"][value="{method}"]').check()
        await page.locator(f'#reparse-form [name="layout"][value="{layout}"]').check()
        if method == 'scan':
            await page.screenshot(path=art/'options.png')
        async with page.expect_response("**/api/books/finalize-parse", timeout=60000) as result:
            await page.locator('#reparse-apply').click()
        reply = await result.value
        assert reply.ok, await reply.text()
        changed = (await reply.json())['book']
        assert changed['id'] == mixed_book['id'] and changed['ocrPages'] == count
        assert bool(changed.get('singlePage')) == (layout == 'single')
        assert bool(changed.get('forceScan')) == (method == 'scan')
        assert [c['titleOrig'] for c in changed['chapters']] == [t for t, _ in CHAPTERS]
    assert sum(m == 'POST' and '/api/ocr/page?' in u for m, u in requests) == before+4
    print('PASS switched existing PDF from mixed to forced OCR and back without losing original structure', flush=True)
    await expect(page.locator('#btn-reparse-toc')).to_be_enabled()
    skew = build_scan(folder/'倾斜扫描件.pdf', skew=True)
    skew_book, parts = await import_scan(page, base, skew, method='scan_local')
    assert skew_book.get('forceScan') and skew_book['ocrPages'] == 6
    skew_stats = check_layout(skew_book, parts)
    print('PASS lower-resolution, tilted scans', skew_stats['similarity'], flush=True)
    assert not any('/api/translate/start' in u or '/api/books/start-ocr' in u for _, u in requests)
    assert all(urlparse(u).hostname in (None, '127.0.0.1') for _, u in requests), requests
    print('PASS single-page scans, two-page spreads, embedded text and no cloud calls', flush=True)
