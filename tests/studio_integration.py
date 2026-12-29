"""Interaction checks in an isolated Edge profile, using only loopback services."""
import asyncio
import os
from pathlib import Path
from playwright.async_api import expect


async def shot(page, name):
    out = os.getenv("PANDBOOKS_STUDIO_ARTIFACTS")
    if out:
        path = Path(out)
        path.mkdir(parents=True, exist_ok=True)
        await page.screenshot(path=path / (name + ".png"), animations="disabled")


async def check_palette(page):
    # Verify rendered colours, even where the UI and paper have opposite tones.
    # Only e-ink mode should turn the UI and displayed artwork gray.
    image = page.locator(".home-art")
    theme = await page.locator("html").get_attribute("data-theme")
    await expect(image).to_have_attribute("src","./book-pages-night.webp" if theme == "dark" else "./book-pages.webp")
    await image.evaluate("img=>img.decode()")
    issues = await page.evaluate(r"""() => {
        const failures=[];
        const pixels = text => text.match(/[\d.]+/g)?.map(Number) || [];
        const ink = document.documentElement.dataset.eink === 'true';
        const lum = value => {
            const [r,g,b]=pixels(value).map(n=>{
                const channel=n/255;
                return channel<=.04045 ? channel/12.92 : ((channel+.055)/1.055)**2.4;
            });
            return .2126*r+.7152*g+.0722*b;
        };
        const [ar,ag,ab] = pixels(getComputedStyle(document.documentElement).getPropertyValue('accent-color'));
        if(ink !== (ar === ag && ar === ab)) failures.push(['unexpected accent',ar,ag,ab]);
        for(const el of document.querySelectorAll('.shelf-cover img,.mini-cover img,.topbar-cover img,.home-art,#source-canvas')) {
            if(getComputedStyle(el).filter.includes('grayscale') !== ink)
                failures.push(['unexpected filter', el.className,getComputedStyle(el).filter]);
        }
        for(const el of document.querySelectorAll("button, input, textarea, .ai-msg, .home-cta, .shelf-cover, .paper-sheet, .reader-footer, .progress-fill, .book-item, .mini-cover, .switch-track, .ai-source")) {
            if (!el.getClientRects().length || el.disabled) continue;
            const s=getComputedStyle(el);
            for(const value of [s.color,s.backgroundColor,s.borderTopColor]) {
                const [r,g,b] = pixels(value);
                if (ink && (r!==g || g!==b)) failures.push([el.id || el.className, value]);
            }
            if(!el.matches(".home-cta, .shelf-cover:not(:has(img)), .hero-pill-btn, .paper-sheet, .ai-msg.is-user, .pill-seg .is-active, .mini-cover:not(:has(img))")) continue;
            const bg=s.backgroundColor==='rgba(0, 0, 0, 0)' ? getComputedStyle(el.parentElement).backgroundColor : s.backgroundColor;
            const a=lum(s.color), b=lum(bg);
            if ((Math.max(a,b)+.05)/(Math.min(a,b)+.05)<4.5)
                failures.push([el.id || el.className,s.color,bg]);
        }
        return failures;
    }""")
    assert not issues, issues


async def toggle_ink(page, enabled, selector="#btn-eink"):
    theme = await page.locator("html").get_attribute("data-theme")
    async with page.expect_response("**/api/settings") as event:
        await page.locator(selector).click()
    response = await event.value
    assert response.ok and (await response.json())["settings"]["eInk"] == enabled
    expected = str(enabled).lower()
    await expect(page.locator("#btn-eink")).to_be_enabled()
    await expect(page.locator("#btn-eink")).to_have_attribute("aria-pressed",expected)
    await expect(page.locator("#reader-eink")).to_be_checked(checked=enabled)
    await expect(page.locator("html")).to_have_attribute("data-eink",expected)
    await expect(page.locator("html")).to_have_attribute("data-theme",theme)
    await expect(page.locator("#btn-paper-tone, #reader-tones, [data-tone]")).to_have_count(0)
    await page.mouse.move(0,0)
    await check_palette(page)


