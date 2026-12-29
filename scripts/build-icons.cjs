// Rasterize the same responsive SVG the reader displays. Only needed after
// changing the mark. Playwright Core drives the system's headless Edge.
const {chromium} = require(process.argv[2] || 'playwright-core');
const {readFile, writeFile} = require('node:fs/promises');
const {join} = require('node:path');

const root = join(__dirname, '..');
const sizes = [16, 20, 24, 32, 40, 48, 64, 96, 128, 256];

function packICO(images) {
  const header = Buffer.alloc(6 + images.length * 16);
  header.writeUInt16LE(1, 2);
  header.writeUInt16LE(images.length, 4);
  let offset = header.length;
  images.forEach((png, i) => {
    const entry = 6 + i * 16;
    header[entry] = header[entry + 1] = sizes[i] === 256 ? 0 : sizes[i];
    header.writeUInt16LE(1, entry + 4);
    header.writeUInt16LE(32, entry + 6);
    header.writeUInt32LE(png.length, entry + 8);
    header.writeUInt32LE(offset, entry + 12);
    offset += png.length;
  });
  return Buffer.concat([header, ...images]);
}

async function build() {
  const source = await readFile(join(root, 'web/icons/mujian.svg'), 'utf8');
  const browser = await chromium.launch({channel:'msedge', headless:true});
  try {
    const page = await browser.newPage();
    for (const working of [false, true]) {
      const frames = await page.evaluate(async ({source, sizes, working}) => {
        const svg = new DOMParser().parseFromString(source, 'image/svg+xml').documentElement;
        svg.classList.toggle('working', working);
        const frames = [];
        for (const size of sizes) {
          svg.setAttribute('width', size);
          svg.setAttribute('height', size);
          const img = new Image();
          img.src = 'data:image/svg+xml;charset=utf-8,' + encodeURIComponent(svg.outerHTML);
          await img.decode();
          const canvas = document.createElement('canvas');
          canvas.width = canvas.height = size;
          canvas.getContext('2d').drawImage(img, 0, 0);
          frames.push(canvas.toDataURL('image/png').split(',')[1]);
        }
        return frames;
      }, {source, sizes, working});
      const ico = packICO(frames.map(data => Buffer.from(data, 'base64')));
      await writeFile(join(root, 'assets', working ? 'mujian_working.ico' : 'mujian.ico'), ico);
    }
  } finally {
    await browser.close();
  }
}
build().catch(err => {console.error(err); process.exitCode = 1;});
