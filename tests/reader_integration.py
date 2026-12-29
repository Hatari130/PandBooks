"""Optional browser checks. Run via go test -tags integration ./internal/server."""
import asyncio
import json
import os
from pathlib import Path
import sys
from urllib.parse import urlparse
from xml.etree import ElementTree
from zipfile import ZipFile

from playwright.async_api import async_playwright, expect


async def check_editing(page, base, model):
    main = page.locator('[data-book-id="bk_main"]')
    other = page.locator('[data-book-id="bk_other"]')
    title = page.locator('.sheet-chapter-title')
    await main.click()
    await expect(title).to_have_text("bk_main chapter 1")

    # The first detail request finishes after the second selection.
    delayed = asyncio.Event()
    resume = asyncio.Event()

    async def delay_detail(route):
        delayed.set()
        await resume.wait()
        await route.continue_()

    await page.route("**/api/books/detail?id=bk_other", delay_detail, times=1)
    await other.click()
    await asyncio.wait_for(delayed.wait(), 5)
    async with page.expect_response("**/api/books/detail?id=bk_main"):
        await main.click()
    async with page.expect_response("**/api/books/detail?id=bk_other"):
        resume.set()
    await expect(title).to_have_text("bk_main chapter 1")
    await expect(main).to_have_class("book-item is-active")

    # The same ordering hazard exists when moving between chapters.
    delayed.clear()
    resume.clear()
    await page.route("**/api/chapters/get?bookId=bk_main&num=2", delay_detail, times=1)
    await page.locator('[data-chap-num="2"]').click()
    await asyncio.wait_for(delayed.wait(), 5)
    await page.locator('[data-chap-num="1"]').click()
    await expect(title).to_have_text("bk_main chapter 1")
    async with page.expect_response("**/api/chapters/get?bookId=bk_main&num=2"):
        resume.set()

    requests = []
    page.on("request", lambda r: requests.append(r.url))
    await page.locator('#btn-reader-workspace').click()
    await page.locator('#btn-translate-chapter').click()
    await expect(page.locator('#blk-c1-b1 .is-streaming')).to_contain_text('草稿')
    await expect(title).to_have_text("bk_main chapter 1")
    await page.evaluate("""() => {
        window.shelf = document.querySelector('[data-book-id="bk_main"]');
        window.paper = document.querySelector('#blk-c1-b1');
    }""")
    async with page.expect_response(lambda r: "/api/translate/status?" in r.url and "since=" in r.url):
        pass
    assert await page.evaluate("shelf.isConnected && paper.isConnected")
    assert not any('/api/chapters/get?' in u for u in requests), requests

    await page.locator('#blk-c1-b1').hover()
    await page.locator('[data-edit-block="c1-b1"]').click()
    editor = page.locator('#editor-c1-b1')
    await editor.fill("人工定稿")
    await editor.press("Control+Enter")
    await expect(page.locator('#blk-c1-b1 .block-zh')).to_have_text('人工定稿')
    await page.locator('#blk-c1-b2').hover()
    await page.locator('[data-edit-block="c1-b2"]').click()
    draft = page.locator('#editor-c1-b2')
    await draft.fill('尚未保存的手稿')
    await page.evaluate("window.editorNode = document.querySelector('#editor-c1-b2')")
    async with page.expect_response("**/api/chapters/get?bookId=bk_main&num=1"):
        await page.request.post(model + "/release")
    await expect(page.locator('#live-job-pill')).to_be_hidden()
    await expect(draft).to_have_value('尚未保存的手稿')
    assert await page.evaluate("editorNode.isConnected && document.activeElement === editorNode")
    await draft.press("Escape")
    await expect(page.locator('#blk-c1-b2 .block-zh')).to_have_text('第二段译文')
    await expect(page.locator('#blk-c1-b1 .block-zh')).to_have_text('人工定稿')
    assert sum('/api/chapters/get?' in u for u in requests) == 1, requests

    # Exercise a real local translation, holding the start reply until all
    # writes are committed. The UI sees only the already finished job.
    async def finish_before_start_reply(route):
        started = await route.fetch()
        assert started.ok
        async with asyncio.timeout(10):
            while True:
                status = await page.request.get(base + "/api/translate/status?bookId=bk_main")
                job = (await status.json())["jobStatus"]
                if not job["running"]:
                    break
                await asyncio.sleep(0.03)
        assert job["chapterNum"] == 2 and job["doneJobs"] == 2, job
        await route.fulfill(json={"ok": True, "jobStatus": job})

    await page.route("**/api/translate/start", finish_before_start_reply, times=1)
    await page.locator('[data-chap-num="2"]').click()
    await expect(title).to_have_text("bk_main chapter 2")
    await page.locator('#btn-translate-chapter').click()
    await expect(page.locator('#blk-c2-b2 .block-zh')).to_have_text('第二段译文')
    await page.locator('[data-chap-num="1"]').click()
    await expect(title).to_have_text("bk_main chapter 1")
    print("PASS job completed before the first poll", flush=True)

    page.on("dialog", lambda dialog: dialog.accept())
    async with page.expect_response("**/api/books/reparse"):
        await page.locator('#btn-reparse-toc').click()
    await expect(page.locator('#btn-reparse-toc')).to_be_enabled(timeout=30000)
    await page.reload(wait_until="domcontentloaded")
    await expect(page.locator('#blk-c1-b1 .block-zh')).to_have_text('人工定稿')
    await expect(page.locator('#blk-c1-b2 .block-zh')).to_have_text('第二段译文')
    print("PASS delayed book/chapter responses, unchanged polls, live edits, failure + reload", flush=True)


