"""End-to-end HTTP translation on a fresh, isolated shelf."""
from urllib.parse import urlparse

from playwright.async_api import expect
from studio_integration import shot


async def check_translation(page, base, endpoint, check_exports):
    assert urlparse(endpoint).hostname == '127.0.0.1'
    loc = page.locator
    await page.set_viewport_size({"width":1270,"height":875})
    async def fresh(route):
        response = await route.fetch()
        data = await response.json()
        data['clis'] = [row for row in data['clis'] if row['key'] == 'custom']
        assert "companions" not in data
        await route.fulfill(response=response, json=data)
    await page.route("**/api/bootstrap*",fresh)
    await page.reload(wait_until="networkidle")
    await loc("#shelf-home").click()
    await loc("#home-ai-settings").click()
    await expect(loc('[data-emode="api"]')).to_have_attribute("aria-pressed","true")
    await expect(loc("#set-provider")).to_have_value('deepseek')
    await expect(loc("#set-target-lang")).to_be_visible()
    await expect(loc("#set-api-id")).to_be_hidden()
    await expect(loc("#set-model")).to_be_visible()
    await expect(loc("#set-api-source")).to_be_hidden()
    await expect(loc("#btn-test-api")).to_have_text("测试翻译")
    await expect(loc('#engine-mode-seg button')).to_have_count(2)
    await page.mouse.move(0,0)
    await shot(page,"translate-api")
    await loc("#set-api-key").fill("fake-draft")
    await loc('[data-preset="deepl"]').click()
    await expect(loc("#set-api-key")).to_have_value("")
    await expect(loc("#set-model")).to_be_hidden()
    await expect(loc("#set-api-source")).to_have_value("auto")
    await expect(loc("#set-style")).to_be_hidden()
    await loc("#set-provider").select_option("baidu")
    await expect(loc("#set-api-id")).to_be_visible()
    await loc("#btn-test-api").click()
    await expect(loc("#test-api-result")).to_contain_text("APP ID")
    await loc("#set-provider").select_option("microsoft")
    await expect(loc("#set-api-region")).to_be_visible()
    await expect(loc("#test-api-result")).to_be_empty()
    await loc('[data-preset="deepseek"]').click()
    await expect(loc("#set-api-key")).to_have_value("fake-draft")
    await loc("#api-address-toggle").click()
    await loc("#set-base-url").fill(endpoint)
    await expect(loc("#set-api-key")).to_have_value("")
    await loc("#settings-drawer .drawer-close").click()
    await loc('[data-shelf-id="bk_translator"]').click()
    await expect(loc('[data-workspace-mode="read"]')).to_have_attribute('aria-pressed','true')
    await expect(loc('#reader-mode-seg button')).to_have_text(['英文','中文','对照'])
    await expect(loc('#btn-paper-tone, #reader-tones')).to_have_count(0)
    await loc('[data-rmode="zh_focus"]').click()
    await expect(loc('.reading-note')).to_contain_text('暂时显示原文')
    await expect(loc('#blk-c1-b1 .block-orig')).to_contain_text("first ferry")
    await expect(loc('#btn-translate-chapter')).to_be_hidden()
    await loc('[data-rmode="orig_only"]').click()
    await loc("#btn-reader-workspace").click()
    await loc("#btn-translate-chapter").click()
    await expect(loc("#set-provider")).to_have_value("deepseek")
    await expect(loc("#set-base-url")).to_have_value("https://api.deepseek.com/v1")
    await loc("#set-provider").select_option("immersive")
    await loc("#set-base-url").fill(endpoint+"/translate")
    await loc("#set-api-key").fill("ephemeral-test")
    await loc("#btn-test-api").click()
    await expect(loc("#test-api-result")).to_contain_text("这本书很有趣。")
    await page.mouse.move(0,0)
    await shot(page,"translate-sample")
    async with page.expect_response("**/api/settings") as pending:
        await loc("#btn-save-settings").click()
    saved = await (await pending.value).json()
    assert saved["connection"]["translationReady"] and not saved["connection"]["configured"]
    assert "ephemeral-test" not in str(saved) and "protectedKey" not in str(saved)
    await expect(loc("#settings-drawer")).to_be_hidden()
    await page.reload(wait_until="networkidle")
    if not await loc('#btn-reader-workspace').is_visible():
        await loc('[data-shelf-id="bk_translator"]').click()
    if await loc('#btn-translate-chapter').is_visible():
        await loc('#btn-workspace-read').click()
    await loc('#paper-sheet').evaluate("""sheet=>{
        const w=document.createTreeWalker(sheet,NodeFilter.SHOW_TEXT);
        const target='the first ferry';
        while(w.nextNode()){
            const n=w.currentNode, idx=n.textContent.indexOf(target);
            if(idx<0)continue;
            const range=document.createRange();
            range.setStart(n,idx);range.setEnd(n,idx+target.length);
            window.getSelection().removeAllRanges();window.getSelection().addRange(range);
            sheet.dispatchEvent(new MouseEvent('mouseup',{bubbles:true}));
            return;
        }
        throw new Error("missing source string")
    }""")
    async with page.expect_request("**/api/translate/selection") as sent:
        await loc("#btn-sel-translate").click()
    assert (await sent.value).post_data_json == {"text":"the first ferry"}
    await expect(loc("#quick-text")).to_have_text("第一班渡轮")
    await expect(loc("#quick-translation")).to_be_in_viewport(ratio=.99)
    await page.mouse.move(0,0)
    await shot(page,"translate-selection")
    await page.keyboard.press("Escape")
    await expect(loc("#quick-translation")).to_be_hidden()
    unchanged=(await (await page.request.get(base+"/api/books/detail?id=bk_translator")).json())["book"]
    assert unchanged["translatedCount"]==0
    await loc('#btn-reader-workspace').click()
    await loc('#btn-open-settings').click()
    await expect(loc('#set-provider')).to_have_value('immersive')
    await expect(loc('#set-api-key')).to_have_value('')
    await expect(loc('#api-key-clear')).to_be_visible()
    await page.set_viewport_size({"width":886,"height":563})
    for key in ("qwen-mt","tencent","claude","deepl","immersive"):
        await loc('#set-provider').select_option(key)
        assert await loc('#settings-drawer .drawer-body').evaluate("el=>el.scrollWidth<=el.clientWidth+1")
        await expect(loc('#btn-save-settings')).to_be_in_viewport()
    await expect(loc('#api-key-clear')).to_be_visible()
    await loc('#btn-save-settings').click()
    await expect(loc("#settings-drawer")).to_be_hidden()
    await page.set_viewport_size({"width":1390,"height":890})
    row=loc("#blk-c1-b1")
    await expect(loc('[data-rmode="bilingual"]')).to_have_attribute("aria-pressed", "true")
    await expect(loc("#btn-reader-style")).to_be_visible()
    await row.hover()
    await expect(row.locator('[data-retrans-block]')).to_contain_text('译此段')
    await row.locator('[data-retrans-block]').click()
    await expect(row.locator('.block-zh')).to_contain_text("清晨，第一班渡轮")
    await expect(loc("#translation-recovery")).to_be_visible()
    await expect(loc("#translation-recovery-text")).to_contain_text("1 段")
    await expect(loc("#blk-c1-b2 .block-error")).to_have_text("翻译超时，待补译")
    await expect(loc("#blk-c1-b2 .block-error")).not_to_contain_text("context deadline")
    await page.mouse.move(0,0)
    await shot(page,"translation-recovery")
    sent_after_switch=[]
    page.on("request", lambda req: sent_after_switch.append(req.url) if req.method=="POST" and "/api/translate/" in req.url else None)
    await loc("#btn-workspace-read").click()
    await expect(loc("#translation-recovery")).to_be_hidden()
    await loc('[data-rmode="zh_focus"]').click()
    await expect(row.locator('.block-orig')).to_have_count(0)
    await expect(row.locator('.block-zh')).to_contain_text('第一班渡轮')
    await expect(loc('#blk-c1-b2 .block-orig')).to_be_visible()
    await expect(loc('#paper-sheet .block-actions,#paper-sheet .block-error,#paper-sheet .block-placeholder')).to_have_count(0)
    await expect(loc('.reading-note')).to_contain_text('2 段')
    await loc('#btn-reader-workspace').click()
    await expect(loc('#translation-recovery')).to_be_visible()
    await expect(loc('[data-rmode="bilingual"]')).to_have_attribute('aria-pressed','true')
    assert not sent_after_switch, sent_after_switch
    async with page.expect_request("**/api/translate/start") as retry:
        await loc("#btn-retry-failed").click()
    assert (await retry.value).post_data_json.get("failedOnly") is True
    await expect(loc("#blk-c1-b2 .block-zh")).to_contain_text("她把地图折好")
    await expect(loc("#translation-recovery")).to_be_hidden()
    await expect(loc("#blk-c1-b3 .block-placeholder")).to_be_visible()
    await loc("#btn-translate-chapter").click()
    await expect(loc("#blk-c1-b3 .block-zh")).to_contain_text("灯塔已成了一个小白点")
    await expect(loc("#btn-translate-book")).to_contain_text("继续翻译")
    await loc("#btn-translate-book").click()
    await expect(loc("#btn-translate-book")).to_contain_text("全书重新校译")
    await expect(loc("#toast.is-visible")).to_have_count(0,timeout=8500)
    await page.mouse.move(0,0)
    await shot(page,"translate-reader")
    sent_after_switch.clear()
    await check_reading_views(page)
    assert not sent_after_switch, sent_after_switch
    await loc('[data-chap-num="2"]').click()
    await expect(loc("#blk-c2-b1 .block-zh")).to_contain_text("小岛从薄雾中显现出来")
    book = (await (await page.request.get(base+"/api/books/detail?id=bk_translator")).json())["book"]
    assert book["translatedCount"] == 4 and book["titleZh"]=="海湾彼岸的光"
    await check_exports(page,base,book,"灯塔已成了一个小白点")
    print("PASS fresh shelf, API picker, key isolation, sample, reload, block/chapter/book and exports",flush=True)

