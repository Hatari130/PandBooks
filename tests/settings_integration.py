"""Settings, disk space and the zero-install reader on a private shelf."""
from playwright.async_api import expect

from studio_integration import shot


async def check_settings(page):
    loc = page.locator
    await page.set_viewport_size({"width":1140,"height":850})
    opened, forbidden = [], []
    async def fresh(route):
        response = await route.fetch()
        data = await response.json()
        for item in data["clis"]:
            item["installed"] = False
            item.pop("path", None)
        assert "companions" not in data
        await route.fulfill(response=response,json=data)

    async def launch(route):
        opened.append(route.request.post_data_json)
        await route.fulfill(json={"ok":True})

    async def block(route):
        forbidden.append(route.request.url)
        await route.abort()

    await page.route("**/api/bootstrap*",fresh)
    await page.route("**/api/agents/scan*",fresh)
    await page.route("**/api/agents/open",launch)
    await page.route("**/api/plugins/ai-assistant/ask",block)
    await page.route("**/api/settings/test",block)
    await page.add_init_script("""Object.defineProperty(navigator,'clipboard',
        {value:{writeText:async text=>{window.copied=text;}}})""")
    await page.reload(wait_until="networkidle")
    await expect(loc("#settings-drawer")).to_be_hidden()
    await expect(loc("#home-engine-name")).to_have_text("未设置")
    await loc("#btn-open-general-settings").click()
    await expect(loc("#size-sources")).to_have_text("320 KB")
    await expect(loc("#size-exports")).to_have_text("215 KB")
    await expect(loc("#cache-size")).to_have_text("3 MB")
    await expect(loc("#storage-path-text")).to_contain_text("PandBooks-Data")
    # Substitute a public example for the temporary directory only in the preview.
    await loc("#storage-path-text").evaluate(r"el=>el.textContent='E:\\我的书库\\PandBooks-Data'")
    await loc("#set-exports-dir").evaluate(r"el=>el.placeholder='E:\\我的书库\\PandBooks-Data\\exports'")
    await page.mouse.move(0,0)
    await shot(page,"settings-space")
    await loc(".storage-details summary").click()
    await expect(loc("#storage-breakdown")).to_contain_text("Z-Library")
    await expect(loc("#storage-breakdown")).to_contain_text("可清 2 MB")
    await loc("#cache-plan").click()
    await expect(loc("#cache-plan")).to_have_text("取消清理")
    await page.reload(wait_until="networkidle")
    await loc("#btn-open-general-settings").click()
    await expect(loc("#cache-plan")).to_have_text("取消清理")
    await loc("#cache-plan").click()
    await expect(loc("#cache-plan")).to_have_text("下次启动清理")
    await expect(loc("#cache-size")).to_have_text("3 MB")
    print("PASS separate profile and cache totals, queue, restart and cancel",flush=True)

    await loc("#btn-save-settings").click()
    await expect(loc("#settings-drawer")).to_be_hidden()
    assert await page.evaluate("fetch('/api/settings').then(r=>r.json()).then(s=>s.engineMode==='off'&&!('manualTarget' in s))")
    await loc("#btn-open-general-settings").click()
    await loc('[data-stab="engine"]').click()
    await expect(loc("#engine-mode-seg button")).to_have_text(["翻译 API","本机 CLI"])
    await expect(loc('[data-emode="api"]')).to_have_attribute("aria-pressed","true")
    await expect(loc("#btn-test-api")).to_have_text("测试翻译")
    await expect(loc("#cli-cards")).to_be_hidden()
    await expect(loc('#handoff,#set-manual-target,#btn-web-question,[data-emode="manual"]')).to_have_count(0)
    await loc('[data-emode="cli"]').click()
    async with page.expect_response("**/api/agents/scan?programs=1"):
        await loc("#scan-programs").click()
    await expect(loc("#scan-programs")).to_be_enabled()
    await expect(loc("#connection-title")).to_contain_text("未检测到")
    await loc("#cli-use-api").click()
    await expect(loc("#set-provider")).to_be_visible()
    await loc('[data-stab="plugins"]').click()
    await expect(loc("#plugin-count")).to_have_text("已安装 0 / 5")
    await loc("#btn-save-settings").click()
    await expect(loc("#settings-drawer")).to_be_hidden()
    await page.reload(wait_until="networkidle")
    await expect(loc("#btn-plugin-ai")).to_be_hidden()
    await expect(loc("#btn-plugin-vocab")).to_be_hidden()
    await expect(loc("#ai-chat-input")).to_have_count(0)
    await expect(loc("#dock-plugins-bar")).to_be_hidden()
    await select_long_take(page)
    await expect(loc("#selection-popover .sel-pop-sep:visible")).to_have_count(0)
    await expect(loc("#selection-popover button:visible")).to_have_text(["翻译"])
    await loc("#btn-sel-translate").click()
    await expect(loc("#set-provider")).to_be_visible()
    await expect(loc('#handoff,#btn-web-question,[data-manual-translate]')).to_have_count(0)
    assert not forbidden and not opened and not await page.evaluate("window.copied")
    print("PASS disconnected reader has two settings tabs, selection only offers translation, no clipboard or external dispatch",flush=True)