async def check_pdf_picker(page):
    """Unconfirmed and invalid files must never reach the server."""
    uploads = []
    async def intercept(route):
        uploads.append(route.request.post_data_buffer)
        await route.fulfill(status=400, json={"error":True,"message":"模拟导入失败"})
    await page.route("**/api/books/upload",intercept)
    dialog = page.locator("#pdf-import-dialog")
    split = page.locator("#chk-spread-split")
    def choice(value):
        return dialog.locator(f'[name="method"][value="{value}"]')
    sample = {"name":"城市影像笔记.PDF","mimeType":"application/pdf","buffer":b"%PDF-1.7"*146912}
    async with page.expect_file_chooser() as picker:
        await page.keyboard.press("Control+o")
    await (await picker.value).set_files({"name":"empty.pdf","mimeType":"application/pdf","buffer":b""})
    await expect(page.locator("#import-error")).to_be_visible()
    await expect(dialog).to_be_hidden()
    async with page.expect_file_chooser() as picker:
        await page.locator("#dropzone").click()
    await (await picker.value).set_files(sample)
    await expect(dialog).to_be_visible()
    await expect(page.locator("#pdf-file-name")).to_have_text(sample["name"])
    await expect(page.locator("#pdf-file-size")).to_contain_text("MB")
    await expect(choice("pdf_local")).to_be_checked()
    await expect(split).not_to_be_checked()
    await expect(page.locator("#import-error")).to_be_hidden()
    await shot(page,"pdf-options")
    await check_palette(page)
    await page.set_viewport_size({"width":886,"height":563})
    await choice("scan_local").check()
    await page.locator("#pdf-spread").click()
    await expect(split).to_be_checked()
    await expect(choice("scan_local")).to_be_checked()
    await expect(page.locator("#pdf-confirm")).to_be_in_viewport(ratio=1)
    await shot(page,"pdf-scan")
    await choice("paddle_ocr").check()
    await expect(page.locator("#pdf-spread")).to_be_hidden()
    await expect(page.locator("#import-mode-note")).to_contain_text("上传")
    await expect(page.locator("#pdf-confirm")).to_be_disabled()
    await page.locator("#configure-ocr").click()
    await expect(page.locator("#set-paddle-token")).to_be_focused()
    await page.keyboard.press("Escape")
    await expect(dialog).to_be_visible()
    await expect(choice("paddle_ocr")).to_be_checked()
    await expect(page.locator("#pdf-file-name")).to_have_text(sample["name"])
    await page.locator("#configure-ocr").click()
    await page.locator("#set-paddle-token").fill("fixture")
    await page.locator("#btn-save-settings").click()
    await expect(dialog).to_be_visible()
    await expect(page.locator("#pdf-confirm")).to_be_enabled()
    page.once("dialog",lambda dlg:dlg.dismiss())
    await page.locator("#pdf-confirm").click()
    await expect(dialog).to_be_visible()
    await page.keyboard.press("Escape")
    await expect(dialog).to_be_hidden()
    assert not uploads
    # A second selection, including the very same file, starts fresh.
    await page.locator("#file-input").set_input_files(sample)
    await expect(choice("pdf_local")).to_be_checked()
    await expect(split).not_to_be_checked()
    await page.locator("#pdf-cancel").click()
    await expect(dialog).to_be_hidden()
    assert not uploads
    await page.set_viewport_size({"width":1226, "height":763})
    # Use a browser DataTransfer so that the File only exists during drop.
    async def drop(*names):
        await page.evaluate("""names => {
            const dataTransfer=new DataTransfer();
            for(const name of names) dataTransfer.items.add(new File(['%PDF-test'],name));
            for(const type of ['dragenter','dragover','drop']) window.dispatchEvent(
                new DragEvent(type,{dataTransfer,bubbles:true,cancelable:true}));
        }""",names)
    await drop("a.pdf","b.epub")
    await expect(page.locator("#import-error")).to_contain_text("一本书")
    await drop("wrong.txt")
    await expect(page.locator("#import-error")).to_contain_text("PDF 或 EPUB")
    await drop("长书名"*24+".pdf")
    await expect(dialog).to_be_visible()
    assert await dialog.evaluate("d=>d.scrollWidth<=d.clientWidth+1")
    await drop("other.pdf")
    await expect(page.locator("#pdf-file-name")).to_have_text("长书名"*24+".pdf")
    await page.locator("#pdf-close").click()
    assert not uploads
    await drop("scanned.pdf")
    await choice("scan_local").check()
    await page.locator("#pdf-spread").click()
    await page.locator("#pdf-confirm").click()
    await expect(page.locator("#import-error")).to_have_text("模拟导入失败")
    assert len(uploads)==1 and b"scanned.pdf" in uploads[0] and b"scan_local" in uploads[0]
    assert b'name="spreadSplit"\r\n\r\ntrue' in uploads[0]
    await drop("later.EPUB")
    await expect(page.locator("#dropzone")).to_be_enabled()
    await expect(dialog).to_be_hidden()
    assert len(uploads)==2 and b"later.EPUB" in uploads[1]
    assert b"spreadSplit" not in uploads[1] and b"extractMode" not in uploads[1]
    await page.unroute("**/api/books/upload",intercept)
    print("PASS file picker, drag and drop, per-PDF options, cloud decline, cancel, invalid files, EPUB bypass",flush=True)


