// SPDX-License-Identifier: GPL-2.0-only
import { computed, ref } from 'vue'
import { api, usePanel } from './ui.js'
import { render } from './music.html'

const sourceNames = {nas:'网络曲库',radio:'电台',airplay:'AirPlay',bluetooth:'蓝牙',dlna:'DLNA'}
const music = (action,args={})=>api('music/'+action,args)
const now = ()=>api('now-playing')
export const Music = {render,setup() {
  const share = ref({}), editing = ref(false), dir = ref(''), source = ref('radio')
  const filter = ref(''), items = ref([]), seek = ref(null)
  const panel = usePanel(async()=>{
    const state = await now()
    if (!panel.data.value && !items.value.length) await open('radio')
    return state
  },now)
  const player = computed(()=>{
    const state=panel.data.value
    const streams=Object.entries(state.media || {})
    const remote=streams.find(([,s])=>s.state==='playing') ||
      (!state.music?.source && streams.find(([,s])=>s.state==='paused'))
    if (remote) return {...remote[1],source:remote[0],remote:true}
    return state.music || {}
  })
  const results = computed(()=>{
    const keyword=filter.value.trim().toLowerCase()
    return items.value.filter(t=>(t.title+' '+(t.artist||'')).toLowerCase().includes(keyword))
  })
  async function list(folder) {
    const tracks=await music('list',{source:source.value,dir:folder})
    items.value=tracks || []
    dir.value=folder
    filter.value=''
  }
  async function open(key) {
    items.value=[]
    editing.value=false
    source.value=key
    dir.value=filter.value=''
    if (key==='nas') {
      share.value=(await music('settings')).share
      if (!share.value.url) { editing.value=true; return }
    }
    await list('')
  }
  const browse = folder=>panel.save(()=>list(folder),'')
  const choose = key=>panel.save(()=>open(key),'')
  function mount() {
    panel.save(async()=>{
      try {items.value=(await music('mount',{share:share.value}))||[]}
      finally {share.value.password=''}
      editing.value=false
      dir.value=filter.value=''
    })
  }
  function unmount() {
    if (confirm('卸载后将删除本机保存的共享配置，继续吗？')) {
      panel.save(async()=>{await music('unmount'); await open('nas')},'')
    }
  }
  function play(track) {
    if (track.folder) return browse(track.id)
    panel.save(async()=>{
      await music('play',{source:source.value,dir:dir.value,id:track.id})
      await panel.refresh()
    },'')
  }
  function control(action,offset) {
    seek.value=null
    panel.save(async()=>{
      const p=player.value
      if (p.remote) await api('remote-playback',{name:p.source,id:({prev:'Previous',next:'Next',pause:'Pause',resume:'Play',stop:'Stop'})[action]})
      else await music('control',{action,offset})
      await panel.refresh()
    },'')
  }
  return {...panel,player,sourceNames,source,edit:editing,dir,filter,results,seek,share,choose,browse,play,mount,unmount,control,
    states:{playing:'播放中',paused:'已暂停',loading:'连接中',error:'播放失败'}}
}}