async def select_long_take(page):
    await page.locator("#paper-sheet").evaluate("""sheet=>{
        const walker=document.createTreeWalker(sheet,NodeFilter.SHOW_TEXT);
        while(walker.nextNode()) {
            const node=walker.currentNode, at=node.textContent.indexOf('long take');
            if (at===-1)continue;
            const range=document.createRange();
            range.setStart(node,at);range.setEnd(node,at+9);
            const selection=window.getSelection();
            selection.removeAllRanges();selection.addRange(range);
            sheet.dispatchEvent(new MouseEvent("mouseup",{bubbles:true}));
            return;
        }
        throw new Error("sample text not found");
    }""")
    await expect(page.locator("#selection-popover")).to_be_visible()


async def check_plugins(page,restart):
    loc = page.locator
    await page.set_viewport_size({"width":1180,"height":988})
    attempted = []
    async def prevent_external_ai(route):
        attempted.append(route.request.url)
        await route.abort()
    await page.route("**/api/agents/open",prevent_external_ai)
    await page.route("**/api/plugins/ai-assistant/ask",prevent_external_ai)

    def row(name):
        return loc('[data-plugin-id="'+name+'"]')

    async def settings():
        await loc("#btn-open-general-settings").click()
        await loc('[data-stab="plugins"]').click()
        await expect(loc("#plugins-list article")).to_have_count(5)

    async def close():
        await loc("#settings-drawer .drawer-close").click()
        await expect(loc("#settings-drawer")).to_be_hidden()

    async def install(name):
        button = row(name).locator("[data-plugin-action=install]")
        async with page.expect_response("**/api/plugins/install",timeout=35000) as response:
            await button.click()
        r = await response.value
        if not r.ok:
            raise AssertionError((name,r.status,(await r.json()).get("message")))
        await expect(row(name).locator(".plugin-tag")).to_have_text("已启用")
        await expect(row(name).locator("[data-plugin-toggle]")).to_be_enabled()

    async def uninstall(name):
        page.once("dialog",lambda dlg:dlg.accept())
        await row(name).locator("[data-plugin-action=uninstall]").click()
        await expect(row(name).locator("[data-plugin-action=install]")).to_be_enabled()

    await expect(loc("#btn-plugin-ai")).to_be_hidden()
    await expect(loc("#btn-plugin-vocab")).to_be_hidden()
    await expect(loc("#btn-web-question,#handoff")).to_have_count(0)
    await expect(loc("#dock-plugins-bar")).to_be_hidden()
    await settings()
    await expect(loc("#plugin-count")).to_have_text("已安装 0 / 5")
    await expect(loc("#plugins-list .plugin-tag")).to_have_text(["记录已保留","记录已保留"])
    if not restart:
        await page.mouse.move(0,0)
        await shot(page,"plugins-library")
    # A missing or disabled plugin must also be unavailable to the local API.
    async def check_locked(route):
        status=await page.evaluate("url=>fetch(url).then(r=>r.status)",route)
        assert status==403, (route,status)
    await check_locked("/api/plugins/vocab/list")
    await check_locked("/api/plugins/ai-assistant/history?bookId=bk_old")
    await install("ai-assistant")
    await install("vocab-notebook")
    await expect(loc("#zlibrary-search,#zlibrary-login,#catalog-transfer")).to_have_count(0)
    await check_locked("/api/zlibrary/search")
    await check_locked("/api/zlibrary/import")
    await install("z-library")
    await expect(loc("#zlibrary-search")).to_have_count(1)
    await expect(loc("#ai-manual,#ai-mode,#zlibrary-copy,#zlibrary-open,#zlibrary-paste,#zlibrary-file")).to_have_count(0)
    for url in ["/api/agents/open","/api/plugins/ai-assistant/preview","/api/plugins/ai-assistant/record","/api/zlibrary/preview"]:
        status=await page.request.post((await page.evaluate("location.origin"))+url, data={})
        assert status.status==404,(url,status.status)
    await expect(loc("#library-query")).to_have_attribute("placeholder","搜索书架或 Z-Library")
    if not restart:
        await install("film-terms")
        await install("reading-prompts")
        await expect(loc("#plugin-count")).to_have_text("已安装 5 / 5")
        await page.mouse.move(0,0)
        await shot(page,"plugins-installed")
        site_switch=row("z-library").locator(".switch-track")
        await site_switch.click()
        await expect(row("z-library").locator(".plugin-tag")).to_have_text("已停用")
        await expect(loc("#zlibrary-search,#zlibrary-login,#catalog-transfer")).to_have_count(0)
        await check_locked("/api/zlibrary/search")
        await site_switch.click()
        await expect(row("z-library").locator(".plugin-tag")).to_have_text("已启用")
        await expect(loc("#zlibrary-search")).to_have_count(1)
        toggle=row("vocab-notebook").locator(".switch-track")
        await toggle.click()
        await expect(row("vocab-notebook").locator(".plugin-tag")).to_have_text("已停用")
        await expect(row("film-terms")).to_contain_text("需启用")
        await expect(row("film-terms").locator(".plugin-tag")).to_have_text("等待主插件")
        await check_locked("/api/plugins/vocab/list")
        await toggle.click()
        await expect(row("vocab-notebook").locator(".plugin-tag")).to_have_text("已启用")
        await expect(row("film-terms").locator(".plugin-tag")).to_have_text("已启用")
        await loc('[data-stab="engine"]').click()
        await expect(loc('#engine-mode-seg button')).to_have_count(2)
        await expect(loc("#connection-plugins")).to_be_hidden()
    await close()
    await expect(loc("#btn-web-question,#handoff")).to_have_count(0)
    await loc("#btn-plugin-vocab").click()
    await expect(loc("#vocab-list")).to_contain_text("旧版手势释义")
    if not restart:
        await loc("#inp-vocab-quick").fill("long take")
        await loc("#inp-vocab-quick").press("Enter")
        await expect(loc("#vocab-list")).to_contain_text("离线词库")
    await expect(loc("#vocab-list")).to_contain_text("长镜头")
    await loc("#vocab-drawer .drawer-close").click()
    await loc("#btn-plugin-ai").click()
    await expect(loc("#ai-chat-list")).to_contain_text("旧版保存的回答")
    if restart:
        await expect(loc("#ai-quick-quote [data-pack]")).to_have_count(0)
        assert not attempted
        print("PASS restarted application, explicit reinstall, legacy history and definitions retained",flush=True)
        return
    await select_long_take(page)
    await loc("#btn-sel-ask-ai").click()
    await expect(loc("#ai-quick-quote [data-pack]")).to_have_count(4)
    await loc("#ai-quick-quote [data-pack]").first.click()
    assert "隐含前提" in await loc("#ai-chat-input").input_value()
    await loc("#btn-ai-send").click()
    await expect(loc("#set-provider")).to_be_visible()
    await close()
    assert "隐含前提" in await loc("#ai-chat-input").input_value()
    await expect(loc("#ai-state")).to_have_text("未连接")
    await loc("#btn-ai-close").click()
    await page.reload(wait_until="networkidle")
    await expect(loc("#btn-plugin-ai")).to_be_visible()
    await expect(loc("#btn-plugin-vocab")).to_be_visible()
    await settings()
    await page.set_viewport_size({"width":886,"height":563})
    assert await loc("#settings-drawer .drawer-body").evaluate("el=>el.scrollWidth<=el.clientWidth+1")
    page.once("dialog",lambda dlg:dlg.dismiss())
    await row("vocab-notebook").locator("[data-plugin-action=uninstall]").click()
    await expect(row("vocab-notebook").locator("[data-plugin-toggle]")).to_be_checked()
    for name in ("ai-assistant","vocab-notebook","z-library","film-terms","reading-prompts"):
        await uninstall(name)
    await expect(loc("#plugin-count")).to_have_text("已安装 0 / 5")
    await close()
    await expect(loc("#btn-plugin-ai")).to_be_hidden()
    await expect(loc("#btn-plugin-vocab")).to_be_hidden()
    await expect(loc("#ai-chat-input")).to_have_count(0)
    await expect(loc("#vocab-list")).to_have_count(0)
    await expect(loc("#btn-web-question,#handoff")).to_have_count(0)
    await expect(loc("#dock-plugins-bar")).to_be_hidden()
    await select_long_take(page)
    await expect(loc("#selection-popover button:visible")).to_have_text(["翻译"])
    await check_locked("/api/plugins/vocab/list")
    await check_locked("/api/plugins/ai-assistant/history?bookId=bk_old")
    assert not attempted
    print("PASS install five packages, immediate controls, templates, offline glossary, toggle and uninstall",flush=True)
