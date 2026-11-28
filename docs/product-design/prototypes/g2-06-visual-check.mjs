import {spawnSync} from 'node:child_process';
import {existsSync,mkdirSync,writeFileSync,rmSync,mkdtempSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join,dirname} from 'node:path';
import {fileURLToPath,pathToFileURL} from 'node:url';
const here=dirname(fileURLToPath(import.meta.url));
const candidates=[process.env.RELAYLOOM_BROWSER,'C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe','C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe'].filter(Boolean);
const browser=candidates.find(existsSync);if(!browser)throw Error('Set RELAYLOOM_BROWSER to a Chromium executable.');
const out=join(here,'g2-06-visual-evidence');mkdirSync(out,{recursive:true});
const html=pathToFileURL(join(here,'g2-06-visual-review.html')).href;
const run=(size,scene,extra)=>{const profile=mkdtempSync(join(tmpdir(),'relayloom-visual-'));try{return spawnSync(browser,['--headless=new','--disable-gpu','--no-first-run','--no-default-browser-check','--disable-background-networking','--disable-extensions','--window-size='+size,'--user-data-dir='+profile,...extra,html+'?scene='+scene+'&selftest=1'],{encoding:'utf8',timeout:30000,maxBuffer:8*1024*1024,windowsHide:true})}finally{try{rmSync(profile,{recursive:true,force:true})}catch{}}};
const result={browser,checks:[],screenshots:[]};
for(const size of ['1280,800','1100,800','900,720','800,700']){
 const r=run(size,'configs',['--dump-dom']);
 const m=r.stdout?.match(/<pre id="selftest-result"[^>]*>([\s\S]*?)<\/pre>/);
 try{const data=JSON.parse(m[1].replaceAll('&amp;','&').replaceAll('&lt;','<').replaceAll('&gt;','>'));const failures=data.report.filter(x=>x.error||!x.title||x.overflow||x.bad.length);result.checks.push({requested:size,status:failures.length?'FAIL':'PASS',...data,failures});console.log(size,data.count,'scenes',failures.length,'failures',JSON.stringify(failures));}catch{result.checks.push({requested:size,status:'BLOCKED',exit:r.status,error:r.error?.message,stderr:r.stderr?.slice(-2000),stdout:r.stdout?.slice(-300)});console.log(size,'BLOCKED',r.status,r.error?.message,r.stderr?.slice(-500))}
}
for(const [size,scene] of [['1280,800','configs'],['1280,800','config'],['1280,800','nodes'],['1280,800','diagnostic'],['1280,800','components'],['800,700','picker']]){const path=join(out,scene+'-'+size.replace(',','x')+'.png');const r=run(size,scene,['--screenshot='+path]);const ok=existsSync(path)&&r.status===0;result.screenshots.push({scene,size,file:path,status:ok?'PASS':'BLOCKED',exit:r.status});console.log('screenshot',scene,ok)}
writeFileSync(join(out,'render-check.json'),JSON.stringify(result,null,2));console.log('complete',result.checks.map(x=>x.status).join(','));
