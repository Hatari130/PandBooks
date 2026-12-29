"""A small original book with a known text reference, rendered as images only."""
import os
from pathlib import Path

TITLE = '一座城的放映室'
CHAPTERS = [
    ('第一章 河边的电影院', [
        '那天傍晚，我沿着河岸走回家。路过石桥的时候，风从巷子一头吹过来，把一张旧电影票送到了我的脚边。票上印着蓝色的字，日期已经看不清了，座位却写得明白，七排九座。',
        '桥下的小路拐了一个弯，尽头是一座老电影院。售票处只剩下一张长椅，几枚硬币安静地躺在窗台上。玻璃门后有一道细细的光，像有人在黑暗中慢慢翻着一本书。我敲了两下门，声音一直传到很远的地方。',
        '一位老人从里面出来，手里拿着一本蓝色的工作日记。他见我捏着电影票，就把门推开了些，让我进去看看。屋里有一股淡淡的木头气味。银幕是白的，座椅是深红的，过道上还留着一行湿漉漉的脚印。',
        '我沿着那行脚印往前走，找到第七排的第九个座位。椅背上有一条细小的裂纹，用手指摸过去，能感觉到木头从中间向两边生长的纹路。老人说，这是以前一个修船的师傅亲手做的，整座电影院里只有这把椅子一直没有换过。',
        '天色渐渐暗下来。远处的街灯投在水面上，一阵风吹过，倒影轻轻摇晃。老人打开身后的小窗，河水的声音一下子涌进了放映厅。我才知道，这座电影院离河岸竟然这样近。坐在最后一排，伸手就能摸到窗外的柳树枝条。',
        '电影还没有开始，眼前的银幕却在变化。水光贴着白墙一寸一寸地移动，有时像一列开往远方的火车，有时又像孩子刚在图画纸上画出的海浪。原来今天的第一场电影，早在我们坐下之前就已经开场了。',
    ]),
    ('第二章 灯光亮起之前', [
        '第二天一早，我又来到桥边。老人已经在门口等我。他从口袋里掏出一串钥匙，挑了一把最小的递给我。我们穿过狭长的走廊，沿着楼梯来到二楼。楼梯的最后一级特别高，我差点撞上低矮的门框。',
        '放映室只有一扇朝北的窗子。窗台上摆着一只搪瓷杯和半截铅笔。墙边并排站着两台放映机，机器的外壳被擦得很亮。老人指给我看胶片走过的路线，从上面的圆盘出发，绕过几只小轮子，又回到下面的圆盘。',
        '我们一起把旧胶片放在桌面上，迎着窗外的光慢慢展开。一个小女孩站在码头上，手里举着一顶草帽。她的身后是一条白色的船。往前拉一小段，草帽已经离开了她的手，船边也多出了一圈细小的波纹。',
        '老人说起他第一次放电影的那个晚上。那时整条街上只有两盏路灯，人们从四面八方赶来，有的提着板凳，有的带着熟睡的孩子。放映厅里坐不下，后来的人就站在门外，隔着一层薄薄的门帘听电影里的声音。',
        '他在日记上记下了那天的天气和观众人数，还特意留了一行空白。很多年以后，一个从远方回来的年轻人替他补上了最后一句。那个人小时候就睡在母亲的怀里，长大以后，仍然记得散场时人群穿过石桥的脚步声。',
        '我把胶片重新卷好，放回灰色的铁盒。楼下传来扫帚划过地面的沙沙声。老人推开窗子，向街对面的早餐铺招了招手。不一会儿，两碗热气腾腾的面条就被送到了门口。我们坐在放映机旁边，吃完了那顿迟到的早饭。',
    ]),
    ('第三章 散场以后', [
        '最后一个星期天，电影院重新开门。孩子们在门口排起了长队，卖花的姑娘把几枝栀子花插在售票窗前。有人带来一块干净的白布，有人搬来一把长梯，还有人把那些松动的椅子一把一把修好。',
        '我坐在放映室的小窗后面，看着观众慢慢找到自己的座位。第七排的第九个座位上坐着一个戴草帽的小女孩。她把帽子摘下来，放在膝盖上，两只脚在椅子下面一前一后地晃着。',
        '灯灭了。银幕上出现一条清晨的河，水雾顺着河道向东飘去。一个年轻人划着小船从桥下经过，抬起头来，朝镜头笑了一下。观众席里有人轻轻叫了一声，接着，整个放映厅都安静下来。',
        '电影拍的是这座城许多年前的一个普通日子。街角的邮局还在，菜市场旁边那棵大树还没有长高，河面上停着一排装满西瓜的船。人群里有些面孔已经认不出来，有些面孔却像是昨天才刚刚见过。',
        '银幕暗下去之后，谁也没有立刻起身。老人把灯一排一排地点亮，我看见许多人转过身去，向后面的人打招呼。小女孩站到椅子上，把草帽高高举过头顶。窗外的晚风吹进来，帽檐在她手里轻轻颤动。',
        '我最后一个走出电影院，替老人锁好大门。那张旧电影票还夹在蓝色的工作日记里。我们沿着河岸慢慢往回走，经过石桥的时候，我回头看了一眼。放映室的小窗里，最后一盏灯刚刚熄灭。',
    ]),
]


def wrapped(text, columns=25):
    lines = []
    while text:
        indent = 0 if lines else 2
        count = columns - indent
        while len(text) > count and text[count] in '。；，、！？）》”':
            count += 1
        lines.append((indent, text[:count]))
        text = text[count:]
    return lines


def build_scan(dest, *, spread=False, text_layer=False, scan_pages=(), skew=False):
    import fitz
    font = Path(os.environ['WINDIR']) / 'Fonts' / 'simsun.ttc'
    book = fitz.open()
    for title, paragraphs in CHAPTERS:
        lines = [line for para in paragraphs for line in wrapped(para)]
        split = len(lines) // 2
        while lines[split][0] or lines[split - 1][1][-1] in '。！？':
            split -= 1
        sheets = (lines[:split], lines[split:])
        if spread:
            leaf = book.new_page(width=1240, height=877)
        for side, content in enumerate(sheets):
            tmp = fitz.open()
            page = tmp.new_page(width=620, height=877)
            page.insert_font(fontname='song', fontfile=str(font))

            def put(x, y, text, size):
                page.insert_text((x, y), text, fontname='song', fontsize=size)

            put(248, 48, TITLE, 14)
            if not side:
                put(163, 137, title, 30)
            for i, (indent, line) in enumerate(content):
                y = (118 if side else 200) + 34*i
                assert y < 803
                put(85 + indent*18, y, line, 18)
            put(304, 838, str(book.page_count*2-1+side if spread else book.page_count+1), 14)
            if text_layer and book.page_count+1 not in scan_pages:
                book.insert_pdf(tmp)
            else:
                if not spread:
                    leaf = book.new_page(width=620, height=877)
                offset = 620*side if spread else 0
                matrix = fitz.Matrix(1.65, 1.65).prerotate(-1.5 if side else 1.75) if skew else fitz.Matrix(2, 2)
                pix = page.get_pixmap(matrix=matrix, colorspace=fitz.csGRAY, alpha=False)
                leaf.insert_image(fitz.Rect(offset, 0, offset+620, 877), stream=pix.tobytes('jpeg', jpg_quality=58 if skew else 87))
            tmp.close()
    book.save(dest, garbage=4, deflate=True)
    book.close()
    with fitz.open(dest) as opened:
        assert len(opened) == (3 if spread else 6)
        assert all(bool(page.get_text().strip()) == (text_layer and page.number+1 not in scan_pages) for page in opened)
    return dest
