// SPDX-License-Identifier: GPL-2.0-only
import { ref, onUnmounted } from 'vue'
import { api, usePanel } from './ui.js'
import { render as wifi } from './wifi.html'
import { render as bluetooth } from './bluetooth.html'
import { render as home } from './home.html'

export const Wifi = {render:wifi,setup() {
  const networks = ref(null), ssid = ref(''), password = ref(''), result = ref(''), address = ref('')
  const panel = usePanel(async()=>{
    const [s,station] = await Promise.all([api('state'),api('station',{})])
    return {station,s}
  })
  let generation = 0
  onUnmounted(()=>++generation)
  function scan() {
    if (panel.data.value.s.setupAP && !confirm('扫描会关闭配网热点，继续吗？')) return
    panel.save(async()=>{
      networks.value = await api('wifi-networks',{})
      if (panel.data.value.s.setupAP) await panel.refresh()
    },'')
  }
  function radio(path,args) {
    if (!confirm('这可能中断 Wi-Fi 管理连接，继续吗？')) return panel.refresh()
    panel.save(async()=>{
      ++generation
      address.value = result.value = ''
      const reply = await api(path,args,30000)
      if (reply.starting || reply.disconnecting) result.value = '网络正在切换，请重新连接音箱。'
      else await panel.refresh()
    },'')
  }
  async function monitor(join,id) {
    const host = /^[a-z0-9-]{1,63}\.local$/i.test(join.host) ? join.host : ''
    const valid = ip => /^\d{1,3}(\.\d{1,3}){3}$/.test(ip) && ip.split('.').every(n=>Number(n)<256)
    function connected(ip) {
      address.value = ip
      result.value = '连接成功，音箱地址'
    }
    if (valid(join.ip)) { connected(join.ip); return panel.refresh() }
    address.value = host
    result.value = '请连接同一 Wi-Fi 后访问音箱'
    const end = Date.now()+120000
    while (join.id && Date.now()<end) {
      await new Promise(resolve=>setTimeout(resolve,2000))
      for (const origin of new Set([location.origin, ...(host?['http://'+host]:[])])) {
        if (id!==generation) return
        try {
          const res = await fetch(origin+'/setup-result?id='+encodeURIComponent(join.id),
            {credentials:'omit',redirect:'error',cache:'no-store',signal:AbortSignal.timeout(2000)})
          if (!res.ok) continue
          const status = await res.json()
          if (id!==generation) return
          if (status.result==='connected' && valid(status.ip)) return connected(status.ip)
          if (status.result==='failed') { result.value='连接失败，请核对网络名称和密码'; return }
        } catch { /* DHCP may temporarily disconnect both hosts. */ }
      }
    }
  }
  function join() {
    if (!confirm('连接新的 Wi-Fi 可能使当前页面断开，继续吗？')) return
    panel.save(async()=>{
      const id = ++generation
      result.value='正在连接…'
      address.value=''
      try {
        const response=await api('wifi-join',{name:ssid.value,password:password.value},45000)
        if (generation===id) void monitor(response,id)
      } catch (e) {result.value='连接未确认'; throw e}
      finally {password.value=''}
    },'')
  }
  return {...panel,networks,ssid,password,address,result,join,radio,scan}
}}

export const Bluetooth = {render:bluetooth,setup() {
  const pin = ref(''), nearby = ref(null)
  const phones = ()=>api('bt-devices',{}).catch(e=>{if(e.status===401) throw e;return null})
  const panel=usePanel(async()=>{
    const [s,info,devices] = await Promise.all([api('state'),api('bt-info',{}),phones()])
    return {s,info,devices,pair:s.btPair}
  },async state=>{
    if (!state.s.btUp) return
    const pair=await api('pairing')
    if (pair.prompt?.ID!==state.pair.prompt?.ID) pin.value=''
    return state.pair.open && !pair.open ? {pair,devices:await phones()} : {pair}
  },2000)
  function command(path,body={}) {
    if (path==='bt-forget' && !confirm('移除此设备的配对记录？')) return
    panel.save(async()=>{
      const result=await api(path,body,20000)
      if (path==='bt-scan') { nearby.value=result; return }
      pin.value=''
      await panel.refresh()
    },'')
  }
  return {...panel,pin,nearby,command}
}}

export const Home = {render:home,setup() {
  const panel=usePanel(async()=>{
    const [services,receivers,status] = await Promise.all([api('integrations'),api('receiver-settings',{}),api('now-playing')])
    return {services,receivers,media:status.media}
  })
  function integration(id) {
    const value=+!panel.data.value.services[id+'Enabled']
    if (value && !confirm('将在局域网开放此服务，确认启用？')) return panel.refresh()
    panel.save(async()=>{
      await api('set-integration',{id,value})
      await panel.refresh()
    })
  }
  function receiver(id,name) {
    panel.save(async()=>{
      await api('set-receiver',{id,name},30000)
      await panel.refresh()
    })
  }
  return {...panel,integration,receiver,links:[['esphome','ESPHome',6053,'Home Assistant 语音卫星'],['sendspin','Sendspin',8928,'Music Assistant 同步播放']]}
}}
