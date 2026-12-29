"""Shelf search, with no real queries, browser launches or clipboard writes."""
import asyncio

from playwright.async_api import expect

from studio_integration import check_palette, shot, toggle_ink


async def check_catalog(page):
    locate = page.locator
    query = locate("#library-query")
    panel = locate("#zlibrary-search")
    rows = locate("#zlibrary-list li")
    site = locate("#zlibrary-site")
    status = locate("#zlibrary-status")
    local = locate("#shelf-books .shelf-card")
    requests = []
    title = "傲慢与偏见"
    sample = [
        {"title":"Pride and Prejudice", "author":"Jane Austen", "publisher":"Project Gutenberg",
         "year":"1813", "language":"英文", "format":"EPUB", "size":"0.6 MB", "path":"/book/123/abc/jane.html"},
        {"title":"傲慢与偏见", "author":"简·奥斯汀", "year":"1813", "language":"简体中文",
         "format":"PDF", "size":"3.2 MB", "path":"/book/456/def/jane.html"},
        {"title":"Pride and Prejudice · Illustrated Edition", "author":"Jane Austen",
         "year":"1894","language":"英文", "format":"EPUB", "size":"2.8 MB", "path":"/book/789/abc/jane.html"}
    ]
    city = [
        {"title":"美国大城市的死与生","author":"〔美国〕简·雅各布斯著，金衡山译","publisher":"译林出版社","year":"2005","language":"Chinese","format":"PDF","size":"20.83 MB","isbn":"9787806578575"},
        {"title":"杀死一座城市（更利于资本发展的城市，普通人如何生存其中？实地走访美国四大都市，致敬《美国大城市的死与生》）","author":"彼得·莫斯科维茨","publisher":"理想国 | 山西教育出版社","year":"2022","language":"Chinese","format":"EPUB","size":"628 KB","isbn":"9787570325078"},
        {"title":"美国大城市的死与生","author":"简·雅各布斯","publisher":"译林出版社","year":"2020","language":"Chinese","format":"EPUB","size":"718 KB","isbn":"9787544740586"},
        {"title":"美国大城市的死与生","author":"简·雅各布斯","year":"2001","language":"English","format":"MOBI","size":"7.87 MB"},
    ] + [{"title":"城市读本 · 第 %d 辑"%n,"year":str(1999+n),"format":"PDF"} for n in range(1,24)]
    modern = [
        dict(city[1], path="/book/Ct00000001/city.html"),
        {"title":"城市研究读本 · 精选合集（街道与邻里、城市更新、公共空间、住房与社区、都市生活史、街角的日常、旧区改造与城市设计）",
         "author":"张予、周平、林言、许书言、吴静、文墨、俞宁、林雨、张书安、陈桥、周远、田青、李思、章北、徐新、苏平、白秋、江晓、方宁",
         "publisher":"书架测试样本","year":"2021","language":"Chinese","format":"EPUB","size":"2 MB",
         "path":"/book/Ct00000002/" + "%E5%9F%8E"*150 + ".html"},
        dict(city[0], path="/book/Ct00000003/city.html"),
        dict(city[3], path="/book/Ct00000004/city.html"),
    ] + [{"title":"城市读本 · 第 %d 辑"%n, "format":"PDF", "path":"/book/Ct%08d/edition.html"%n} for n in range(5,52)]
    # Real bibliographic metadata, entirely synthetic URLs and local sample files.
    film = [
        {"title":"Mise en Scène and Film Style: From Classical Hollywood to New Media Art",
         "author":"Adrian Martin","publisher":"Springer","year":"2014","language":"English","format":"PDF",
         "size":"2.34 MB","isbn":"9781137269959","path":"/book/Film000001/edition.html","availability":"removed"},
        {"title":"镜头与场面调度 · 示例选读","publisher":"书架测试样本","format":"PDF","language":"中文",
         "path":"/book/Film000002/edition.html"},
        dict(sample[0], availability="removed"),
        {"title":"摄影笔记 · 示例选读","publisher":"书架测试样本","format":"EPUB","path":"/book/Film000004/edition.html"},
        {"title":"银幕与空间 · 示例选读","publisher":"书架测试样本","format":"PDF","path":"/book/Film000005/edition.html"},
    ]
    pathless = False
    release = asyncio.Event()
    auth = asyncio.Event()
    stale = asyncio.Event()

    async def catalog(route):
        req = route.request
        assert req.method == "POST" and req.headers["x-pandbooks-action"] == "zlibrary-search"
        data = req.post_data_json
        requests.append(data)
        assert data["action"] in ("search","resolve","login","browse","detail"),data
        if data["action"] == "resolve":
            assert data["page"] == 1
            choice = data["selection"]
            if data["query"] == "美国大城市的死与生":
                if choice == city[0]:
                    await route.fulfill(json={"path":"/book/2005/city"})
                else:
                    await route.fulfill(status=502,json={"error":True,"message":"网站没有提供可识别的详情链接。请刷新书目或换一个版本。"})
            else:
                candidates = [b["path"] for b in sample if {k:v for k,v in b.items() if k!="path"} == choice]
                assert len(candidates) == 1
                await route.fulfill(json={"path":candidates[0]})
        elif data["action"] == "browse" and data["query"] == "美国大城市的死与生":
            await route.fulfill(json={"items":city,"next":False})
        elif data["action"] == "browse" and data["query"] == "美国大城市":
            await route.fulfill(json={"items":modern,"next":False})
        elif data["action"] == "browse" and data["query"] == "电影场面调度":
            await route.fulfill(json={"items":film, "next":False})
        elif data["action"] == "browse" and data["query"] == film[0]["isbn"]:
            await route.fulfill(json={"items":film[:1], "next":False})
        elif data["action"] == "detail" and data["path"].startswith("/book/Film"):
            item = next(book for book in film if book["path"] == data["path"])
            await route.fulfill(json={"items":[dict(item, availability="unavailable")]})
        elif data["action"] == "browse" and data["query"] == "窗口不可用":
            await route.fulfill(status=503,json={"error":True,"message":"内置窗口暂时不可用"})
        elif data["action"] == "detail" and data["path"] == "/book/2005/city":
            await route.fulfill(json={"items":[{**city[0],"description":"临时书目中的 2005 年 PDF 版本。"}]})
        elif data["action"] == "detail":
            await route.fulfill(json={"items":[{**sample[0],"description":"伊丽莎白与达西在相识的过程中，逐渐重新理解彼此的判断与偏见。"}],"next":False})
        elif data["action"] == "browse" and data["query"] == "需要验证":
            await asyncio.wait_for(auth.wait(), timeout=12)
            await route.fulfill(json={"items":sample,"next":False})
        elif data["action"] == "browse" and data["query"] == "等待旧页":
            await asyncio.wait_for(stale.wait(), timeout=12)
            await route.fulfill(json={"items":[{"title":"过期书目"}],"next":False})
        elif data["action"] == "login":
            await route.fulfill(json={"ok":True})
        elif data["query"] == "等待":
            await asyncio.wait_for(release.wait(), timeout=12)
            await route.fulfill(json={"items":[{"title":"已过期"}],"next":False})
        elif data["query"] == "验证":
            await route.fulfill(status=502,json={"error":True,"message":"网站需要登录或验证，请在内置窗口完成后重试。"})
        elif data["query"] == "空结果":
            await route.fulfill(json={"items":[],"next":False})
        elif data["page"] == 2:
            await route.fulfill(json={"items":[{"title":"<img src=x onerror=alert(1)>","author":"A & B"}],"next":False})
        else:
            items = [{k:v for k,v in b.items() if k!="path"} for b in sample[:2]] + sample[2:] if pathless else sample
            await route.fulfill(json={"items":items, "next":True})

    await page.route("**/api/zlibrary/search",catalog)
    await page.evaluate("""() => Object.defineProperty(navigator,'clipboard',{configurable:true,
        value:{writeText:async text=>{window.linkTest = text;}}})""")
    await expect(panel).to_be_hidden()
    await expect(local).to_have_count(1)
    await page.keyboard.press("Control+f")
    await expect(query).to_be_focused()
    await query.fill("  ")
    await expect(panel).to_be_hidden()
    await query.fill("完全不匹配")
    await query.press("Enter")
    await expect(panel).to_be_visible()
    await expect(locate("#collection-empty")).to_be_visible()
    await query.fill(title)
    await expect(local).to_have_count(1)
    await expect(site).to_have_value("z-library.sk")
    await query.dispatch_event("keydown",{"key":"Enter","ctrlKey":True,"isComposing":True})
    await page.set_viewport_size({"width":1226,"height":763})
    await page.mouse.move(0,0)
    await shot(page,"zlibrary-entry")
    assert requests == [], requests
    await query.press("Control+Enter")
    await expect(rows).to_have_count(3)
    assert requests == [{"action":"search","query":title,"site":"z-library.sk","page":1}], requests
    await expect(rows.first).to_contain_text("Jane Austen")
    await expect(locate("#zlibrary-format")).to_be_visible()
    await expect(locate("#zlibrary-link,#zlibrary-copy,#zlibrary-open,#zlibrary-return,#zlibrary-file,#zlibrary-more")).to_have_count(0)
    await expect(locate("#zlibrary-prev")).to_be_disabled()
    await check_palette(page)
    await shot(page,"zlibrary")
    await locate("#zlibrary-format").select_option("PDF")
    await expect(rows).to_have_count(1)
    await expect(rows.first).to_contain_text("简·奥斯汀")
    assert len(requests) == 1
    await expect(rows.first.locator(".catalog-book")).to_have_count(0)
    await locate("#zlibrary-next").click()
    await expect(locate("#zlibrary-page")).to_have_text("第 2 页")
    assert requests[1]=={"action":"search","site":"z-library.sk","query":title,"page":2}
    await expect(locate("#zlibrary-list img")).to_have_count(0)
    await expect(rows.first).to_contain_text("<img src=x onerror=alert(1)>")
    await expect(locate("#zlibrary-next")).to_be_disabled()
    await locate("#zlibrary-prev").click()
    await expect(rows).to_have_count(3)
    await toggle_ink(page,True)
    await expect(rows).to_have_count(3)
    await check_palette(page)
    await shot(page,"zlibrary-ink")
    await toggle_ink(page,False)
    await locate("#btn-theme-toggle").click()
    await expect(site).to_be_enabled()
    await expect(page.locator("html")).to_have_attribute("data-theme","dark")
    await check_palette(page)
    await shot(page,"zlibrary-dark")
    await page.set_viewport_size({"width":886,"height":563})
    await shot(page,"zlibrary-narrow")
    assert await locate("#view-import").evaluate("el=>el.scrollWidth<=el.clientWidth+1")
    await locate("#btn-plugin-ai").click()
    await expect(locate("#ai-side-panel")).to_be_visible()
    assert await locate("#view-import").evaluate("el=>el.scrollWidth<=el.clientWidth+1")
    await shot(page,"zlibrary-compact")
    await locate("#btn-ai-close").click()
    await page.set_viewport_size({"width":1226,"height":763})
    await locate("#zlibrary-collapse").click()
    await expect(query).to_be_focused()
    await expect(rows).to_have_count(0)
    await query.fill("等待")
    await locate("#zlibrary-submit").click()
    await expect(locate("#zlibrary-cancel")).to_be_visible()
    await locate("#zlibrary-cancel").click()
    await expect(locate("#zlibrary-submit")).to_be_visible()
    await query.fill("等待")
    await locate("#zlibrary-submit").click()
    await expect(locate("#zlibrary-cancel")).to_be_visible()
    await query.fill("空结果")
    release.set()
    await locate("#zlibrary-submit").click()
    await expect(status).to_contain_text("未找到匹配书目")
    await expect(rows).to_have_count(0)
    await query.fill("验证")
    await locate("#zlibrary-submit").click()
    await expect(status).to_contain_text("登录或验证")
    assert all(entry["action"] != "open" for entry in requests)
    await shot(page,"zlibrary-verify")
    assert not await page.evaluate("!!window.linkTest")
    await expect(locate("#zlibrary-return,#zlibrary-open,#zlibrary-paste,#zlibrary-html")).to_have_count(0)
    await site.select_option("z-lib.sk")
    await expect(site).to_be_enabled()
    await expect(rows).to_have_count(0)
    await expect(status).to_be_empty()
    text = "红楼梦 & C++ # 100% / A?b"
    await query.fill(text)
    await query.press("Control+Enter")
    await expect(rows).to_have_count(3)
    assert requests[-1]=={"action":"search","site":"z-lib.sk","query":text,"page":1}
    assert not await page.evaluate("!!window.linkTest")
    await query.fill(title)
    await expect(rows).to_have_count(0)
    before = len(requests)
    await query.press("Enter")
    await expect(locate("#view-book")).to_be_visible()
    await page.keyboard.press("Alt+Home")
    await expect(panel).to_be_hidden()
    await page.reload(wait_until="networkidle")
    await expect(query).to_have_value("")
    await query.fill(title)
    await expect(site).to_have_value("z-lib.sk")
    await expect(rows).to_have_count(0)
    assert len(requests) == before, requests
    print("PASS inline catalog, local Enter, explicit searches, filters, paging, verification, cancellation, site persistence and no external actions",flush=True)

    # Enable only the native capability flag. All window commands above stay
    # intercepted so this never opens a real site or a default browser.
    await expect(locate("#zlibrary-login")).to_be_hidden()
    async def desktop(route):
        response = await route.fetch()
        boot = await response.json()
        if boot.get("zLibrarySites"):
            boot["zLibraryDesktop"] = True
            boot["zLibrarySignedIn"] = ["z-lib.sk"]
        await route.fulfill(response=response,json=boot)

    await page.add_init_script("""
        window.chrome = window.chrome || {};
        window.chrome.webview = new EventTarget();
        window.chrome.webview.postMessage = () => {};
    """)
    await page.route("**/api/bootstrap*",desktop)
    await page.route("**/api/plugins/install",desktop)
    await page.route("**/api/plugins/toggle",desktop)
    await page.reload(wait_until="networkidle")
    await expect(locate("#zlibrary-login")).to_be_visible()
    badge = locate("#zlibrary-login .catalog-check")
    async def account(value):
        await page.evaluate("""data => window.chrome.webview.dispatchEvent(
            new MessageEvent("message",{data:"catalog-account:"+data}))""",value)
    await expect(badge).to_be_visible()
    await expect(locate("#zlibrary-login")).to_have_attribute("data-signed-in","true")
    await account("guest:z-lib.sk")
    await expect(badge).to_be_hidden()
    await expect(locate("#zlibrary-login .catalog-login-label")).to_be_visible()
    await account("in:untrusted.example")
    await expect(badge).to_be_hidden()
    await expect(panel).to_be_hidden()
    if await locate("html").get_attribute("data-theme") == "dark":
        await locate("#btn-theme-toggle").click()
        await expect(site).to_be_enabled()
    requests.clear()
    async with page.expect_response("**/api/zlibrary/search"):
        await locate("#zlibrary-login").click()
    assert requests == [{"action":"login","site":"z-lib.sk"}]
    await expect(badge).to_be_hidden()
    await account("in:z-lib.sk")
    await expect(badge).to_be_visible()
    await expect(locate("#zlibrary-login .catalog-login-label")).to_be_hidden()
    await query.fill("美国大城市的死与生")
    await page.mouse.move(0,0)
    await expect(locate("#zlibrary-backup,#zlibrary-return,#zlibrary-open,#zlibrary-copy,#zlibrary-paste")).to_have_count(0)
    await expect(locate("#zlibrary-hint")).to_contain_text("ISBN")
    await check_palette(page)
    await shot(page,"login-search")
    assert len(requests) == 1
    async with page.expect_response("**/api/zlibrary/search"):
        await locate("#zlibrary-submit").click()
    assert requests[-1] == {"action":"browse","query":"美国大城市的死与生","site":"z-lib.sk","page":1}
    await expect(rows).to_have_count(27)
    await expect(rows.locator(".catalog-book:visible")).to_have_count(27)
    await expect(rows.locator(".catalog-import:visible")).to_have_count(26)
    await expect(rows.nth(3).locator(".catalog-import")).to_be_hidden()
    assert len(requests)==2,"rendering must not try to resolve all 27 editions"
    await page.set_viewport_size({"width":1460,"height":910})
    await page.mouse.move(0,0)
    await expect(rows.nth(1).locator(".catalog-import")).to_be_in_viewport()
    assert await locate("#zlibrary-list").evaluate("el=>el.scrollWidth<=el.clientWidth+1")
    await shot(page,"catalog-actions")
    await rows.first.locator(".catalog-book").click()
    await expect(rows.first.locator(".catalog-detail")).to_contain_text("2005 年 PDF 版本")
    assert requests[-2]["selection"]==city[0] and requests[-1]["path"]=="/book/2005/city"
    await rows.first.locator(".catalog-book").click()
    await rows.nth(2).locator(".catalog-import").click()
    await expect(rows.nth(2).locator(".catalog-problem")).to_contain_text("详情链接")
    await expect(rows.nth(2).locator(".catalog-import")).to_have_text("重新导入")
    await expect(rows.first.locator(".catalog-import")).to_have_text("导入书架")
    assert requests[-1]["selection"]==city[2]
    await page.set_viewport_size({"width":1226,"height":763})
    print("PASS 27 results without paths, distinct PDF/EPUB editions, MOBI details, long titles and actionable failure", flush=True)
    await query.fill(title)
    async with page.expect_response("**/api/zlibrary/search"):
        await query.press("Control+Enter")
    assert requests[-1] == {"action":"browse","query":title,"site":"z-lib.sk","page":1}
    await expect(rows).to_have_count(3)
    await expect(rows.first.locator(".catalog-jacket")).to_be_visible()
    await expect(rows.first).to_contain_text("EPUB")
    await page.mouse.move(0,0)
    await check_palette(page)
    await shot(page,"inline-results")
    async with page.expect_response("**/api/zlibrary/search"):
        await rows.first.locator(".catalog-book").click()
    await expect(rows.first.locator(".catalog-detail")).to_contain_text("伊丽莎白与达西")
    await expect(rows.first.locator(".catalog-book")).to_have_text("收起详情")
    await page.mouse.move(0,0)
    await shot(page,"inline-details")
    count = len(requests)
    await rows.first.locator(".catalog-book").click()
    await rows.first.locator(".catalog-book").click()
    await expect(rows.first.locator(".catalog-detail")).to_be_visible()
    assert len(requests) == count
    await locate("#zlibrary-format").select_option("PDF")
    await expect(rows).to_have_count(1)
    await expect(locate(".catalog-detail")).to_have_count(0)
    await locate("#zlibrary-next").click()
    await expect(locate("#zlibrary-page")).to_have_text("第 2 页")
    assert requests[-1] == {"action":"browse","query":title,"site":"z-lib.sk","page":2}
    await expect(locate("#zlibrary-list img")).to_have_count(0)
    await locate("#zlibrary-prev").click()
    await expect(rows).to_have_count(3)
    assert requests[-1]["action"] == "browse"
    assert not any(x["action"] in ("open","book","search") for x in requests)
    await query.fill("需要验证")
    async with page.expect_request("**/api/zlibrary/search"):
        await query.press("Control+Enter")
    await page.evaluate("""window.chrome.webview.dispatchEvent(new MessageEvent('message',{data:'catalog-progress:verify'}))""")
    await expect(status).to_contain_text("完成登录或验证")
    auth.set()
    await expect(rows).to_have_count(3)
    await expect(status).to_be_empty()
    await query.fill("等待旧页")
    async with page.expect_request("**/api/zlibrary/search"):
        await query.press("Control+Enter")
    await query.fill("空结果")
    await query.press("Control+Enter")
    await expect(status).to_contain_text("未找到匹配书目")
    stale.set()
    await query.fill(title)
    await expect(locate("#zlibrary-quick")).to_be_visible()
    await locate("#zlibrary-quick").click()
    await expect(rows).to_have_count(3)
    assert requests[-1]["action"] == "search"
    await shot(page,"login-options")
    async with page.expect_response("**/api/zlibrary/search"):
        await rows.first.locator(".catalog-book").click()
    assert requests[-1] == {"action":"detail","site":"z-lib.sk","path":sample[0]["path"]}
    await expect(locate("#zlibrary-count")).to_contain_text("公开书目")
    await query.fill("窗口不可用")
    await locate("#zlibrary-submit").click()
    await expect(status).to_contain_text("内置窗口暂时不可用")
    await expect(locate("#zlibrary-quick")).to_be_enabled()
    await query.fill(title)
    await expect(status).to_be_empty()
    before = len(requests)
    async def choose_site(host):
        await page.evaluate("""host => window.chrome.webview.dispatchEvent(
            new MessageEvent("message",{data:"catalog-site:"+host}))""",host)
    await choose_site("unlisted.example")
    await expect(site).to_have_value("z-lib.sk")
    async with page.expect_response("**/api/settings"):
        await choose_site("z-library.sk")
    await expect(site).to_have_value("z-library.sk")
    assert len(requests) == before, "switching sites must not forward a prior search"
    await expect(badge).to_be_hidden()
    await account("in:z-library.sk")
    await expect(badge).to_be_visible()
    await account("clear")
    await expect(badge).to_be_hidden()
    await expect(site).to_be_enabled()
    async with page.expect_response("**/api/zlibrary/search"):
        await locate("#zlibrary-login").click()
    assert requests[-1] == {"action":"login","site":"z-library.sk"}
    await account("in:z-library.sk")
    await expect(local).to_have_count(1)
    await page.mouse.move(0,0)
    await shot(page,"login-library")
    pathless = True
    await query.press("Control+Enter")
    await expect(rows).to_have_count(3)
    await expect(rows.first).to_contain_text("Pride and Prejudice")
    pathless = False
    transfers = []
    def watch(request):
        if request.url.endswith("/api/zlibrary/import"):
            transfers.append(request.post_data_json)
    page.on("request",watch)
    add = rows.first.locator(".catalog-import")
    second = rows.nth(1).locator(".catalog-import")
    third = rows.nth(2).locator(".catalog-import")
    await expect(add).to_have_text("导入书架")
    await expect(locate("#catalog-transfer")).to_be_hidden()
    await add.evaluate("b => {b.click(); b.click()}")
    await expect(add).to_have_text("开始阅读")
    await expect(rows.first.locator(".catalog-owned")).to_have_text("✓ 已入库")
    await expect(rows).to_have_count(3)
    await expect(locate("#view-import")).to_be_visible()
    await expect(locate("#view-book")).to_be_hidden()
    assert transfers == [{"path":sample[0]["path"],"format":"epub","site":"z-library.sk"}]
    assert requests[-1]["action"]=="resolve" and requests[-1]["selection"]["format"]=="EPUB"
    await page.mouse.move(0,0)
    await check_palette(page)
    await shot(page,"catalog-import")
    await third.click()
    await expect(locate("#catalog-transfer")).to_be_visible()
    await expect(locate("#zlibrary-login")).to_be_disabled()
    # Don't tear down a transfer that has already been authorized.
    await locate("#btn-open-general-settings").click()
    await locate('[data-stab="plugins"]').click()
    await locate('[data-plugin-id="z-library"] [data-plugin-action=uninstall]').click()
    await expect(locate("#plugin-action-status")).to_contain_text("等待当前书籍导入完成")
    await locate("#settings-drawer .drawer-close").click()
    await expect(locate("#catalog-transfer")).to_be_visible()
    await expect(second).to_be_disabled()
    for stage, caption in [("retry-detail","重新连接"), ("file","已请求文件"), ("delivery","文件服务器")]:
        await page.evaluate("""stage=>window.chrome.webview.dispatchEvent(new MessageEvent('message',{data:'catalog-progress:'+stage}))""",stage)
        await expect(locate("#catalog-transfer-text")).to_contain_text(caption)
    await page.evaluate("""window.chrome.webview.dispatchEvent(new MessageEvent('message',{data:'catalog-download:41'}))""")
    await expect(locate("#catalog-transfer-text")).to_contain_text("41%")
    await locate("#catalog-transfer-cancel").click()
    await expect(locate("#catalog-transfer")).to_be_hidden()
    await expect(third).to_be_enabled()
    await expect(third).to_have_text("导入书架")
    await third.click()
    await expect(rows.nth(2).locator(".catalog-problem")).to_contain_text("额度")
    await expect(third).to_have_text("重新导入")
    await rows.nth(1).locator(".catalog-book").click()
    await expect(rows.nth(1).locator(".catalog-detail")).to_contain_text("伊丽莎白与达西")
    await second.click()
    await expect(second).to_have_text("开始阅读",timeout=25000)
    await expect(rows.nth(1).locator(".catalog-detail")).to_be_visible()
    await expect(locate("#view-import")).to_be_visible()
    await expect(locate("dialog[open]")).to_have_count(0)
    assert transfers[-1] == {"path":sample[1]["path"],"format":"pdf","site":"z-library.sk"}
    imported = await page.evaluate("""async () => (await fetch('/api/bootstrap?light=1').then(r=>r.json())).books
        .filter(b=>b.zLibraryId).map(b=>[b.zLibraryId,b.extractMode,b.chapters.length,b.parseStatus])""")
    assert len(imported)==2 and sorted(x[:3] for x in imported)==[["123","epub",1],["456","pdf_local",1]], imported
    await locate("#zlibrary-format").select_option("PDF")
    await expect(rows).to_have_count(1)
    await expect(add).to_have_text("开始阅读")
    await locate("#zlibrary-format").select_option("")
    await expect(rows).to_have_count(3)
    # The current route has a public code instead of a numeric ID/hash.
    # A long name must not cause a second lookup or a row-position guess.
    await page.set_viewport_size({"width":1460,"height":936})
    await query.fill("美国大城市")
    await query.press("Control+Enter")
    await expect(rows).to_have_count(51)
    await expect(rows.locator(".catalog-import:visible")).to_have_count(50)
    before_search, before_files = len(requests), len(transfers)
    await second.evaluate("b=>{b.click();b.click()}")
    await expect(second).to_have_text("开始阅读",timeout=12000)
    await expect(rows.nth(1).locator(".catalog-owned")).to_have_text("✓ 已入库")
    await expect(rows.nth(1).locator(".catalog-problem")).to_be_hidden()
    await expect(rows.first.locator(".catalog-import")).to_have_text("导入书架")
    await expect(locate("#view-import")).to_be_visible()
    await expect(locate("dialog[open]")).to_have_count(0)
    assert requests[before_search:] == [], "a valid code must skip resolving the title"
    assert transfers[before_files:] == [{"path":modern[1]["path"],"format":"epub","site":"z-library.sk"}]
    await page.mouse.move(0,0)
    await shot(page,"catalog-direct")
    await third.click()
    await expect(third).to_have_text("开始阅读",timeout=25000)
    assert len(requests)==before_search and len(transfers)==before_files+2
    assert transfers[-1]=={"path":modern[2]["path"],"format":"pdf","site":"z-library.sk"}
    modern[1]["path"]="/book/Ct00000002/translated-title.html"
    await page.reload(wait_until="networkidle")
    await query.fill("美国大城市")
    await query.press("Control+Enter")
    await expect(rows).to_have_count(51)
    await expect(second).to_have_text("开始阅读")
    await expect(third).to_have_text("开始阅读")
    await query.fill("电影场面调度")
    await query.press("Control+Enter")
    await expect(rows).to_have_count(5)
    hide = locate("#zlibrary-hide-removed")
    fmt = locate("#zlibrary-format")
    await expect(locate("#zlibrary-removed-label")).to_have_text("隐藏已下架（1）")
    await expect(rows.first.locator(".catalog-availability")).to_have_text("已下架")
    await expect(add).to_be_hidden()
    await expect(add).to_be_disabled()
    await add.evaluate("button => button.click()")
    await rows.first.locator(".catalog-book").click()
    await expect(rows.first.locator(".catalog-availability-note")).to_contain_text("已将此版本下架")
    await expect(rows.first.locator(".catalog-detail")).to_contain_text(film[0]["isbn"])
    await rows.first.locator(".catalog-book").click()
    await expect(third).to_have_text("开始阅读")
    await expect(rows.nth(2).locator(".catalog-availability")).to_have_count(0)
    # The detail page may be more restrictive than the result card.
    await rows.nth(3).locator(".catalog-book").click()
    await expect(rows.nth(3).locator(".catalog-availability")).to_have_text("暂无下载")
    await expect(rows.nth(3).locator(".catalog-import")).to_be_hidden()
    await rows.nth(3).locator(".catalog-book").click()
    assert len(transfers) == 6
    await hide.check()
    await expect(rows).to_have_count(4)
    await fmt.select_option("EPUB")
    await expect(rows).to_have_count(2)
    await expect(add).to_have_text("开始阅读")
    await fmt.select_option("PDF")
    await expect(rows).to_have_count(2)
    await hide.uncheck()
    await expect(rows).to_have_count(3)
    await fmt.select_option("")
    await expect(rows).to_have_count(5)
    await page.mouse.move(0,0)
    await locate("#view-import").evaluate("el=>el.scrollTop=0")
    await shot(page,"catalog-availability")
    # A status returned only after opening the edition must also retire its import action.
    await rows.last.locator(".catalog-import").click()
    await expect(rows.last.locator(".catalog-availability")).to_have_text("已下架")
    await expect(rows.last.locator(".catalog-import")).to_be_hidden()
    await expect(locate("#zlibrary-removed-label")).to_have_text("隐藏已下架（2）")
    assert transfers[-1]["path"] == film[-1]["path"]
    await second.click()
    await expect(second).to_have_text("开始阅读",timeout=25000)
    assert transfers[-1]["path"] == film[1]["path"] and transfers[-1]["format"] == "pdf"
    await query.fill(film[0]["isbn"])
    await query.press("Control+Enter")
    await expect(rows).to_have_count(1)
    await page.set_viewport_size({"width":886,"height":563})
    await hide.check()
    await expect(rows).to_have_count(0)
    await expect(locate("#zlibrary-filter-empty")).to_be_visible()
    await hide.uncheck()
    await expect(rows).to_have_count(1)
    await expect(locate("#zlibrary-filter-empty")).to_be_hidden()
    assert await locate("#view-import").evaluate("el=>el.scrollWidth<=el.clientWidth+1")
    await expect(add).to_be_disabled()
    assert len(transfers) == 8
    print("PASS delisted and unavailable editions, detail, local reading, filters and neighboring PDF import",flush=True)
    await query.fill(title)
    await query.press("Control+Enter")
    await expect(rows).to_have_count(3)
    print("PASS 51 public-code results, direct import of the second EPUB and a PDF, title change and reload",flush=True)
    await page.set_viewport_size({"width":886,"height":563})
    await toggle_ink(page,True)
    await check_palette(page)
    await rows.first.locator(".catalog-book").click()
    await expect(rows.first.locator(".catalog-detail")).to_contain_text("伊丽莎白与达西")
    await page.mouse.move(0,0)
    await shot(page,"inline-narrow")
    await locate("#btn-plugin-ai").click()
    await expect(locate("#ai-side-panel")).to_be_visible()
    await expect(locate("#zlibrary-more,#zlibrary-open,#zlibrary-copy")).to_have_count(0)
    assert await locate("#view-import").evaluate("el=>el.scrollWidth<=el.clientWidth+1")
    await shot(page,"login-compact")
    await page.reload(wait_until="networkidle")
    await query.fill(title)
    await query.press("Control+Enter")
    await expect(add).to_have_text("开始阅读")
    await add.click()
    await expect(locate("#view-book")).to_be_visible()
    await expect(locate("#view-book")).to_contain_text("A short fictional sample")
    assert len(transfers) == 8
    print("PASS real shelf import, EPUB and PDF.js, status badge, cancellation, quota, deduplication and reading after reload",flush=True)
    print("PASS in-shelf session results, detail cache, paging, verification, cancellation, in-app preview and compact layout",flush=True)

    # Remove the plugin while results are on screen. Imported EPUB and PDF
    # stay local. Reload must not restore the module, listeners or shortcuts.
    mark = locate("#btn-bookmark")
    await mark.click()
    await expect(mark).to_have_attribute("aria-pressed","true")
    await page.keyboard.press("Alt+Home")
    await expect(query).to_be_visible()
    await page.set_viewport_size({"width":1260,"height":900})
    await toggle_ink(page,False)
    await query.fill(title)
    await query.press("Control+Enter")
    await expect(add).to_have_text("开始阅读")
    snapshot = """async () => {
        const data=await fetch('/api/bootstrap?light=1').then(r=>r.json());
        return {books:Object.fromEntries(data.books.filter(b=>b.zLibraryId).map(
            b=>[b.zLibraryId,[b.id,b.extractMode,b.chapters.length,b.parseRevision]])),
            connected:!!data.zLibrarySites, site:data.settings.zLibrarySite};
    }"""
    before=await page.evaluate(snapshot)
    assert before["connected"] and {"123","456"} <= before["books"].keys()
    row=locate('[data-plugin-id="z-library"]')
    async def settings():
        await locate("#btn-open-general-settings").click()
        await locate('[data-stab="plugins"]').click()
    async def close_settings():
        await locate("#settings-drawer .drawer-close").click()
        await expect(locate("#settings-drawer")).to_be_hidden()
    async def no_catalog():
        await expect(locate("#zlibrary-search,#zlibrary-login,#catalog-transfer")).to_have_count(0)
        await expect(query).to_have_attribute("placeholder","搜索书名或作者")
        await expect(query).to_have_attribute("aria-label","搜索书名或作者")
        assert "Z-Library" not in await locate("#view-import").inner_text()
        assert "Z-Library" not in await locate("#library-search").get_attribute("title")
    await settings()
    await row.locator(".switch-track").click()
    await expect(row.locator(".plugin-tag")).to_have_text("已停用")
    await no_catalog()
    await close_settings()
    await expect(query).to_have_value(title)
    current = len(requests)
    await query.press("Control+Enter")
    await settings()
    await row.locator(".switch-track").click()
    await expect(row.locator(".plugin-tag")).to_have_text("已启用")
    await close_settings()
    await expect(panel).to_be_visible()
    assert len(requests)==current
    await query.press("Control+Enter")
    await expect(add).to_have_text("开始阅读")
    assert len(requests)==current+1
    await settings()
    async def remove():
        messages=[]
        async def confirm(dialog):
            messages.append(dialog.message)
            await dialog.accept()
        page.once("dialog",confirm)
        await row.locator("[data-plugin-action=uninstall]").click()
        await expect(row.locator("[data-plugin-action=install]")).to_be_enabled()
        assert len(messages)==1 and "已导入的书" in messages[0]
        await expect(locate("#plugin-action-status")).to_contain_text("仍可在书架阅读")
        await close_settings()
        await no_catalog()
    await remove()
    assert await query.input_value()==title
    prev=len(requests)
    await query.press("Control+Enter")
    await page.evaluate("""window.chrome.webview.dispatchEvent(new MessageEvent("message",{data:"catalog-site:z-library.gy"}))""")
    await query.fill("")
    await page.mouse.move(0,0)
    await shot(page,"local-after-uninstall")
    await page.reload(wait_until="networkidle")
    await no_catalog()
    after=await page.evaluate(snapshot)
    assert not after["connected"] and before["books"]==after["books"] and before["site"]==after["site"]
    assert len(requests)==prev and len(transfers)==8
    for edition,content in [("123","A short fictional sample"),("456","Paragraph 1 of the local edition")]:
        book_id=before["books"][edition][0]
        await locate('[data-shelf-id="'+book_id+'"]').click()
        await expect(locate("#view-book")).to_be_visible()
        await expect(locate("#paper-sheet")).to_contain_text(content)
        if edition=="123":
            await expect(mark).to_have_attribute("aria-pressed","true")
        await page.keyboard.press("Alt+Home")
        await expect(query).to_be_visible()
    await query.fill(title)
    await settings()
    await row.locator("[data-plugin-action=install]").click()
    await expect(row.locator(".plugin-tag")).to_have_text("已启用")
    await close_settings()
    await expect(locate("#zlibrary-login")).to_be_visible()
    await expect(query).to_have_value(title)
    await query.press("Control+Enter")
    await expect(add).to_have_text("开始阅读")
    await expect(second).to_have_text("开始阅读")
    assert len(requests)==prev+1 and len(transfers)==8
    await settings()
    await remove()
    print("PASS catalog disabled, removed, reloaded: local PDF and EPUB readable, bookmark kept, explicit reinstall recognizes both",flush=True)