async def check_unopened_shelf(page):
    # A migrated library may contain both missing artwork and no reading
    # history. The shelf should immediately show the available titles.
    async def fixture(route):
        response = await route.fetch()
        data = await response.json()
        data["settings"]["homeOnLaunch"] = True
        data["books"] = [dict(id="bk_missing",titleOrig="风景与城市",author="李一",
            sourceFormat="epub",parseStatus="ready",hasCover=True,chapters=[{"number":1}])]
        await route.fulfill(response=response,json=data)
    await page.route("**/api/bootstrap*",fixture,times=1)
    await page.route("**/api/books/cover?*",lambda route:route.fulfill(status=404),times=1)
    await page.reload(wait_until="networkidle")
    await expect(page.locator("#collection")).to_be_visible()
    await expect(page.locator("#library-empty")).to_be_hidden()
    await expect(page.locator("#reading-feature")).to_be_hidden()
    await expect(page.locator("#recent-section")).to_be_hidden()
    await expect(page.locator(".shelf-cover img")).to_have_count(0)
    await expect(page.locator(".cover-name")).to_be_visible()
    await expect(page.locator(".cover-name")).to_have_text("风景与城市")
    await expect(page.locator(".cover-by")).to_have_text("李一")
    print("PASS unopened shelf and text fallback for missing cover",flush=True)


