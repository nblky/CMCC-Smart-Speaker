// SPDX-License-Identifier: GPL-2.0-only
// Browser regression for the built remote. No live speaker or LAN requests.
const {chromium} = require('playwright-core')
const {strict: assert} = require('node:assert')
const path = require('node:path')
const dir = path.resolve(__dirname, '../app/speaker-ui/dist')
const screenshots = process.argv[2]

async function run(browser, width) {
  const page = await browser.newPage({viewport: {width, height: width < 500 ? 780 : 740}, locale:'zh-CN'})
  const errors = [], writes = []
  let audio = {level:33, percent:33, micMuted:false, mediaMuted:false, step:4}
  let runtime = {version:'0.1.6',kernel:'7.3.10-cmcc-s1-trial',firmware:'2026.12.2-dev-s1rust.13',
    totalKiB:224000,availableKiB:74608,kwsAnonKiB:24508,voicePhase:'idle'}
  let rejectWrite = false, micFault = false
  const example = require('../docs/s1-rust/openapi.json').paths['/api/v1/audio/events'].get.responses[200].content['application/json'].example
  let history = example, reads = 0
  page.on('pageerror', e => errors.push(e.message))
  await page.route('**/*', async route => {
    const request = route.request(), url = new URL(request.url())
    assert.equal(url.origin, 'http://speaker.test')
    if (url.pathname.startsWith('/remote/')) {
      const file = url.pathname.slice(8) || 'index.html'
      assert.ok(['index.html','app.js','style.css','speaker.svg'].includes(file))
      return route.fulfill({path:path.join(dir,file),headers:{'Content-Security-Policy':"default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'"}})
    }
    if (url.pathname === '/api/session') return route.fulfill({json:{admin:true,auth:'off',manageLogin:true}})
    if (url.pathname === '/api/voice') return route.fulfill({json:{wakeWord:'测试词', wakeEngine:{name:'sherpa-onnx',model:'Zipformer zh-en 3M'}, arrayReady:true, wakeAvailable:true}})
    if (url.pathname === '/api/v1/device/runtime') {
      assert.equal(request.method(),'GET')
      return runtime ? route.fulfill({json:runtime}) : route.fulfill({status:503,json:{error:'runtime_unavailable'}})
    }
    if (url.pathname === '/api/v1/audio/events') {
      assert.equal(request.method(),'GET')
      reads++
      return typeof history === 'number' ? route.fulfill({status:history, json:{}}) : route.fulfill({json:history})
    }
    if (request.method() === 'PUT') {
      assert.equal(request.headers()['x-cmcc-request'],'1')
      assert.equal(request.headers().origin, url.origin)
      const data = request.postDataJSON()
      writes.push(data)
      if (rejectWrite) return route.fulfill({status:503,json:{error:'offline'}})
      if (url.pathname.endsWith('/volume')) {
        audio.percent = data.percent || audio.percent
        audio.mediaMuted = data.percent === 0
        audio.step = Math.max(1,Math.round(audio.percent*12/100))
      } else if (url.pathname === '/api/v1/audio/microphone') {
        assert.deepEqual(Object.keys(data),['muted'])
        assert.equal(typeof data.muted,'boolean')
        if (micFault === 'deny') return route.fulfill({status:403,json:{}})
        audio.micMuted = data.muted
        if (micFault === 'pending') audio.micPending = true
        else delete audio.micPending
        runtime = {...runtime,voicePhase:data.muted?'muted':'idle',kwsAnonKiB:data.muted?null:24508}
        if (micFault) return route.fulfill({status:503,json:{}})
      } else {
        assert.ok(url.pathname.endsWith('/mute'))
        audio.mediaMuted = data.muted
      }
      audio.level = audio.mediaMuted ? 0 : audio.percent
    } else assert.equal(url.pathname,'/api/v1/audio')
    await route.fulfill({json:audio})
  })
  await page.goto('http://speaker.test/remote/')
  await page.getByText('待唤醒').waitFor({timeout:4000})
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth),width)
  assert.ok(await page.locator('img').evaluate(img=>img.naturalWidth>0))
  if (screenshots) await page.screenshot({path:path.join(screenshots,`remote-${width}.png`),fullPage:true})
  const slider = page.getByRole('slider')
  const rect = await slider.boundingBox()
  await page.mouse.move(rect.x+rect.width/3,rect.y+20)
  await page.mouse.down()
  await page.mouse.move(rect.x+rect.width*.65,rect.y+20,{steps:10})
  assert.equal(writes.length,0)
  await page.mouse.up()
  await page.waitForFunction(()=>document.querySelector('input').value>60 && !document.querySelector('input').disabled)
  assert.equal(writes.length,1)
  assert.equal(writes[0].percent,audio.level)
  const before=audio.level
  await page.locator('.mute').click()
  await page.locator('.mute[aria-pressed=true]').waitFor()
  assert.equal(await slider.inputValue(),'0')
  await page.locator('.mute').click()
  await page.locator('.mute[aria-pressed=false]').waitFor()
  assert.equal(await slider.inputValue(),String(before))
  rejectWrite=true
  await page.getByLabel('增大音量').click()
  await page.getByRole('alert').waitFor()
  assert.ok(await slider.isDisabled())
  await page.getByText('刷新',{exact:true}).click()
  await page.getByRole('alert').waitFor({state:'hidden'})
  assert.equal(await slider.inputValue(),String(before))
  assert.equal(writes.length,4)
  rejectWrite=false
  for (const [key, expected] of [['ArrowLeft',before-1],['ArrowRight',before],['Home',0]]) {
    const count = writes.length
    await slider.press(key)
    await page.waitForFunction(n => {
      const input = document.querySelector('#level')
      return !input.disabled && input.valueAsNumber === n
    }, expected, {timeout:4000})
    assert.deepEqual(writes.slice(count),[{percent:expected}])
  }
  await page.locator('.mute[aria-pressed=true]').click()
  await page.locator('.mute[aria-pressed=false]').waitFor()
  assert.equal(await slider.inputValue(),String(before))
  assert.equal(writes.length,8)
  await page.getByRole('link',{name:'语音',exact:true}).click()
  await page.getByText('23.9 MiB',{exact:true}).waitFor({timeout:4000})
  const refresh=page.getByRole('button',{name:'刷新'})
  await page.waitForFunction(()=>!document.querySelector('.section-title button').disabled)
  assert.equal(await page.locator('.amount strong').innerText(),'72.9')
  assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth),width)
  if (screenshots) await page.screenshot({path:path.join(screenshots,`voice-${width}.png`),fullPage:true})
  assert.equal(reads,0)
  await page.getByRole('button',{name:'查看记录'}).click()
  const historyPanel = page.locator('#events')
  await historyPanel.getByText('写入失败').waitFor({timeout:4000})
  assert.equal(await historyPanel.locator('li').count(),4)
  assert.match(await historyPanel.locator('li').first().innerText(),/音量加键[\s\S]*125 ms[\s\S]*33% → 42%/)
  assert.match(await historyPanel.locator('li').last().innerText(),/正在播报/)
  assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth),width)
  if (screenshots) await page.screenshot({path:path.join(screenshots,`events-${width}.png`),fullPage:true})
  await refresh.click()
  await page.waitForFunction(()=>!document.querySelector('.section-title button').disabled)
  assert.equal(reads,1)
  const update = page.getByRole('button',{name:'更新记录'})
  for (const [result,message] of [[403,'请通过 USB'],[503,'暂时无法'],
        [{events:Array(33).fill(example.events[0]),truncated:true},'暂时无法'],
        [{events:[{...example.events[1],after:90}],truncated:false},'暂时无法'],
        [{events:[],truncated:false},'还没有记录']]) {
    history = result
    await update.click()
    await historyPanel.getByText(message).waitFor({timeout:4000})
    assert.equal(await historyPanel.locator('li').count(),0)
  }
  history = {events:['esphome','sendspin','tr-volume'].map(source=>({...example.events[2],source})),truncated:false}
  await update.click()
  for (const label of ['ESPHome','Sendspin','本地音量工具']) {
    await historyPanel.getByText(label,{exact:true}).waitFor({timeout:4000})
  }
  assert.equal(await historyPanel.locator('li').count(),3)
  assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth),width)
  if (screenshots) await page.screenshot({path:path.join(screenshots,`sources-${width}.png`),fullPage:true})
  history = {events:Array(32).fill(example.events[3]),truncated:true}
  await update.click()
  await historyPanel.getByText('更早的记录已覆盖。').waitFor({timeout:4000})
  assert.equal(await historyPanel.locator('li').count(),32)
  await page.getByRole('button',{name:'收起记录'}).click()
  assert.equal(await historyPanel.count(),0)
  assert.equal(writes.length,8)
  console.log(`PASS events ${width}px, manual reads, bounded trace, errors cleared, no writes`)
  runtime.availableKiB=101908
  const closeMic = page.getByRole('button',{name:'关闭麦克风'})
  const openMic = page.getByRole('button',{name:'开启麦克风'})
  const retryMute = page.getByRole('button',{name:'重新静音'})
  await closeMic.click()
  await page.getByText('已暂停',{exact:true}).waitFor({timeout:4000})
  assert.equal(await page.locator('.amount strong').innerText(),'99.5')
  assert.equal(await page.locator('.assistant h3').innerText(),'麦克风已关闭')
  if (screenshots) await page.screenshot({path:path.join(screenshots,`muted-${width}.png`),fullPage:true})
  page.once('dialog',dialog=>dialog.dismiss())
  await openMic.click()
  assert.deepEqual(writes.slice(8),[{muted:true}])
  page.once('dialog',dialog=>dialog.accept())
  await openMic.click()
  await page.getByText('待唤醒',{exact:true}).waitFor({timeout:4000})
  micFault='deny'
  await closeMic.click()
  await page.getByText('请通过 USB').waitFor({timeout:4000})
  micFault='pending'
  await closeMic.click()
  await page.getByText('硬件静音待确认').waitFor({timeout:4000})
  assert.equal(await openMic.count(),0)
  if (screenshots) await page.screenshot({path:path.join(screenshots,`mic-pending-${width}.png`),fullPage:true})
  micFault=false
  await retryMute.click()
  await page.getByText('麦克风已关闭',{exact:true}).waitFor({timeout:4000})
  micFault='lost-ack'
  page.once('dialog',dialog=>dialog.accept())
  await openMic.click()
  await page.getByText('操作未确认').waitFor({timeout:4000})
  await page.getByText('待唤醒',{exact:true}).waitFor({timeout:4000})
  assert.equal(audio.level,before)
  assert.deepEqual(writes.slice(8),[true,false,true,true,true,false].map(muted=>({muted})))
  runtime={...runtime,voicePhase:'idle',kwsAnonKiB:null}
  await refresh.click()
  await page.getByText('唤醒未就绪').waitFor({timeout:4000})
  runtime.availableKiB=runtime.totalKiB+1
  await refresh.click()
  await page.getByText('暂时无法读取系统状态').waitFor({timeout:4000})
  runtime=null
  await refresh.click()
  await page.getByText('暂时无法读取系统状态').waitFor({timeout:4000})
  assert.equal(await page.locator('.amount').count(),0)
  await page.getByRole('link',{name:'遥控器'}).click()
  await page.getByText('状态未知').waitFor({timeout:4000})
  assert.ok(await slider.isEnabled())
  assert.equal(writes.length,14)
  console.log(`PASS voice ${width}px, mic gate, memory snapshot, no stale metrics or extra writes`)
  assert.deepEqual(errors,[])
  console.log(`PASS ${width}px, single drag commit, mute/restore, failed PUT not replayed, keyboard`)
  await page.close()
}

