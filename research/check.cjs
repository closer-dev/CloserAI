// End-to-end verification for a standalone, offline report. No API credentials.
const {chromium} = require('playwright')
const assert = require('node:assert/strict')
const path = require('node:path')
const {pathToFileURL} = require('node:url')

async function check(browser) {
  const page = await browser.newPage({offline: true, reducedMotion: 'reduce'})
  page.setDefaultTimeout(5000)
  const problems = []
  page.on('pageerror', err => problems.push(String(err)))
  page.on('request', req => {
    if (/^https?:/.test(req.url())) problems.push(req.url())
  })
  const target = process.argv[2] || path.join(__dirname, 'CloserAI-Review.html')
  await page.goto(pathToFileURL(target).href)
  await page.evaluate(() => document.fonts.ready)
  const read = sel => page.locator(sel).innerText()
  const number = async sel => Number((await read(sel)).replace(/[^0-9,]/g, '').replace(',', '.'))
  const shot = async name => {
    if (process.env.AUDIT_DIR) await page.screenshot({path: path.join(process.env.AUDIT_DIR, name+'.png')})
  }
  const input = JSON.parse(await page.locator('#data').textContent())
  assert.equal(input.cases.length, 50)
  assert.equal(input.competitors.length, 6)
  assert.equal(await page.locator('#map button').count(), 50)
  for (const width of [320,390,768,1024,1280,1440,1920]) {
    await page.setViewportSize({width,height:width < 400 ? 860 : 940})
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(()=>requestAnimationFrame(resolve))))
    const issues = await page.evaluate(() => {
      const bad = []
      if (document.documentElement.scrollWidth > innerWidth) bad.push('page')
      for (const el of document.querySelectorAll('h1,h2,h3,h4,p,button,.box,figure,.num,section,label,.nav')) {
        if (el.scrollWidth > el.clientWidth+2 && el.clientWidth) bad.push((el.id || el.outerHTML.slice(0,65)))
      }
      return bad
    })
    assert.deepEqual(issues, [], 'overflow at '+width+' '+JSON.stringify(issues))
    if (width === 390 || width === 1440) await shot('review-'+width)
  }
  await page.setViewportSize({width:1366,height:900})
  for (const n of [0,2,1]) {
    await page.locator('.choose').first().locator('button').nth(n).click()
    for (const state of ['pass','partial','fail']) {
      const count = input.cases.filter(q=>q.trials[n].grade===state).length
      assert.equal(await page.locator('#map .'+state).count(),count)
    }
    assert.equal(await page.locator('.choose [aria-pressed=true]').count(),2)
  }
  const hash = sel=>page.locator(sel).evaluate(el=>el.toDataURL())
  const before = await hash('#terrain')
  await page.locator('#angle').press('End')
  assert.notEqual(await hash('#terrain') === before,true)
  const point=await page.evaluate(()=>{
    const face=faces.at(-1), corners=face.polys[2]
    return {x:corners.reduce((s,p)=>s+p[0],0)/4,y:corners.reduce((s,p)=>s+p[1],0)/4,id:cases[face.i].id}
  })
  await page.locator('#terrain').click({position:{x:point.x,y:point.y}})
  assert.ok((await read('#caseNum')).startsWith(point.id))
  await page.keyboard.press('Escape')
  await page.locator('#map button').first().click()
  for (const q of input.cases) {
    assert.ok((await read('#caseNum')).startsWith(q.id))
    assert.equal(await read('#caseTitle'),q.question)
    assert.equal(await page.locator('#allAnswers .box').count(),3)
    assert.ok((await read('#gold')).includes(q.expected))
    assert.ok(!/NaN|undefined/.test(await read('#caseDialog')))
    if (q.id==='Q13') {
      await page.locator('#corpus summary').click()
      assert.match(await read('#evidence'),/349 рублей/)
      assert.match(await read('#evidence'),/14 календарных/)
      assert.match(await read('#allAnswers .box:last-child .refs'),/delivery.txt/)
    }
    if (q.id==='Q29') {
      assert.ok((await read('#history')).length > 5)
      await shot('review-case')
    }
    await page.keyboard.press('ArrowRight')
  }
  await page.locator('#prev').click()
  assert.match(await read('#caseNum'),/^Q50/)
  await page.locator('#close').click()
  for (const b of await page.locator('[data-case]').all()) {
    await b.click()
    assert.ok((await read('#caseNum')).startsWith(input.cases[Number(await b.getAttribute('data-case'))].id))
    await page.keyboard.press('Escape')
  }
  const speed = await hash('#speed')
  await page.locator('#speedMode button').last().click()
  assert.notEqual(await hash('#speed') === speed,true)
  await page.locator('#speedMode button').first().click()
  assert.equal(await hash('#speed') === speed,true)
  assert.equal(await page.locator('#pairs tr').count(),6)
  assert.equal(await page.locator('#load tr').count(),6)
  for (const [i,v] of input.competitors.entries()) {
    await page.locator('#vendors button').nth(i).click()
    assert.equal(await read('#vendor h3'),v.name)
    assert.deepEqual(await page.locator('#vendor a').evaluateAll(a=>a.map(e=>e.getAttribute('href'))),v.links.map(l=>l[1]))
  }
  await shot('review-vendor')
  const costs = '#costs tr:nth-child(5) td:nth-child(2)'
  assert.equal(await number('#total'),11940)
  assert.equal(await number(costs),879)
  for (const [key,total,fin] of [['Home',0,29],['End',930000,20525]]) {
    for(const input of await page.locator('#inputs input').all()) await input.press(key)
    assert.equal(await number('#total'),total)
    assert.equal(await number(costs),fin)
    assert.ok(!/NaN|undefined|Infinity/.test(await read('#money')))
  }
  await page.setViewportSize({width:320,height:800})
  for(const s of await page.locator('main details summary').all()) await s.click()
  await page.locator('#map button').nth(38).click()
  assert.ok(await page.locator('dialog').evaluate(el=>el.scrollWidth<=el.clientWidth+1))
  await page.keyboard.press('Escape')
  assert.deepEqual(await page.evaluate(()=>[...document.links].filter(a=>a.hash && a.getAttribute('href').startsWith('#') ?
    !document.getElementById(a.hash.slice(1)) : a.protocol!=='https:').map(a=>a.href)),[])
  assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth))
  assert.deepEqual(problems,[])
  console.log('Offline OK: 7 sizes, 50 dialogs, 3 runs, 2 charts, 6 vendors, 3 budgets.')
}

;(async ()=>{
  const browser = await chromium.launch({executablePath:process.env.PILOT_CHROMIUM})
  try {await check(browser)} finally {await browser.close()}
})().catch(err=>{console.error(err);process.exitCode=1})