async def check_exports(page, base, book, marker):
    for kind in ("epub_zh", "md_bi", "epub_orig", "md_orig"):
        result = await page.request.post(base + "/api/export", data={
            "bookId": book["id"], "format": kind, "reveal": False
        }, timeout=90000)
        assert result.ok, await result.text()
        with ZipFile((await result.json())["fullPath"]) as archive:
            assert archive.testzip() is None
            if kind == "md_orig":
                files = [name for name in archive.namelist() if name.endswith(".md") and name != "complete.md"]
                assert len(files) == len(book["chapters"])
                complete = archive.read("complete.md").decode("utf-8")
                assert complete.strip() and marker not in complete
            elif kind == "md_bi":
                files = [name for name in archive.namelist()
                         if name.endswith(".zh.md") and name != "complete.zh.md"]
                assert len(files) == len(book["chapters"])
                assert marker in archive.read("complete.zh.md").decode("utf-8")
            else:
                assert archive.namelist()[0] == "mimetype"
                assert archive.read("mimetype") == b"application/epub+zip"
                chapters = [name for name in archive.namelist() if name.startswith("OEBPS/ch_")]
                assert len(chapters) == len(book["chapters"])
                for name in archive.namelist():
                    if name.endswith((".xml", ".opf", ".ncx", ".xhtml")):
                        ElementTree.fromstring(archive.read(name))
                first = archive.read("OEBPS/ch_001.xhtml").decode("utf-8")
                assert (marker in first) == (kind == "epub_zh")


def compare_layout(actual, expected):
    book = actual["index"]
    for field in ("index", "pages", "chapters", "blocks"):
        if actual[field] != expected[field]:
            raise AssertionError(f"PDF {book} {field}: expected {expected[field]}, got {actual[field]}")
    for n, (got, want) in enumerate(zip(actual["starts"], expected["starts"], strict=True), 1):
        if got != want:
            raise AssertionError(f"PDF {book} chapter {n}: expected page {want}, got {got}")