async function management(browser,width) {
  const page=await browser.newPage({viewport:{width,height:780},locale:'zh-CN'})
  page.setDefaultTimeout(4500)
  const errors=[],writes=[]
  page.on('pageerror',e=>errors.push(e.message))
  let admin=false, enabled=false
  const id='a'.repeat(64)
  await page.route('**/*',async route=>{
    const req=route.request(),url=new URL(req.url())
    assert.equal(url.origin,'http://speaker.test')
    if(url.pathname.startsWith('/remote/')) return route.fulfill({path:path.join(dir,url.pathname.slice(8)||'index.html')})
    const name=url.pathname.slice(5)
    if(req.method()==='POST'){
      assert.equal(req.headers()['x-cmcc-request'],'1')
      writes.push(name)
    }
    if(name==='login'){admin=true;return route.fulfill({json:true})}
    if(name==='session')return route.fulfill({json:{admin,auth:enabled?'wifi':'off',auth_kind:'pin',manageLogin:true,logged_in:admin}})
    assert.ok(admin)
    if(name==='security')return route.fulfill({json:{editable:true}})
    if(name==='set-auth'){
      const payload=req.postDataJSON()
      assert.equal(payload.name,'wifi')
      assert.equal(payload.password,'00001234')
      enabled=true
      return route.fulfill({json:true})
    }
    if(name==='firmware-status')return route.fulfill({json:{kernel:'test',bootMode:'nand',upgrade:{installReady:true,stageFreeBytes:86000000}}})
    if(name==='receiver-settings')return route.fulfill({json:{}})
    if(name==='firmware-stage') {
      assert.equal(req.headers()['content-type'],'application/octet-stream')
      return route.fulfill({json:{id,installReady:true,package:{format:'cmcc-s1-sysupgrade-v3',model:'CMCC-S1',version:'test'}}})
    }
    if(name==='firmware-install') {
      assert.deepEqual(req.postDataJSON(),{id})
      return route.fulfill({status:202,json:true})
    }
    errors.push(name)
    await route.abort()
  })
  await page.goto('http://speaker.test/remote/#security')
  const click=text=>page.getByRole('button',{name:text,exact:true}).click()
  await page.locator('.login input').fill('090909')
  await click('登录')
  const pins=page.locator('fieldset input[type=password]')
  await pins.first().fill('00001234')
  await pins.last().fill('00001235')
  await click('保存 PIN')
  await page.getByRole('alert').waitFor()
  assert.deepEqual(writes,['login'])
  await pins.last().fill('00001234')
  await click('保存 PIN')
  await page.getByText('已启用',{exact:true}).waitFor()
  await page.getByRole('link',{name:'返回设置'}).click()
  await page.getByRole('link',{name:'系统与升级'}).click()
  const select=()=>page.locator('input[type=file]').setInputFiles({name:'test.tar.gz',mimeType:'application/gzip',buffer:Buffer.from('fixture')})
  await select()
  await click('上传并校验')
  await page.getByText('确认安装并重启').waitFor()
  await select()
  assert.equal(await page.getByText('确认安装并重启').count(),0)
  await click('上传并校验')
  page.once('dialog',d=>d.dismiss())
  await click('确认安装并重启')
  assert.ok(!writes.includes('firmware-install'))
  page.once('dialog',d=>d.accept())
  await click('确认安装并重启')
  await page.getByText('重新连接',{exact:true}).waitFor()
  assert.deepEqual(writes,['login','set-auth','receiver-settings','firmware-stage','firmware-stage','firmware-install'])
  assert.deepEqual(errors,[])
  console.log('PASS management '+width+'px, PIN, new file invalidation, cancel and one-shot upgrade confirmation')
  await page.close()
}

;(async()=>{
  const browser = await chromium.launch({executablePath:process.env.CHROME,headless:true})
  try { for (const width of [1100,360]) {await run(browser,width);await management(browser,width)} }
  finally { await browser.close() }
})().catch(e=>{console.error(e);process.exitCode=1})