async def check_home(page, base):
    await expect(page.locator("#dropzone")).to_be_visible()
    await expect(page).to_have_title("幕间")
    await expect(page.locator(".brand-name")).to_have_text("幕间")
    await page.locator(".brand-icon").evaluate("img => img.decode()")
    assert await page.locator(".brand-icon").get_attribute("src") == "/icons/mujian.svg"
    await expect(page.locator("link[rel=icon]")).to_have_attribute("href", "./icons/mujian.svg")
    await expect(page.locator("#library-empty")).to_be_visible()
    await page.keyboard.press("Control+f")
    await expect(page.locator("#library-query")).to_be_focused()
    await page.locator("#library-query").fill("Jane Austen")
    await expect(page.locator("#library-query")).to_have_attribute("placeholder","搜索书名或作者")
    await expect(page.locator("#zlibrary-submit,#zlibrary-login,#zlibrary-search,#catalog-transfer")).to_have_count(0)
    assert "Z-Library" not in await page.locator("#view-import").inner_text()
    await page.locator("#library-query").press("Control+Enter")
    await page.locator("#library-query").fill("")
    await expect(page.locator("#zlibrary-search")).to_have_count(0)
    await expect(page.locator("#library-empty")).to_be_visible()
    await expect(page.locator("html")).to_have_attribute("data-eink","false")
    for selector in ("#continue-book", "#collection", "#pdf-import-dialog", "#extract-mode-seg", "#pdf-spread"):
        await expect(page.locator(selector)).to_be_hidden()
    for width, height in ((1440, 930), (1226, 763), (886, 563)):
        await page.set_viewport_size({"width":width, "height":height})
        await shot(page, "home-" + str(width))
        assert await page.locator("#view-import").evaluate("el => el.scrollWidth <= el.clientWidth + 1")
    await check_palette(page)
    await page.locator("#btn-theme-toggle").click()
    await page.set_viewport_size({"width":1226, "height":763})
    await expect(page.locator("html")).to_have_attribute("data-theme", "light")
    await shot(page, "home-light")
    await check_palette(page)
    await toggle_ink(page,True)
    await page.reload(wait_until="networkidle")
    await expect(page.locator("#btn-eink")).to_have_attribute("aria-pressed","true")
    await check_pdf_picker(page)
    await page.reload(wait_until="networkidle")
    await expect(page.locator("#btn-eink")).to_have_attribute("aria-pressed","true")
    await toggle_ink(page,False)

    await page.locator("#btn-theme-toggle").click()
    await expect(page.locator('html')).to_have_attribute("data-theme","dark")
    await check_unopened_shelf(page)
    # A missing CLI must not open another program or silently send anything.
    # Never access the user's clipboard or launch an outside program.
    launches, automatic = [], []
    async def no_cli(route):
        response = await route.fetch()
        data = await response.json()
        for cli in data["clis"]:
            cli["installed"] = False
        assert "companions" not in data
        await route.fulfill(response=response,json=data)
    async def launch(route):
        launches.append(route.request.post_data_json)
        await route.fulfill(json={"ok":True})
    async def unexpected(route):
        automatic.append(route.request.url)
        await route.abort()
    await page.route("**/api/bootstrap*",no_cli)
    await page.route("**/api/agents/open",launch)
    await page.route("**/api/plugins/ai-assistant/ask",unexpected)
    await page.route("**/api/settings/test",unexpected)
    await page.add_init_script("""Object.defineProperty(navigator, 'clipboard',
        {value:{writeText:async t=>{window.copied=t;}}})""")
    await page.reload(wait_until="networkidle")
    await page.locator("#home-ai-settings").click()
    await expect(page.locator("#cli-connection-title")).to_contain_text("未找到程序")
    await shot(page,"missing-cli")
    await page.locator("[data-emode=api]").click()
    await page.locator("#settings-drawer .drawer-close").click()
    await page.locator("#home-ai-settings").click()
    await expect(page.locator("[data-emode=cli]")).to_have_class("seg-btn is-active")
    await page.locator("#cli-use-api").click()
    await expect(page.locator("#btn-test-api")).to_have_text("测试翻译")
    await expect(page.locator("[data-emode=manual],#handoff,#btn-web-question")).to_have_count(0)
    assert await page.locator("#engine-mode-seg").evaluate("el => (new Set([...el.children].map(c=>c.offsetTop))).size===1")
    await page.locator("#settings-drawer .drawer-close").click()
    await page.locator("#btn-plugin-ai").click()
    await expect(page.locator("#ai-manual,#ai-direct")).to_have_count(0)
    await expect(page.locator("#ai-state")).to_have_text("未连接")
    await expect(page.locator("#ai-footnote")).to_contain_text("未找到所选 CLI")
    await page.locator("#ai-chat-input").fill("怎样整理读书笔记？")
    await expect(page.locator("#btn-ai-send")).to_have_text("去设置")
    await page.locator("#btn-ai-send").click()
    await expect(page.locator("#cli-connection-title")).to_be_visible()
    await page.locator("#settings-drawer .drawer-close").click()
    await expect(page.locator("#ai-chat-input")).to_have_value("怎样整理读书笔记？")
    assert not launches and not automatic and not await page.evaluate("window.copied")
    print("PASS missing CLI goes to settings and keeps unsent text, no handoff",flush=True)


