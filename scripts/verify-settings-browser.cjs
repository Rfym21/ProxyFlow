#!/usr/bin/env node
// Uses an isolated smoke --serve instance; never use a production URL.
const {chromium}=require('playwright-core');const assert=require('node:assert/strict');const fs=require('node:fs');const path=require('node:path');
const base=process.argv[2],out=process.argv[3];if(!base||!out)throw Error('Usage: node scripts/verify-settings-browser.cjs local-url temporary-output');assert.ok(['127.0.0.1','localhost'].includes(new URL(base).hostname));fs.mkdirSync(out,{recursive:true});
const initialKey=process.env.PROXYFLOW_TEST_API_KEY||'local-sqlite-smoke';
(async()=>{
 const browser=await chromium.launch({executablePath:process.env.CHROME_BIN||'/usr/bin/google-chrome',headless:true,args:['--no-sandbox']});
 try{const page=await browser.newPage({viewport:{width:1440,height:1000}});const errors=[];page.on('pageerror',e=>errors.push(e.message));
 await page.goto(base+'/settings');await page.getByPlaceholder('API_KEY').fill(initialKey);await page.getByRole('button',{name:'进入控制台',exact:true}).click();await page.getByLabel('代理端口',{exact:true}).waitFor();
 const settings=await (await page.request.get(base+'/api/settings',{headers:{'X-API-Key':initialKey}})).json();assert.equal(settings.data.settings.apiKey,undefined);assert.equal(settings.data.settings.authPassword,undefined);
 const saved=page.waitForResponse(r=>new URL(r.url()).pathname==='/api/settings'&&r.request().method()==='PUT');
 await page.getByLabel('总空闲连接上限',{exact:true}).fill('0');await page.getByRole('checkbox',{name:'访问日志',exact:true}).uncheck();await page.getByRole('button',{name:'保存设置',exact:true}).click();assert.equal((await saved).status(),200);await page.getByText('有已保存设置等待重启生效',{exact:true}).waitFor();
 await page.reload();await page.getByLabel('总空闲连接上限',{exact:true}).waitFor();assert.equal(await page.getByLabel('总空闲连接上限',{exact:true}).inputValue(),'0');assert.equal(await page.getByRole('checkbox',{name:'访问日志',exact:true}).isChecked(),false);
 await page.screenshot({path:path.join(out,'settings-desktop.png'),fullPage:true});await page.setViewportSize({width:390,height:844});const dimensions=await page.evaluate(()=>({width:innerWidth,scrollWidth:document.documentElement.scrollWidth}));assert.equal(dimensions.width,dimensions.scrollWidth);await page.screenshot({path:path.join(out,'settings-phone.png'),fullPage:true});
 await page.getByRole('checkbox',{name:/^更换管理密钥/}).check();
 await page.getByLabel('新管理密钥',{exact:true}).fill('管理密钥');
 const rejected=page.waitForResponse(r=>new URL(r.url()).pathname==='/api/settings'&&r.request().method()==='PUT');
 await page.getByRole('button',{name:'保存设置',exact:true}).click();assert.equal((await rejected).status(),400);
 await page.getByRole('alert').waitFor();assert.equal(await page.evaluate(()=>localStorage.getItem('pf_api_key')),initialKey);
 assert.equal((await page.request.get(base+'/api/status',{headers:{'X-API-Key':initialKey}})).status(),200);
 const newKey=initialKey+'-browser-rotation';await page.getByLabel('新管理密钥',{exact:true}).fill(newKey);await page.getByRole('button',{name:'保存设置',exact:true}).click();
 await page.waitForFunction(key=>localStorage.getItem('pf_api_key')===key,newKey);await page.getByLabel('总空闲连接上限',{exact:true}).waitFor();
 assert.equal((await page.request.get(base+'/api/status',{headers:{'X-API-Key':initialKey}})).status(),401);assert.equal((await page.request.get(base+'/api/status',{headers:{'X-API-Key':newKey}})).status(),200);
 await page.getByRole('link',{name:'代理管理',exact:true}).click();await page.locator('.proxy-row').first().waitFor();await page.getByRole('button',{name:'下一页',exact:true}).click();await page.getByText('第 2 / 126 页',{exact:true}).waitFor();
 assert.deepEqual(errors,[]);
 // Restore this isolated fixture's key and values so the user can reuse its preview.
 const current=await (await page.request.get(base+'/api/settings',{headers:{'X-API-Key':newKey}})).json();const restored=await page.request.put(base+'/api/settings',{headers:{'X-API-Key':newKey},data:{revision:current.data.revision,settings:{maxIdleConns:settings.data.settings.maxIdleConns,accessLog:settings.data.settings.accessLog},newAPIKey:initialKey}});assert.equal(restored.status(),200);
 // This page still holds the revoked key. A polling request must return it to
 // login and remove the mounted pollers, rather than leaving an endless 401 loop.
 await page.getByRole('link',{name:'概览',exact:true}).click();await page.getByPlaceholder('API_KEY').waitFor();
 let afterLoginUnauthorized=0;page.on('response',r=>{if(r.status()===401)afterLoginUnauthorized++});
 await page.waitForTimeout(4500);assert.equal(afterLoginUnauthorized,0,'revoked session continued polling');
 await page.getByPlaceholder('API_KEY').fill(initialKey);await page.getByRole('button',{name:'进入控制台',exact:true}).click();await page.getByRole('link',{name:'设置',exact:true}).waitFor();
 console.log(JSON.stringify({result:'PASS',checks:['settings redaction','false/zero save and reload','restart-required marker','desktop/phone layout','invalid header key rejected without losing login','key rotation updates browser token','old token 401','new token pagination','revoked session exits polling to login','restore isolated preview'],phone:dimensions,pageErrors:errors}));
 }finally{await browser.close()}
})().catch(e=>{console.error(e);process.exit(1)});
