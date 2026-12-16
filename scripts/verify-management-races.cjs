#!/usr/bin/env node
// Controlled delayed API responses exercise real built React state, filters and pagination.
const {chromium}=require('playwright-core');
const http=require('node:http');const fs=require('node:fs');const path=require('node:path');const assert=require('node:assert/strict');
const root=path.resolve(__dirname,'../web/dist');
const server=http.createServer((req,res)=>{let name=path.join(root,req.url.split('?')[0]);if(!fs.existsSync(name)||fs.statSync(name).isDirectory())name=path.join(root,'index.html');res.writeHead(200,{'Content-Type':{'.html':'text/html','.js':'text/javascript','.css':'text/css'}[path.extname(name)]||'application/octet-stream'});fs.createReadStream(name).pipe(res)});
(async()=>{
 await new Promise(r=>server.listen(0,'127.0.0.1',r));const browser=await chromium.launch({executablePath:process.env.CHROME_BIN||'/usr/bin/google-chrome',headless:true,args:['--no-sandbox']});
 const checks=[];
 try{for(const action of ['delete','restore']){for(const change of ['state','search','page']){
 const page=await browser.newPage();const errors=[];page.on('pageerror',e=>errors.push(e.message));
 const fixture=Array.from({length:140},(_,i)=>({state:i<70?'active':'deleted',url:'http://row-'+String(i).padStart(3,'0')+'.example:80',host:'row-'+i+'.example:80',scheme:'http',type:'http',source:'manual:default',sourceType:'local'}));
 let release,started;const held=new Promise(r=>release=r);const requested=new Promise(r=>started=r);const requests=[];
 await page.route('**/api/**',async route=>{const u=new URL(route.request().url());let data;
 if(u.pathname==='/api/status')data={storage:'sqlite',database:'/tmp/fixture.db',writable_sources:['manual:default'],sources:['manual:default'],pool_size:70,geo_cached:0,check_url:'http://check.local'};
 else if(u.pathname==='/api/check-all/status')data={running:false,total:0,done:0,valid:0,invalid:0,skipped:0,startedAt:0};
 else if(u.pathname==='/api/proxies/'+action){started();await held;const targets=JSON.parse(route.request().postData()).proxies;for(const row of fixture){if(targets.includes(row.url))row.state=action==='delete'?'deleted':'active'};data={};}
 else if(u.pathname==='/api/proxies'){const state=u.searchParams.get('state')||'active',q=u.searchParams.get('q')||'',number=Number(u.searchParams.get('page')||1);requests.push({state,q,page:number});const rows=fixture.filter(row=>row.state===state&&row.url.includes(q));const current=Math.min(number,Math.max(1,Math.ceil(rows.length/20)));data={total:rows.length,poolTotal:fixture.filter(r=>r.state==='active').length,count:rows.slice((current-1)*20,current*20).length,page:current,pageSize:20,totalPages:Math.ceil(rows.length/20),proxies:rows.slice((current-1)*20,current*20),counts:{},unknown:70,sources:['manual:default']};}
 else throw Error('unexpected '+u.pathname);
 await route.fulfill({status:200,contentType:'application/json',body:JSON.stringify({success:true,data})});
 });
 await page.goto('http://127.0.0.1:'+server.address().port+'/proxies');await page.locator('.proxy-row').first().waitFor();
 if(action==='restore'){await page.getByLabel('按持久状态筛选').selectOption('deleted');await page.waitForResponse(r=>r.url().includes('state=deleted'));await page.locator('.proxy-row').first().waitFor()}
 await page.getByRole('checkbox',{name:/^选择代理/}).first().check();await page.getByRole('button',{name:action==='delete'?'移除所选':'恢复所选',exact:true}).click();await requested;
 if(change==='state'){await page.getByLabel('按持久状态筛选').selectOption(action==='delete'?'deleted':'active');await page.waitForResponse(r=>r.url().includes('state='+(action==='delete'?'deleted':'active')))}
 if(change==='search'){await page.getByLabel('搜索代理').fill('row-0');await page.waitForResponse(r=>r.url().includes('q=row-0'))}
 if(change==='page'){await page.getByRole('button',{name:'下一页',exact:true}).click();await page.getByText('第 2 / 4 页',{exact:true}).waitFor()}
 await page.locator('.proxy-row').first().waitFor();const expected={...requests.at(-1)};const refresh=page.waitForResponse(r=>new URL(r.url()).pathname==='/api/proxies');release();await refresh;await page.locator('.proxy-row').first().waitFor();
 assert.deepEqual(requests.at(-1),expected,action+'/'+change+' used captured old filter');
 const rendered=await page.locator('.proxy-row-address').allTextContents();const wanted=fixture.filter(r=>r.state===expected.state&&r.url.includes(expected.q)).slice((expected.page-1)*20,expected.page*20).map(r=>r.url);assert.deepEqual(rendered,wanted);assert.deepEqual(errors,[]);checks.push(action+'/'+change);await page.close();
 }}}
 finally{await browser.close();server.close()}
 console.log(JSON.stringify({result:'PASS',checks}));
})().catch(e=>{console.error(e);server.close();process.exitCode=1});
