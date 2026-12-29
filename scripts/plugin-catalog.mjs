// Rebuild the trusted catalog only after reviewing all release assets.
// Deployment is a separate, explicit operation. This script never uploads.
import { readFile, writeFile } from 'node:fs/promises';
import { createHash } from 'node:crypto';
import { fileURLToPath } from 'node:url';
import { join } from 'node:path';

const project=fileURLToPath(new URL('..',import.meta.url));
const release=join(project,'plugin-packages','v1');
const metadata=[
  ['ai-assistant','AI 伴读','选中原文直接提问，按书保存对话。支持通用模型 API 和本机 CLI。','mjs'],
  ['vocab-notebook','生词本','划词收录、标记掌握，导出 Anki 或 Markdown。可搭配离线词库。','mjs'],
  ['z-library','Z-Library','在书架搜索书目、查看详情，导入可用的 PDF 或 EPUB。卸载保留已导入的书和阅读进度。','mjs'],
  ['film-terms','电影术语','收录电影研究常用词时，优先在本机匹配中文释义，无需 AI。','json','vocab-notebook'],
  ['reading-prompts','选段提问','为伴读增加梳理论证、举例、换个观点和对照术语四种提问。','json','ai-assistant']
];
const plugins=[];
for(const [id,name,description,ext,requires] of metadata){
  const version=['ai-assistant','z-library'].includes(id)?'1.1.0':'1.0.0';
  const file=id+'-'+version+'.'+ext;
  const blob=await readFile(join(release,file));
  if(blob.length===0 || blob.length>512*1024 || blob.includes(13))throw Error('Use UTF-8 and LF in '+file);
  if(ext==='json') JSON.parse(blob.toString('utf8'));
  plugins.push({id,name,description,version,file,requires,bytes:blob.length,sha256:createHash('sha256').update(blob).digest('hex')});
}
const index=JSON.stringify({schema:1,plugins},null,2)+'\n';
const published=join(release,'index.json'), pinned=join(project,'internal','plugins','index.json');
for(const path of [published,pinned]) {
  if(process.argv.includes('--check')){
    if((await readFile(path,'utf8')).replaceAll('\r\n','\n')!==index)throw Error('Package index mismatch. Review plug-ins and run node scripts/plugin-catalog.mjs');
  } else await writeFile(path,index);
}
console.log('幕间 plugin catalog · '+plugins.length+' checked packages');