async def check_collection(page):
    locate = page.locator
    cards = locate("#shelf-books .shelf-card")
    query = locate("#library-query")
    await locate('[data-filter="reading"]').click()
    await expect(cards).to_have_count(3)
    await expect(locate("#continue-book")).to_be_hidden()
    await locate('[data-filter="unread"]').click()
    await expect(cards).to_have_count(2)
    await locate('[data-filter="finished"]').click()
    await expect(locate("#collection-empty")).to_be_visible()
    await locate("#collection-empty button").click()
    await expect(cards).to_have_count(5)
    await locate('[data-filter="marked"]').click()
    await expect(cards).to_have_count(1)
    await expect(cards.first).to_have_attribute("data-shelf-id","bk_desk0")
    await locate('[data-filter="all"]').click()
    await page.keyboard.press("Control+f")
    await expect(query).to_be_focused()
    await query.fill("周延")
    await expect(cards).to_have_count(1)
    await expect(cards.first).to_have_attribute("data-shelf-id","bk_desk4")
    await query.fill("河流")
    await expect(cards).to_have_count(1)
    await expect(cards.first).to_have_attribute("data-shelf-id","bk_desk1")
    await query.fill("不存在的书")
    await expect(locate("#collection-empty")).to_contain_text("没有找到")
    await query.fill("")
    await locate("#shelf-sort").select_option("read")
    await expect(cards.first).to_have_attribute("data-shelf-id","bk_desk0")
    await locate('button[data-view="list"]').click()
    await expect(locate("#shelf-books")).to_have_attribute("data-view","list")
    async def check_options(view, order):
        await expect(locate("#shelf-sort")).to_be_enabled()
        saved = await page.evaluate("""fetch('/api/settings').then(r=>r.json())
            .then(s=>[s.shelfView,s.shelfSort])""")
        assert saved == [view, order], saved
    await check_options("list", "read")
    await shot(page,"library-list")
    await locate("#btn-toggle-dock").click()
    await expect(locate("#dock-island")).to_have_class("dock-island is-collapsed")
    await locate('[data-filter="unread"]').click()
    await expect(cards).to_have_count(2)
    await locate("#btn-toggle-dock").click()
    await locate('[data-filter="all"]').click()
    await locate('button[data-view="covers"]').click()
    await locate("#shelf-sort").select_option("added")
    await check_options("covers", "added")
    print("PASS resume, search, categories, persisted shelf order and view, compact navigation",flush=True)


