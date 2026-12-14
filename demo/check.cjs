const {chromium}=require('playwright'),assert=require('node:assert/strict'),path=require('node:path');
(async()=>{
 const browser=await chromium.launch({executablePath:process.env.PILOT_CHROMIUM});
 try{
 const pg=await browser.newPage({offline:true});
 const errors=[];
 pg.on('pageerror',e=>{errors.push(e.message); console.log(e.message.slice(0,200))});
 pg.on('console',e=>{if(e.type()==='error')console.log(e.text().slice(0,160))});
 pg.on("request",r=>{if(r.url().startsWith("http"))errors.push(r.url())});
 pg.setDefaultTimeout(4000);
 await pg.goto('file://'+path.resolve('demo/CloserAI.html'));
 await pg.evaluate(()=>document.fonts.ready);
 await pg.waitForFunction(()=>document.querySelector('#dbstate').textContent.includes('локально'));
 for (const [width,height] of [[1920,1080],[1440,900],[1536,864],[1366,768],[1280,720],[1024,768],[390,844]]){
  await pg.setViewportSize({width,height});
  for(let n=0;n<5;n++){
   await pg.locator('#tabs button').nth(n).click();
   await pg.waitForTimeout(width===1440||width===390?380:65);
   const layout=await pg.evaluate(()=>[document.documentElement.scrollWidth,document.documentElement.scrollHeight]);
   console.log(width,n,layout);
   if(width===1440||width===390||layout[1]>height) await pg.screenshot({path:'tmp/showcase/page-'+width+'-'+n+'.png',fullPage:true});
   if(layout[0]>width+1||width>900&&layout[1]>height+2) errors.push('overflow '+width+' '+n)
  }
 }
 await pg.setViewportSize({width:1280,height:720});
 await pg.keyboard.press('Home');await pg.keyboard.press('ArrowRight');
 await pg.locator('#topics button').nth(2).click(); assert.match(await pg.innerText('#answer'),/специалиста/);
 await pg.click('#next'); assert.match(await pg.innerText('#result'),/SV-851/);
 await pg.click('#change');assert.match(await pg.innerText('#result'),/Доставлен/);
 await pg.locator('#customers button').nth(1).click();assert.match(await pg.innerText('#result'),/SV-852/);
 await pg.locator('#customers button').nth(2).click();assert.doesNotMatch(await pg.innerText('#result'),/SV-/);
 await pg.click('#query');assert.match(await pg.innerText('dialog'),/853/);await pg.keyboard.press('Escape');
 await pg.click('#reset');assert.match(await pg.innerText('#result'),/Передан/);
 await pg.click('#next');
 for(let i=0;i<6;i++)await pg.locator('#checks button').nth(i).click();
 assert.match(await pg.innerText('#checkanswer'),/недоступен/);
 await pg.click('#next');assert.equal(await pg.locator('.plot button').count(),50);assert.equal(await pg.locator('.plot .fail').count(),1);
 await pg.locator('#compare button').first().click();assert.equal(await pg.locator('.plot .fail').count(),7);
 await pg.locator('#plot button').nth(6).click();assert.match(await pg.innerText('dialog'),/Трек-номер/);await pg.keyboard.press('Escape');
 await pg.click('#method');assert.match(await pg.innerText('dialog'),/30\/32/);await pg.keyboard.press('Escape');
 assert.deepEqual(errors,[]); console.log('Offline demo OK')
 }finally{await browser.close()}
})().catch(err=>{console.error(err);process.exit(1)})
