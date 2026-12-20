// SPDX-License-Identifier: GPL-2.0-only
import { createApp, computed, onMounted, ref, watch } from 'vue'
import { render } from './remote.html'

import { api, session, locked, run, warning, notice, notify } from './ui.js'
import { pages, groups, route } from './routes.js'
const request = (path,data) => api(path,data,5000)

const phases = { idle: '待唤醒', listening: '正在聆听', speaking: '正在播报',
  thinking: '处理中', muted: '麦克风已关闭', offline: '未就绪', error: '语音异常' }
const sources = { 'key-114':'音量减键', 'key-115':'音量加键', web:'旧版网页', sserverd:'设备 API',
  'tr-volume':'本地音量工具', esphome:'ESPHome', sendspin:'Sendspin', socket:'本地服务', airplay:'AirPlay', bluetooth:'蓝牙' }

function eventList(data) {
  const valid = n => Number.isInteger(n) && n >= 0 && n <= 100
  if (!Array.isArray(data.events) || data.events.length > 32 || typeof data.truncated !== 'boolean') throw Error()
  return data.events.map(e => {
    if (!Number.isInteger(e.atMs) || e.atMs < 0 || e.atMs > 253402300799999) throw Error()
    const dt = new Date(e.atMs)
    const time = dt.toLocaleTimeString('zh-CN',{hour12:false}) + '.' + String(dt.getMilliseconds()).padStart(3,'0')
    const when = {time, date:dt.getFullYear() < 2020 ? '时钟待校准' : dt.toLocaleDateString('zh-CN')}
    if ('phase' in e) {
      if (Object.keys(e).length !== 2 || typeof e.phase !== 'string' || !Object.hasOwnProperty.call(phases,e.phase) || e.phase === 'muted') throw Error()
      return {...when,phase:phases[e.phase]}
    }
    const key = e.source === 'key-114' || e.source === 'key-115'
    if (typeof e.source !== 'string' || !Object.hasOwnProperty.call(sources,e.source) || !valid(e.before) || !valid(e.after) ||
        typeof e.failed !== 'boolean' || e.failed && e.before !== e.after ||
        (key ? !Number.isInteger(e.heldMs) || e.heldMs < 55 || e.heldMs > 4294967295 : 'heldMs' in e)) throw Error()
    return {...when,source:sources[e.source],held:e.heldMs,failed:e.failed,before:e.before,after:e.after}
  }).reverse()
}

function validate(state) {
  if (![state.level, state.percent].every(n => Number.isInteger(n) && n >= 0 && n <= 100) ||
      !state.percent || state.level !== (state.mediaMuted ? 0 : state.percent) ||
      state.step !== Math.max(1, Math.round(state.percent * 12 / 100)) ||
      typeof state.mediaMuted !== 'boolean' || typeof state.micMuted !== 'boolean' ||
      ('micPending' in state && (state.micPending !== true || !state.micMuted))) throw Error('Invalid state')
  return state
}

function runtime(data) {
  const { totalKiB, availableKiB, kwsAnonKiB, voicePhase } = data
  if (!Number.isInteger(totalKiB) || totalKiB <= 0 || totalKiB > 262144 ||
      ![availableKiB, kwsAnonKiB ?? 0].every(n => Number.isInteger(n) && n >= 0 && n <= totalKiB) ||
      !('kwsAnonKiB' in data) || !Object.hasOwnProperty.call(phases, voicePhase) ||
      ![data.kernel, data.firmware, data.version].every(s => typeof s === 'string' && /^[\w.+-]{1,96}$/.test(s))) return null
  return data
}