async def check_reading_views(page):
    loc=page.locator
    row=loc('#blk-c1-b1')
    await loc('#btn-reader-style').click()
    await loc('#reader-fonts [data-font="sans"]').click()
    await loc('#read-size').fill('21')
    await loc('#read-leading').fill('1.8')
    for side in ['.block-orig','.block-zh']:
        await expect(row.locator(side)).to_have_css('font-size','21px')
        assert "Segoe UI" in await row.locator(side).evaluate("el=>getComputedStyle(el).fontFamily")
        assert abs(37.8 - await row.locator(side).evaluate("el=>parseFloat(getComputedStyle(el).lineHeight)")) < .05
    await page.mouse.move(0,0)
    await shot(page,"translate-style")
    await page.keyboard.press("Escape")
    await expect(loc("#reader-style")).to_be_hidden()
    await row.hover()
    await row.locator('[data-edit-block]').click()
    await expect(row.locator('.block-editor')).to_have_css('font-size','21px')
    await loc('#btn-workspace-read').click()
    await expect(row.locator('.block-editor')).to_be_visible()
    await row.locator('[data-cancel-edit]').click()
    await expect(loc('#toast.is-visible')).to_have_count(0,timeout=8500)
    await loc('#btn-workspace-read').click()
    await expect(loc('[data-rmode="zh_focus"]')).to_have_attribute('aria-pressed','true')
    await expect(loc('.reading-note, .block-actions, .read-row .block-orig')).to_have_count(0)
    await expect(row.locator('.block-zh')).to_have_css('font-size','21px')
    await loc('#btn-find').click()
    await loc('#reader-query').fill('渡轮')
    await loc('#reader-hits .reader-entry').first.click()
    await expect(row.locator('.block-zh mark')).to_have_text("渡轮")
    await loc('#btn-find').click()
    await loc('[data-rmode="orig_only"]').click()
    await expect(row.locator('.block-zh')).to_have_count(0)
    await expect(row.locator('.block-orig')).to_contain_text('first ferry')
    await loc('#btn-reader-style').click()
    await loc('#btn-reader-reset').click()
    await loc('#btn-style-close').click()
    await loc('[data-rmode="bilingual"]').click()
    await expect(row.locator('.block-zh')).to_contain_text('第一班渡轮')
    await expect(row.locator('.block-orig')).to_contain_text('first ferry')
    await expect(loc('#btn-translate-book')).to_be_hidden()
    await page.mouse.move(0,0)
    await shot(page,'reading-parallel')
    await loc('[data-rmode="zh_focus"]').click()
    await shot(page,'reading-translated')
    await loc('#btn-theme-toggle').click()
    await expect(loc("#blocks-scroll")).to_have_css("background-color","rgb(32, 35, 43)")
    await loc('#btn-reader-workspace').click()
    await expect(loc('#paper-sheet')).to_have_css("background-color","rgb(32, 35, 43)")
    await page.set_viewport_size({"width":886,"height":563})
    for button in ('#btn-reader-workspace','#btn-workspace-read'):
        await loc(button).click()
        for selector in ('#btn-reader-style','#reader-mode-seg','#workspace-seg'):
            await expect(loc(selector)).to_be_in_viewport(ratio=.99)
        for target in ('.paper-toolbar','.book-topbar','#blocks-scroll'):
            assert await loc(target).evaluate("el=>el.scrollWidth<=el.clientWidth+1"),target
    await loc('[data-rmode="bilingual"]').click()
    assert await row.evaluate("el=>el.querySelector('.block-zh').getBoundingClientRect().top >= el.querySelector('.block-orig').getBoundingClientRect().bottom")
    await page.mouse.move(0,0)
    await shot(page,'reading-compact')
    await loc('[data-rmode="zh_focus"]').click()
    await page.set_viewport_size({"width":1390,"height":890})
    await page.reload(wait_until='networkidle')
    if not await loc('#btn-reader-workspace').is_visible():
        await loc('[data-shelf-id="bk_translator"]').click()
    await expect(loc('#btn-workspace-read')).to_have_attribute('aria-pressed','true')
    await expect(loc('[data-rmode="zh_focus"]')).to_have_attribute('aria-pressed','true')
    await expect(loc('#blocks-scroll')).to_have_css("background-color","rgb(32, 35, 43)")
    await loc('#btn-theme-toggle').click()
    await expect(loc('#blocks-scroll')).to_have_css("background-color","rgb(253, 252, 249)")
    await loc('#btn-reader-workspace').click()
    await expect(loc('[data-rmode="bilingual"]')).to_have_attribute('aria-pressed','true')
    print("PASS source / translated / parallel reading, scoped search, independent views, shared typography, theme sync, narrow layout and reload",flush=True)