async def check_companion(page, base):
    def locator(selector):
        return page.locator(selector)
    main = locator('[data-book-id="bk_desk0"]')
    other = locator('[data-book-id="bk_desk1"]')
    await expect(main).to_have_class("book-item is-active")
    await locator("#btn-next-chapter").click()
    await expect(locator(".sheet-chapter-title")).to_contain_text("故乡的花园")
    await locator("#btn-bookmark").click()
    await locator("#btn-brand-import").click()
    await expect(locator(".recent-link")).to_have_count(3)
    await expect(locator("#toast.is-visible")).to_have_count(0,timeout=7000)
    await shot(page,"with-books")
    await expect(locator("#shelf-books .shelf-card")).to_have_count(5)
    await expect(locator("#continue-title")).to_have_text("山海间的来信")
    await expect(locator("#extract-mode-seg")).to_be_hidden()
    await expect(locator("#continue-meta")).to_contain_text("故乡的花园")
    await expect(locator("#continue-percent")).to_contain_text("%")
    await page.set_viewport_size({"width":1226,"height":763})
    await shot(page,"with-books-1226")
    await check_palette(page)
    await toggle_ink(page,True)
    await shot(page,"library-ink-dark")
    async def toggle_theme(target):
        async with page.expect_response("**/api/settings") as event:
            await locator("#btn-theme-toggle").click()
        assert (await event.value).ok
        await expect(locator("html")).to_have_attribute("data-theme", target)
    await toggle_theme("light")
    await page.mouse.move(0,0)
    await expect(locator("html")).to_have_attribute("data-eink","true")
    await check_palette(page)
    await shot(page,"library-ink")
    await toggle_ink(page,False)
    await shot(page,"library-light")
    await locator("#file-input").set_input_files({"name":"城市影像笔记.pdf",
        "mimeType":"application/pdf","buffer":b"%PDF-1.7"*146912})
    await expect(locator("#pdf-import-dialog")).to_be_visible()
    await shot(page,"shelf-pdf")
    await locator("#pdf-cancel").click()
    await expect(locator("#shelf-filters button").first).to_have_attribute("aria-pressed","true")
    assert await locator(".shelf-cover").evaluate_all(r"""els=>els.every(el=>{
        const [r,g,b] = getComputedStyle(el).backgroundColor.match(/\d+/g);
        return r!==g || g!==b;
    })""")
    await check_palette(page)
    await page.set_viewport_size({"width":886,"height":563})
    await shot(page,"library-narrow")
    assert await locator("#view-import").evaluate("el=>el.scrollWidth<=el.clientWidth+1")
    await expect(locator("#shelf-books .shelf-card").first).to_be_in_viewport(ratio=.95)
    await expect(locator("#btn-eink")).to_be_in_viewport(ratio=.98)
    await expect(locator("#btn-theme-toggle")).to_be_in_viewport(ratio=.98)
    await locator("#btn-plugin-ai").click()
    await expect(locator("#ai-side-panel")).to_be_visible()
    assert await locator("#view-import").evaluate("el=>el.scrollWidth<=el.clientWidth+1")
    await locator("#btn-ai-close").click()
    await page.set_viewport_size({"width":1440,"height":930})
    await shot(page,"library-wide")
    await check_collection(page)
    await locator("#continue-book").click()
    await expect(main).to_have_class("book-item is-active")
    await expect(locator(".sheet-chapter-title")).to_contain_text("故乡的花园")
    await expect(locator("#btn-bookmark")).to_have_attribute("aria-pressed","true")
    await locator("#btn-prev-chapter").click()
    await expect(locator(".sheet-chapter-title")).to_contain_text("沿海的路")
    await locator("#shelf-query").fill("河流")
    await expect(locator(".book-item:visible")).to_have_count(1)
    await locator("#shelf-query").press("Enter")
    await expect(other).to_have_class("book-item is-active")
    await locator("#shelf-query").fill("")
    async with page.expect_file_chooser() as picker:
        await locator("#btn-new-book").click()
    await (await picker.value).set_files({"name":"cancel.pdf","mimeType":"application/pdf","buffer":b"%PDF"})
    await expect(locator("#pdf-import-dialog")).to_be_visible()
    await page.keyboard.press("Escape")
    await expect(other).to_have_class("book-item is-active")
    await expect(locator("#book-list .book-item")).to_have_count(5)
    await locator("#shelf-home").click()
    await expect(locator("#continue-title")).to_have_text("看不见的河流")
    await locator('[data-resume="bk_desk0"]').click()
    await expect(main).to_have_class("book-item is-active")
    await expect(locator(".sheet-chapter-title")).to_contain_text("沿海的路")
    await shot(page,"reader-light")
    await locator("#btn-reader-style").click()
    await expect(locator("#reader-tones, #btn-paper-tone")).to_have_count(0)
    await toggle_ink(page,True,'label[for="reader-eink"]')
    await shot(page,"reader-ink")
    await toggle_ink(page,False,'label[for="reader-eink"]')
    await expect(locator("#blocks-scroll")).to_have_css("background-color", "rgb(253, 252, 249)")
    await locator("#btn-style-close").click()
    await toggle_theme("dark")
    await expect(locator("#blocks-scroll")).to_have_css("background-color", "rgb(32, 35, 43)")
    await shot(page,"reader-dark")
    await check_palette(page)
    # The real settings test in this test case only talks to httptest.Server.
    await locator("#btn-open-general-settings").click()
    await locator("[data-stab=engine]").click()
    await locator("#btn-test-api").click()
    await expect(locator("#test-api-result")).to_contain_text("这本书很有趣。")
    await locator("[data-emode=cli]").click()
    await shot(page,"cli-settings")
    await locator("#settings-drawer .drawer-close").click()
    await locator("#btn-plugin-ai").click()
    await expect(locator("#btn-ai-send")).to_have_text("发送")
    await expect(locator("#ai-direct,#ai-manual,#handoff")).to_have_count(0)
    await expect(locator("#ai-with-chapter")).to_be_visible()
    entry=locator("#ai-chat-input")
    request=locator("#btn-ai-send")
    log=locator("#ai-chat-list")
    async def ask(text):
        await entry.fill(text)
        await request.click()
    await ask("说明一下这个比喻")
    await expect(log).to_contain_text("第一次回答")
    await expect(entry).to_have_value("")
    await ask("追问")
    await expect(log).to_contain_text("记住了前文")
    await locator("#ai-with-history").uncheck()
    await locator("[data-ai-prompt]").first.click()
    await expect(locator("#ai-with-chapter")).to_be_checked()
    await request.click()
    await expect(log).to_contain_text("收到了章节")
    await expect(locator("#ai-with-chapter")).not_to_be_checked()
    await shot(page,"direct")
    await check_palette(page)
    await expect(locator("#ai-state")).to_contain_text("已收过回复")
    for width,height in ((1226,763),(1090,635),(886,563)):
        await page.set_viewport_size({"width":width,"height":height})
        await shot(page,"direct-"+str(width))
        assert await locator("#ai-side-panel").evaluate("el=>el.scrollWidth<=el.clientWidth+1 && el.scrollHeight<=el.clientHeight+1")
        await page.wait_for_function("""() => {
            const el=document.getElementById('ai-chat-list');
            return el.scrollHeight-el.scrollTop-el.clientHeight<=2;
        }""",timeout=3000)
        assert await locator("#btn-ai-send").is_visible()
        paper=await locator("#paper-sheet").bounding_box()
        companion=await locator("#ai-side-panel").bounding_box()
        assert paper["x"]+paper["width"]<=companion["x"]+1, (paper,companion)
        assert await locator("#btn-ai-close").is_visible()
    # A reader who scrolled up should not be pulled back down by a resize.
    await log.evaluate("el=>{el.scrollTop=0}")
    await page.wait_for_function("() => document.getElementById('ai-chat-list').scrollTop===0")
    await page.set_viewport_size({"width":900,"height":570})
    await page.evaluate("() => new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r)))")
    assert await log.evaluate("el=>el.scrollTop<3 && el.scrollHeight>el.clientHeight")
    await page.set_viewport_size({"width":1440,"height":930})
    await ask("截断测试")
    await expect(locator("#ai-notice")).to_be_visible()
    await expect(entry).to_have_value("截断测试")
    await expect(locator(".ai-msg")).to_have_count(6)
    await ask("暂停测试")
    await expect(log).to_contain_text("临时回答")
    await locator("#btn-ai-stop").click()
    await expect(entry).to_have_value("暂停测试")
    await expect(locator(".ai-msg")).to_have_count(6)
    await ask("暂停测试，换书")
    await expect(log).to_contain_text("临时回答")
    await other.click()
    await expect(locator("#ai-scope")).to_contain_text("河流")
    await expect(entry).to_have_value("")
    await expect(locator(".ai-msg")).to_have_count(0)
    await main.click()
    await expect(locator(".ai-msg")).to_have_count(6)
    await expect(entry).to_have_value("暂停测试，换书")
    await locator("#blk-c1-b1 .block-orig").evaluate("""node => {
        const range=document.createRange();
        range.setStart(node.firstChild,0); range.setEnd(node.firstChild,4);
        const sel=getSelection();sel.removeAllRanges();sel.addRange(range);
        node.dispatchEvent(new MouseEvent('mouseup',{bubbles:true}));
    }""")
    await locator("#btn-sel-ask-ai").click()
    await expect(locator("#ai-quote-text")).to_have_text("那天清晨")
    await locator("#ai-quick-quote button").nth(1).click()
    await expect(locator("#ai-with-chapter")).not_to_be_checked()
    async with page.expect_request("**/api/plugins/ai-assistant/ask") as sent:
        await request.click()
    payload=(await sent.value).post_data_json
    assert payload["quote"]=="那天清晨" and not payload["includeChapter"] and not payload["includeHistory"]
    await expect(locator(".ai-msg")).to_have_count(8)
    await expect(locator(".ai-msg").last).to_contain_text("收到了章节")
    await locator("#btn-brand-import").click()
    await expect(locator("#ai-scope")).to_contain_text("未关联书籍")
    await expect(locator(".ai-msg")).to_have_count(0)
    await locator("#btn-ai-close").click()
    await locator('[data-shelf-id="bk_desk0"]').click()
    await locator("#btn-reader-workspace").click()
    for width in (886,1226,1440,886):
        await page.set_viewport_size({"width":width,"height":563})
        await locator("#dock-island").evaluate("el=>Promise.allSettled(el.getAnimations().map(a=>a.finished))")
        for button in ('#btn-eink','#btn-theme-toggle','#btn-open-settings','#btn-open-general-settings'):
            await expect(locator(button)).to_be_in_viewport(ratio=.98)
        assert await locator('.dock-footer').evaluate("el=>el.scrollWidth<=el.clientWidth+1")
    await page.set_viewport_size({"width":1440,"height":930})
    row=locator("#blk-c1-b1")
    await row.hover()
    await expect(row.locator("[data-retrans-block]")).to_have_text("译此段")
    await expect(row.locator("[data-manual-translate]")).to_have_count(0)
    await row.locator("[data-edit-block]").click()
    await row.locator(".block-editor").fill("只是草稿")
    await expect(row.locator(".block-editor")).to_have_value("只是草稿")
    chapter=await (await page.request.get(base+"/api/chapters/get?bookId=bk_desk0&num=1")).json()
    assert "只是草稿" not in str(chapter)
    for target in ("#shelf-home",'[data-chap-num="2"]','[data-book-id="bk_desk1"]'):
        await locator(target).click()
        await expect(locator("#toast")).to_contain_text("请先保存译文")
        await expect(row.locator(".block-editor")).to_have_value("只是草稿")
        await expect(main).to_have_class("book-item is-active")
    await page.keyboard.press("Alt+Home")
    await expect(row.locator(".block-editor")).to_be_focused()
    await row.locator(".block-editor").fill("人工确认后的译文")
    await row.locator(".block-editor").press("Control+Enter")
    await expect(row.locator(".block-zh")).to_have_text("人工确认后的译文")
    await locator("#btn-open-general-settings").click()
    await locator("label[for=set-home-launch]").click()
    await locator("#btn-save-settings").click()
    await expect(locator("#settings-drawer")).to_be_hidden()
    await page.reload(wait_until="networkidle")
    await expect(locator("#view-import")).to_be_visible()
    await locator("#shelf-sort").select_option("title")
    await locator('button[data-view="list"]').click()
    await expect(locator("#shelf-sort")).to_be_enabled()
    await page.reload(wait_until="networkidle")
    await expect(locator("#shelf-sort")).to_have_value("title")
    await expect(locator("#shelf-books")).to_have_attribute("data-view","list")
    await locator('[data-shelf-id="bk_desk0"]').click()
    await expect(locator("#shelf-home")).to_be_visible()
    await page.keyboard.press("Alt+Home")
    await expect(locator("#view-import")).to_be_visible()
    print("PASS resume, search, scoped context, direct selection, interrupted stream, cancel and draft protection",flush=True)

    # Simulate a long import while the user goes back to another book.
    # Keep this extra title entirely in the browser fixture.
    finished = asyncio.Event()
    info = await (await page.request.get(base+"/api/books/detail?id=bk_desk0")).json()
    info["book"].update(id="bk_new",titleOrig="稍后导入的书")
    async def slow_import(route):
        await asyncio.wait_for(finished.wait(), timeout=12)
        await route.fulfill(json={"book":info["book"]})
    await page.route("**/api/books/upload",slow_import)
    await locator('[data-shelf-id="bk_desk0"]').click()
    await expect(main).to_have_class("book-item is-active")
    async with page.expect_request("**/api/books/upload"):
        await locator("#file-input").set_input_files({"name":"later.epub","mimeType":"application/epub+zip","buffer":b"mock"})
    await expect(locator("#upload-progress-box")).to_be_visible()
    await expect(locator("#continue-book")).to_be_visible()
    await locator('[data-shelf-id="bk_desk1"]').click()
    await expect(other).to_have_class("book-item is-active")
    finished.set()
    await expect(locator('[data-book-id="bk_new"]')).to_be_visible()
    await expect(other).to_have_class("book-item is-active")
    print("PASS background import adds book without changing current reader",flush=True)

    # The selected title, the other fixture and the home thread must remain
    # separate during both cancel and confirm. All live only in t.TempDir().
    chat_url = base + "/api/plugins/ai-assistant/"
    async def messages(book_id):
        resp = await page.request.get(chat_url+"history?bookId="+book_id)
        assert resp.ok
        return (await resp.json())["messages"]
    for book_id in ("", "bk_desk1"):
        response = await page.request.post(chat_url+"ask",data={
            "bookId":book_id,"question":"隔离测试",
        })
        assert response.ok, await response.text()
    existing = await messages("bk_desk0")
    assert len(existing) >= 2
    prompts = []
    async def dismiss_removal(dialog):
        prompts.append(dialog.message)
        await dialog.dismiss()
    page.once("dialog",dismiss_removal)
    await locator("#btn-delete-book").click()
    assert prompts and "本书伴读记录" in prompts[0]
    assert len(await messages("bk_desk1")) == 2
    page.once("dialog",lambda dlg:dlg.accept())
    async with page.expect_response("**/api/books/delete") as event:
        await locator("#btn-delete-book").click()
    result = await event.value
    assert result.ok and not (await result.json()).get("warning")
    await expect(other).to_have_count(0)
    assert not await messages("bk_desk1")
    assert await messages("bk_desk0") == existing
    assert len(await messages("")) == 2
    print("PASS confirmed book removal only clears the matching local conversation",flush=True)
