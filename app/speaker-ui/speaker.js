// SPDX-License-Identifier: GPL-2.0-only
import { ref, computed } from 'vue'
import { api, usePanel, run, locked } from './ui.js'
import { render as sound } from './sound.html'
import { render as ring } from './ring.html'
import { render as voice } from './voice.html'
import { render as alarms } from './alarms.html'

const profiles = {factory:'原厂',custom:'自定义',pop:'流行',dance:'舞曲',blues:'蓝调',classical:'古典',
  jazz:'爵士',slow:'慢歌',electronic:'电子',rock:'摇滚',country:'乡村',vocal:'人声',soft:'柔和'}
export const Sound = {render:sound,setup() {
  const panel = usePanel(async()=>{
    const [state,chimes] = await Promise.all([api('state'),api('sound-settings')])
    return {eq:state.userEQ, dsp:state.speakerEQ, chimes}
  })
  const eq = computed(()=>panel.data.value?.eq)
  const dsp = computed(()=>panel.data.value?.dsp)
  const tune = (name,value,id) => panel.save(async()=>{
    panel.data.value.eq = await api('user-eq',{name,value,id})
  })
  const hardware = (name,value) => panel.save(async()=>{
    panel.data.value.dsp = await api('speaker-eq',{name,value})
  })
  const chime = (id,on)=> panel.save(async()=>{
    panel.data.value.chimes = await api('sound-settings',{id,value:Number(on)})
  })
  return {...panel,eq,dsp,tune,hardware,profiles,chime,
    tones:{bass:'低音',mid:'中音',treble:'高音'},
    sounds:[['operation','operation_sounds','按键音'],['startup','startup_chime','开机提示音'],['wake','wake_chime','唤醒提示音']]}
}}

export const Ring = {render:ring,setup() {
  const frame = async()=>({lights:await api('ring-frame')})
  const panel = usePanel(async()=>({prefs:await api('ring-settings'),...await frame()}),frame,1500)
  const prefs = computed(()=>panel.data.value?.prefs)
  const color = computed(()=> '#'+prefs.value.idle.map(n=>n.toString(16).padStart(2,'0')).join(''))
  const change = (id,name)=> panel.save(async()=>{
    if (id==='rgb') await api('rgb',{rgb:name.slice(1).match(/../g).map(n=>parseInt(n,16))})
    else await api('set-ring',{id,name:String(name)})
    await panel.refresh()
  })
  return {...panel,change,color,prefs,
    lights:[['enabled','ring','灯环'],['volume','volume.ring','显示音量'],['boot','bootanim','开机动画'],
      ['standby','ring.standby','待机常亮'],['visualizer','visualizer','音乐律动']]}
}}

export const Voice = {render:voice,props:['info','muted'],emits:['refresh'],setup(props,{emit}) {
  const position = ref(0)
  const detector = computed(()=>props.info?.wakeMeter?.detectors?.[0])
  function calibrate(room) {
    if (room && !confirm('房间校准将播放测试音，请保持安静。现在开始？')) return
    run(async()=>{
      if (room) await api('voice-calibrate',{},22000)
      else {
        await api('voice-orient',{value:position.value})
        if (position.value<3) position.value++
      }
      emit('refresh')
    },'测量完成')
  }
  return {detector,position,locked,calibrate}
}}

export const Alarms = {render:alarms,setup() {
  const at = ref('07:30'), repeat = ref('daily'), minutes = ref(10)
  const volume = ref(40), offset = ref(480)
  const panel = usePanel(async()=>{
    const state = await api('clock')
    volume.value = state.settings.volume
    offset.value = state.settings.offset
    return state
  },()=>api('clock'),2000)
  const command = (action,args={})=>panel.save(async()=>{
    panel.data.value = await api('alarms',{action,...args})
  },'')
  return {...panel,volume,offset,at,repeat,minutes,command,
    repeats:{once:'一次',daily:'每天',weekdays:'工作日',weekend:'周末'}}
}}
