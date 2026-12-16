#!/usr/bin/env node
// Browser regressions for stale settings reads and session changes during key rotation.
// Run only against an isolated local smoke instance.
const {chromium}=require('playwright-core');
const assert=require('node:assert/strict');
const base=process.argv[2];
if(!base||!['127.0.0.1','localhost'].includes(new URL(base).hostname))throw Error('Usage: node scripts/verify-settings-races.cjs http://127.0.0.1:PORT');
const initialKey=process.env.PROXYFLOW_TEST_API_KEY||'local-sqlite-smoke';
const path='/api/settings';
const body=(settings,revision,newAPIKey)=>({revision,settings,newAPIKey});
(async()=>{
 const browser=await chromium.launch({executablePath:process.env.CHROME_BIN||'/usr/bin/google-chrome',headless:true,args:['--no-sandbox']});
 try{
  const page=await browser.newPage();const errors=[];page.on('pageerror',e=>errors.push(e.message));
  const get=async key=>(await page.request.get(base+path,{headers:{'X-API-Key':key}})).json();
  const save=async(key,data)=>page.request.put(base+path,{headers:{'X-API-Key':key,'Content-Type':'application/json'},data});
  await page.goto(base+'/settings');
  if(await page.getByPlaceholder('API_KEY').count()){await page.getByPlaceholder('API_KEY').fill(initialKey);await page.getByRole('button',{name:'进入控制台',exact:true}).click()}
  await page.getByLabel('代理端口',{exact:true}).waitFor();
  const original=(await get(initialKey)).data;
  // Hold an old GET, commit a newer PUT, then let the obsolete read finish.
  let releaseGet,startedGet,finishedGet;const getGate=new Promise(r=>releaseGet=r),getStarted=new Promise(r=>startedGet=r),getFinished=new Promise(r=>finishedGet=r);let held=false;
  await page.route('**/api/settings',async route=>{if(route.request().method()==='GET'&&!held){held=true;startedGet();await getGate;await route.fulfill({status:200,contentType:'application/json',body:JSON.stringify({success:true,data:original})});finishedGet();return}await route.continue()});
  await page.getByRole('button',{name:'重新加载',exact:true}).click();await getStarted;
  await page.getByLabel('代理端口',{exact:true}).fill('8380');const savedResponse=page.waitForResponse(r=>new URL(r.url()).pathname===path&&r.request().method()==='PUT');await page.getByRole('button',{name:'保存设置',exact:true}).click();assert.equal((await savedResponse).status(),200);
  const persisted=(await get(initialKey)).data;assert.equal(persisted.settings.proxyPort,'8380');assert.ok(persisted.revision>original.revision);
  assert.equal(await page.getByLabel('代理端口',{exact:true}).inputValue(),'8380');await page.getByText('有已保存设置等待重启生效',{exact:true}).waitFor();
  releaseGet();await getFinished;await page.waitForTimeout(100);assert.equal(await page.getByLabel('代理端口',{exact:true}).inputValue(),'8380');await page.getByText('有已保存设置等待重启生效',{exact:true}).waitFor();
  await page.unroute('**/api/settings');
  // Hold a successful credential rotation, explicitly log out, then allow it to commit.
  const logoutKey=initialKey+'-logout-race';let releaseLogout,startedLogout;const logoutGate=new Promise(r=>releaseLogout=r),logoutStarted=new Promise(r=>startedLogout=r);let heldLogout=false;
  await page.route('**/api/settings',async route=>{if(route.request().method()==='PUT'&&!heldLogout){heldLogout=true;startedLogout();await logoutGate}await route.continue()});
  await page.getByRole('checkbox',{name:/^更换管理密钥/}).check();await page.getByLabel('新管理密钥',{exact:true}).fill(logoutKey);const logoutSaved=page.waitForResponse(r=>new URL(r.url()).pathname===path&&r.request().method()==='PUT');await page.getByRole('button',{name:'保存设置',exact:true}).click();await logoutStarted;
  await page.getByRole('button',{name:/退出管理登录|退出登录/}).first().click();await page.getByPlaceholder('API_KEY').waitFor();assert.equal(await page.evaluate(()=>localStorage.getItem('pf_api_key')),null);
  releaseLogout();assert.equal((await logoutSaved).status(),200);await page.waitForTimeout(100);assert.equal(await page.evaluate(()=>localStorage.getItem('pf_api_key')),null);await page.getByPlaceholder('API_KEY').waitFor();assert.equal((await page.request.get(base+'/api/status',{headers:{'X-API-Key':logoutKey}})).status(),200);
  await page.unroute('**/api/settings');
  // Recover the isolated fixture and establish the initial session again.
  let current=(await get(logoutKey)).data;const restoreSettings={...current.settings,proxyPort:original.settings.proxyPort};const restored=await save(logoutKey,body(restoreSettings,current.revision,initialKey));assert.equal(restored.status(),200);
  await page.getByPlaceholder('API_KEY').fill(initialKey);await page.getByRole('button',{name:'进入控制台',exact:true}).click();await page.getByLabel('代理端口',{exact:true}).waitFor();
  // Navigating away keeps a valid in-flight save tied to the still-current session.
  const navigationKey=initialKey+'-navigation-race';let releaseNavigation,startedNavigation;const navigationGate=new Promise(r=>releaseNavigation=r),navigationStarted=new Promise(r=>startedNavigation=r);let heldNavigation=false;
  await page.route('**/api/settings',async route=>{if(route.request().method()==='PUT'&&!heldNavigation){heldNavigation=true;startedNavigation();await navigationGate}await route.continue()});
  await page.getByRole('checkbox',{name:/^更换管理密钥/}).check();await page.getByLabel('新管理密钥',{exact:true}).fill(navigationKey);const navigationSaved=page.waitForResponse(r=>new URL(r.url()).pathname===path&&r.request().method()==='PUT');await page.getByRole('button',{name:'保存设置',exact:true}).click();await navigationStarted;
  await page.getByRole('link',{name:'概览',exact:true}).click();await page.getByRole('heading',{name:'概览',exact:true}).waitFor();releaseNavigation();assert.equal((await navigationSaved).status(),200);await page.waitForFunction(key=>localStorage.getItem('pf_api_key')===key,navigationKey);assert.equal((await page.request.get(base+'/api/status',{headers:{'X-API-Key':navigationKey}})).status(),200);
  await page.unroute('**/api/settings');
  current=(await get(navigationKey)).data;const finalRestore=await save(navigationKey,body({...current.settings,proxyPort:original.settings.proxyPort},current.revision,initialKey));assert.equal(finalRestore.status(),200);
  await page.goto(base+'/settings');await page.getByPlaceholder('API_KEY').waitFor();await page.getByPlaceholder('API_KEY').fill(initialKey);await page.getByRole('button',{name:'进入控制台',exact:true}).click();await page.getByLabel('代理端口',{exact:true}).waitFor();
  assert.deepEqual(errors,[]);console.log(JSON.stringify({result:'PASS',checks:['late GET cannot overwrite saved settings/revision/restart marker','late key rotation cannot relogin after explicit logout','rotation completes after normal settings navigation','isolated settings and key restored']}));
 }finally{await browser.close()}
})().catch(e=>{console.error(e);process.exit(1)});