createApp({render, setup() {
  const audio = ref(null), voice = ref(null), draft = ref(null), error = ref(''), busy = ref(false)
  const page = ref(route()), reading = ref(false), password = ref('')
  const voicePage = computed(()=>page.value==='voice')
  const tab = computed(()=>['overview','music','voice'].includes(page.value) ? page.value : 'settings')
  const detail = ref(null)
  const tabs = {overview:'遥控器',music:'音乐',voice:'语音',settings:'设置'}
  const onAudioPage = () => ['voice','overview','music'].includes(page.value)
  async function connect() {
    await run(async()=>{session.value = await api('session')})
  }
  function login() {
    return run(async()=>{
      try {await api('login',{password:password.value})}
      finally {password.value=''}
      session.value = await api('session')
    })
  }
  function logout() {
    run(async()=>{
      await api('logout',{})
      session.value = {admin:false,auth_kind:session.value.auth_kind}
    })
  }
  const log = ref(null), micNotice = ref('')
  let logId = 0
  function closeLog() { ++logId; log.value = null }
  async function readLog() {
    if (log.value?.loading || document.hidden) return
    const id = ++logId
    log.value = {loading:true}
    try {
      const result = await request('v1/audio/events')
      if (id === logId) log.value = {entries:eventList(result),truncated:result.truncated}
    } catch (e) {
      if (id === logId) log.value = {message:e.status === 403 ? '请通过 USB 连接，或启用网页登录并登录后查看。' : '暂时无法读取记录，请稍后重试。'}
    }
  }
  const mib = n => (n / 1024).toFixed(1)
  const online = computed(() => audio.value !== null && !error.value)
  const level = computed(() => draft.value ?? audio.value?.level ?? 0)
  const phase = computed(() => {
    if (!online.value) return '状态未知'
    if (audio.value.micPending) return '硬件静音待确认'
    if (audio.value.micMuted) return '麦克风已关闭'
    if (!voice.value) return '状态未知'
    if (voice.value.voicePhase === 'muted') return '语音采集已暂停'
    if (voice.value.voicePhase === 'idle' && voice.value.kwsAnonKiB === null) return '唤醒未就绪'
    return phases[voice.value.voicePhase]
  })
  let generation = 0
  async function sync() {
    if (!session.value?.admin || !onAudioPage() || busy.value || document.hidden || reading.value || draft.value !== null) return
    reading.value = true
    const id = generation
    try {
      const state = validate(await request('v1/audio'))
      if (id !== generation || draft.value !== null) return
      if (audio.value?.micMuted !== state.micMuted) voice.value = null
      audio.value = state
      error.value = ''
      const info = await request('v1/device/runtime').then(runtime).catch(() => null)
      if (id !== generation) return
      voice.value = info
      if (voicePage.value) {
        const status = await api('voice',undefined,5000).catch(()=>null)
        if (id === generation && voicePage.value) detail.value = status
      }
    } catch {
      if (id === generation) { error.value = '无法读取音箱状态'; detail.value = voice.value = null; closeLog() }
    } finally { reading.value = false }
  }
  async function set(field, data) {
    if (locked.value || busy.value || !online.value) return
    ++generation
    closeLog()
    busy.value = true
    draft.value = null
    try { audio.value = validate(await request('v1/audio/' + field, data)) }
    catch { error.value = '更改未确认，请刷新状态' }
    finally { busy.value = false }
  }
  async function microphone() {
    if (locked.value || !online.value || busy.value || reading.value) return
    const muted = !audio.value.micMuted || !!audio.value.micPending
    if (!muted && !window.confirm('开启麦克风后，音箱将恢复语音采集和本地唤醒。确认开启？')) return
    ++generation
    closeLog()
    busy.value = true
    voice.value = detail.value = null
    micNotice.value = ''
    try {
      const state = validate(await request('v1/audio/microphone', {muted}))
      if (state.micMuted !== muted || state.micPending) throw Error()
      audio.value = state
    } catch (e) {
      micNotice.value = e.status === 403 ? '请通过 USB 连接或登录后操作。' : '操作未确认，请核对当前状态。'
      audio.value = null
    } finally {
      busy.value = false
      // Read back the gate even if the write reply was lost. Never repeat the PUT.
      await sync()
    }
  }
  function volume(percent) {
    draft.value = null
    if (percent !== audio.value?.level) return set('volume', {percent})
  }
  watch(()=>session.value?.admin, admin=>{
    if (admin) return sync()
    ++generation
    audio.value = voice.value = detail.value = draft.value = null
    closeLog()
  })
  onMounted(() => {
    connect()
    setInterval(sync, 5000)
    document.addEventListener('visibilitychange', () => { closeLog(); draft.value = null; sync() })
    window.addEventListener('pagehide', closeLog)
    window.addEventListener('hashchange', () => {
      closeLog()
      draft.value = null
      page.value = route()
      if (!locked.value) notify('')
      if (page.value==='settings' && session.value?.admin) api('session').then(s=>{session.value=s}).catch(()=>{})
      detail.value = null
      micNotice.value = ''
      document.title = (pages[page.value]?.[0] || tabs[tab.value])+' · CMCC-S1'
      window.scrollTo(0, 0)
      sync()
    })
  })
  return { audio, voice, draft, level, phase, busy, online, error, sync, volume, set, voicePage, reading, mib,
    microphone, micNotice, log, readLog, closeLog, session, page, tab, tabs, pages, groups, detail,
    password, login, logout, connect, warning, notice, notify, locked }
}}).mount('#remote')
