// SPDX-License-Identifier: GPL-2.0-only
// Bundle a local-only interactive preview. Never include the mock in dist/.
import {mkdir, readFile, writeFile} from 'node:fs/promises'
import {fileURLToPath, pathToFileURL} from 'node:url'
const [firmware = '2026.12.2-dev-s1rust.17', kernel = '7.3.10-cmcc-s1', version = '0.1.7', destination] = process.argv.slice(2)
if (![firmware, kernel, version].every(value => /^[a-zA-Z0-9._+-]{1,96}$/.test(value))) {
  throw new Error('Invalid S1 preview version')
}
const output = destination ? pathToFileURL(destination) : new URL('../out/cmcc-s1/speaker-os/preview.html', import.meta.url)
const dist = new URL('../app/speaker-ui/dist/', import.meta.url)
const asset = (name, encoding='utf8') => readFile(new URL(name, dist), encoding)
const [html, js, css, image] = await Promise.all([
  asset('index.html'), asset('app.js'), asset('style.css'), asset('speaker.svg','base64'),
])
const demo = `
(() => {
  const audio = {level:33,percent:33,step:4,mediaMuted:false,micMuted:false}
  const info = ${JSON.stringify({version, firmware, kernel, totalKiB:224000})}
  const t = Date.now()
  const events = [{atMs:t-5100,phase:'speaking'},
    {atMs:t-4300,source:'sserverd',before:24,after:24,failed:true},
    {atMs:t-4000,source:'esphome',before:24,after:28,failed:false},
    {atMs:t-3700,source:'sendspin',before:28,after:24,failed:false},
    {atMs:t-3200,phase:'idle'},
    {atMs:t-2100,source:'key-115',before:24,after:33,heldMs:108,failed:false}]
  const fixtures={
    session:{admin:true,auth:'off',manageLogin:true,reports:true},
    security:{editable:true,usb:true},
    voice:{wakeAvailable:true,wakeWord:'和苗和苗',wakeEngine:{name:'sherpa-onnx',version:'2.0.4',model:'Zipformer zh-en 3M'},
      arrayReady:true,microphoneDbfs:[-62,-63,-52,-59],wakeMeter:{detectors:[{hits:3,confirmedFrames:63872,sendErrors:0}]}},
    'ring-settings':{enabled:true,visualizer:false,style:'level',brightness:75,volume:true,boot:true,standby:true,idle:[0,186,182]},
    'ring-frame':Array(12).fill([0,186,182]),
    'sound-settings':{startup:true,operation:true,wake:true},
    state:{btUp:true,btControl:true,btPair:{},ssid:'Demo',wifi:'COMPLETED',ip:'192.0.2.1',usbIP:'192.168.78.1',
      userEQ:{enabled:true,profile:'factory',hz:[31,62,125,250,500,1000,2000,4000,8000,16000],halfDB:Array(10).fill(0),tone:[0,0,0],initial:0,attenuation:0}},
    station:{controllable:true,enabled:true,saved:'Demo',link:{signal:'-55 dBm'}},
    clock:{clockReady:true,clock:'08:00',settings:{entries:[{at:'07:30',repeat:'weekdays'}],volume:35,offset:480}},
    'bt-info':{saved:'CMCC-S1'}, 'bt-devices':[],pairing:{open:false},
    integrations:{address:'192.0.2.1',esphome:true,esphomeEnabled:true,sendspin:false,sendspinEnabled:false},
    'receiver-settings':{airplayInstalled:true,dlnaInstalled:true,'dlna.name':'S1 DLNA','airplay.name':'S1 AirPlay','ntp.server':'ntp.example'},
    'now-playing':{music:{},media:{}},'music/settings':{share:{}},
    'music/list':[{id:'1',title:'轻音乐电台'},{id:'2',title:'城市之声'}],
    'firmware-status':{kernel:info.kernel,bootMode:'nand',settingsPersistent:true,partitions:{boot:15728640,system:102760448,data:112197632},
       upgrade:{installedVersion:info.firmware,installReady:false,reason:'预览不支持安装'}},
    telemetry:{load:[0.36,0.31,0.28],cpu:{freq_khz:[600000,600000,600000,600000],governor:'schedutil',max_khz:1200000},
       mem:{available_kb:151804},temps:[{name:'CPU',c:48}],net:{rx_bytes:0,tx_bytes:0}}
  }
  window.fetch = async (url, options) => {
    const request = JSON.parse(options.body || '{}')
    const before = audio.level
    const key=url.slice(5)
    if (key==='voice' && audio.micMuted) return {ok:true,json:()=>({...fixtures.voice,wakeMeter:null,microphoneDbfs:[]})}
    if (Object.hasOwnProperty.call(fixtures,key) && !(key==='security' && options.body))
      return {ok:true,json:()=>JSON.parse(JSON.stringify(fixtures[key]))}
    if (!key.startsWith('v1/')) return {ok:false,status:409,json:async()=>({error:'离线预览中只模拟音量与麦克风控制'})}

    if (url === '/api/v1/audio/events') return {ok:true,json:()=>({events:events.slice(-32),truncated:events.length>32})}
    if (url === '/api/v1/device/runtime') {
      return {ok:true,json:()=>({...info,voicePhase:audio.micMuted?'muted':'idle',
        availableKiB:audio.micMuted?101908:77300,kwsAnonKiB:audio.micMuted?null:19080})}
    }
    if (url === '/api/v1/audio/volume') {
      audio.mediaMuted = request.percent === 0
      if (request.percent) audio.percent = request.percent
    } else if (url === '/api/v1/audio/mute') audio.mediaMuted = request.muted
    else if (url === '/api/v1/audio/microphone') audio.micMuted = request.muted
    else if (url !== '/api/v1/audio') throw Error('offline')
    audio.level = audio.mediaMuted ? 0 : audio.percent
    if (audio.level !== before) events.push({atMs:Date.now(),source:'sserverd',before,after:audio.level,failed:false})
    audio.step = Math.max(1,Math.round(audio.percent*12/100))
    return {ok:true,json:()=>({...audio})}
  }
})()
`
const page = html.replace('<title>', `<meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data:; connect-src 'none'; base-uri 'none'; form-action 'none'">
  <title>离线预览 · `)
  .replace(/<link rel="stylesheet"[^>]+>/, () => `<style>${css}
    #demo{display:flex;gap:6px;justify-content:center;align-items:center;background:var(--card);color:var(--faint);font-size:13px;padding:4px}
    </style>`)
  .replace(/<script defer[^>]+><\/script>/, '')
  .replace('<body>', '<body><div id="demo"><span id="preview-tip" role="status">离线预览 · 模拟数据</span></div>')
  .replace('</body>', () => `<script>${demo}</script><script>${js.replaceAll('/remote/speaker.svg',`data:image/svg+xml;base64,${image}`).replace(/<\/script/gi,'<\\/script')}</script></body>`)
await mkdir(new URL('.',output),{recursive:true})
await writeFile(output, page)
console.log(fileURLToPath(output))