async def check_pdfs(page, base):
    paths = [Path(p) for p in os.environ["PANDBOOKS_TEST_PDFS"].split(os.pathsep) if p]
    baseline_file = os.getenv("PANDBOOKS_PDF_BASELINE")
    expected = None
    if baseline_file:
        expected = json.loads(Path(baseline_file).read_text(encoding="utf-8-sig"))
        if len(expected) != len(paths):
            raise AssertionError(f"Baseline covers {len(expected)} PDFs, received {len(paths)}")
    report = []
    page.on("dialog", lambda dialog: dialog.accept())
    for n, path in enumerate(paths, 1):
        async with page.expect_file_chooser() as picker:
            await page.locator('#dropzone' if n == 1 else '#btn-new-book').click()
        await (await picker.value).set_files(path)
        await expect(page.locator('#pdf-file-name')).to_have_text(path.name)
        await expect(page.locator('#pdf-import-dialog [value=pdf_local]')).to_be_checked()
        async with page.expect_response("**/api/books/finalize-parse", timeout=240000) as result:
            await page.locator('#pdf-confirm').click()
        response = await result.value
        assert response.ok, await response.text()
        book = (await response.json())["book"]
        assert book["sourceFileName"] == path.name and book["parseStatus"] == "ready", path
        assert not book.get("ocrPages"), "unexpected OCR in text layer PDF"
        assert book["pageCount"] and book["totalBlocks"] and book["chapters"], path
        await expect(page.locator('#book-list .book-item')).to_have_count(n, timeout=20000)
        await expect(page.locator('.sheet-page-range')).to_be_visible(timeout=20000)
        await expect(page.locator('.chap-item')).to_have_count(len(book["chapters"]))
        starts = [ch['startPage'] for ch in book["chapters"]]
        assert starts == sorted(starts), starts
        assert all(1 <= c["startPage"] <= c["endPage"] <= book["pageCount"] for c in book["chapters"])
        assert sum(ch["totalBlocks"] for ch in book["chapters"]) == book["totalBlocks"]
        row = dict(index=n, pages=book["pageCount"], chapters=len(starts),
                   blocks=book["totalBlocks"], starts=starts)
        report.append(row)
        print("PDF", json.dumps(row, separators=(",", ":")), flush=True)
        if expected is not None:
            compare_layout(row, expected[n - 1])

        # Edits are confined to the disposable library. Verify the complete
        # workflow for each supplied PDF, including the saved archives.
        marker = f"校订样稿第{n}册"
        await page.locator('#btn-reader-workspace').click()
        first_row = page.locator("#paper-sheet .block-row").first
        await first_row.hover()
        await first_row.locator("[data-edit-block]").click()
        await page.locator(".block-editor").fill(marker)
        await page.locator(".block-editor").press("Control+Enter")
        await expect(first_row.locator(".block-zh")).to_have_text(marker)
        async with page.expect_response("**/api/books/finalize-parse", timeout=240000) as result:
            await page.locator('#btn-reparse-toc').click()
        again = (await (await result.value).json())["book"]
        assert again["id"] == book["id"] and again["parseRevision"] != book["parseRevision"]
        assert [c["startPage"] for c in again["chapters"]] == starts
        assert again["totalBlocks"] == book["totalBlocks"]
        assert again["translatedCount"] == 1
        await expect(page.locator('#btn-reparse-toc')).to_be_enabled()
        await expect(first_row.locator(".block-zh")).to_have_text(marker)
        await check_exports(page, base, again, marker)
    # The grid also has to work with real covers, long filenames and mixed
    # scripts. Keep the original book names and covers out of test artifacts.
    await page.locator('#shelf-home').click()
    cards = page.locator('#shelf-books .shelf-card')
    await expect(cards).to_have_count(len(paths))
    await expect(page.locator('#pdf-import-dialog')).to_be_hidden()
    await page.set_viewport_size({"width":886, "height":563})
    for view in ('list', 'covers'):
        await page.locator(f'#shelf-views [data-view="{view}"]').click()
        assert await page.locator("#view-import").evaluate("el=>el.scrollWidth<=el.clientWidth+1")
        assert await cards.evaluate_all("""cards=>cards.every(card=>{
            const rect=card.getBoundingClientRect();
            return rect.left>=0 && rect.right<=window.innerWidth && card.scrollWidth<=card.clientWidth+1;
        })""")
    await cards.last.scroll_into_view_if_needed()
    cover = cards.last.locator('img')
    await cover.evaluate('img=>img.decode()')
    await expect(cover).to_have_css("filter","none")
    from studio_integration import toggle_ink
    await toggle_ink(page,True)
    await expect(cover).to_have_css("filter","grayscale(1)")
    await toggle_ink(page,False)
    await expect(cover).to_have_css("filter","none")
    await cards.first.click()
    await expect(page.locator('#view-book')).to_be_visible()
    print("PASS real PDF shelf, long titles, lazy covers and opening from grid",flush=True)
    if expected is not None:
        print("PASS layout baseline for", sum(r["chapters"] for r in report), "chapter starts", flush=True)
    print("PASS edits, reparse, original and translation exports for", len(report), "PDFs", sum(r["pages"] for r in report), "pages", flush=True)


async def main():
    test, base, *args = sys.argv[1:]
    assert urlparse(base).hostname == "127.0.0.1"
    async with async_playwright() as p:
        browser = await p.chromium.launch(channel="msedge", headless=True,
            args=["--disable-background-networking", "--disable-sync", "--no-first-run", "--disable-extensions"])
        try:
            page = await browser.new_page(viewport={"width": 1440, "height": 930})
            page.set_default_timeout(15000)
            errors = []
            page.on('pageerror', lambda error: errors.append(error.stack or str(error)))
            await page.goto(base, wait_until="networkidle")
            if test == "companion":
                from studio_integration import check_companion
                await check_companion(page, base)
            elif test in ("plugins","plugin-restart"):
                from settings_integration import check_plugins
                await check_plugins(page,test=="plugin-restart")
            elif test == "translation":
                from translation_integration import check_translation
                await check_translation(page, base, args[0], check_exports)
            elif test == "settings":
                from settings_integration import check_settings
                await check_settings(page)
            elif test == "home":
                from studio_integration import check_home
                await check_home(page, base)
            elif test == "catalog":
                from catalog_integration import check_catalog
                await check_catalog(page)
            elif test == "editing":
                await check_editing(page, base, args[0])
            elif test == "pdfs":
                await check_pdfs(page, base)
            elif test == "scan":
                from scan_integration import check_scans
                await check_scans(page,base,Path(args[0]))
            else:
                raise ValueError(test)
            assert not errors, errors
        finally:
            await browser.close()


if __name__ == "__main__":
    if not __debug__:
        raise RuntimeError("Run browser checks with Python assertions enabled")
    asyncio.run(main())
