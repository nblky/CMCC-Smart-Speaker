// SPDX-License-Identifier: GPL-2.0-only
import { ref } from 'vue'
import { api, usePanel, download, session, expired } from './ui.js'
import { render as security } from './security.html'
import { render as system } from './system.html'
import { render as debug } from './debug.html'
import { render as storage } from './storage.html'

export const Security = {render:security, setup() {
  const pin=ref(''), repeat=ref('')
  const panel=usePanel(()=>api('security'))
  function update(remove) {
    if (remove && !confirm('关闭后，局域网内能访问音箱的设备都可免密管理。继续吗？')) return
    panel.save(async()=>{
      if (!remove && (!/^[0-9]{6,12}$/.test(pin.value) || pin.value!==repeat.value)) throw Error('请输入两次相同的 6–12 位数字')
      await api('set-auth',remove?{name:'off'}:{name:'wifi',password:pin.value})
      pin.value=repeat.value=''
      session.value=await api('session')
    },remove?'已关闭 PIN':'已保存 PIN')
  }
  return {...panel,pin,repeat,update}
}}

function upload(file,progress) {
  return new Promise((resolve,reject)=>{
    const xhr=new XMLHttpRequest()
    xhr.open('POST','/api/firmware-stage')
    xhr.timeout=240000
    xhr.responseType='json'
    xhr.setRequestHeader('Content-Type','application/octet-stream')
    xhr.setRequestHeader('X-CMCC-Request','1')
    xhr.upload.onprogress=e=>{ if (e.lengthComputable) progress.value=Math.floor(e.loaded/e.total*100) }
    xhr.onerror=xhr.ontimeout=xhr.onabort=()=>reject(Error('上传未确认，请检查设备状态'))
    xhr.onload=()=>{
      const r=xhr.response
      if (xhr.status===401) expired()
      if (xhr.status!==200 || !r?.installReady || r.package?.model!=='CMCC-S1' ||
          r.package.format!=='cmcc-s1-sysupgrade-v3' || !r.package.version || !/^[a-f0-9]{64}$/.test(r.id)) {
        reject(Error(r?.error || '升级包未通过校验'))
      } else resolve(r)
    }
    xhr.send(file)
  })
}
export const System = {render:system,setup() {
  const progress=ref(null), file=ref(null), staged=ref(null), message=ref(''), ntp=ref('')
  const panel=usePanel(async()=>{
    const info=await api('firmware-status',undefined,30000)
    ntp.value=(await api('receiver-settings',{}).catch(()=>({})))['ntp.server'] || ''
    return info
  })
  function select(e) {
    staged.value=null
    file.value=e.target.files[0]
  }
  function stage() {
    if (!file.value || !panel.data.value.upgrade.installReady) return
    panel.save(async()=>{
      staged.value=null
      if (!file.value.size || file.value.size>110*1048576) throw Error('升级包大小不符合要求')
      progress.value=0
      try { staged.value=await upload(file.value,progress) }
      finally {progress.value=null}
    },'')
  }
  function restart(action) {
    const install=action==='firmware-install', recovery=action==='firmware-recovery'
    const candidate=staged.value
    if (install && !candidate) return
    const question=install ? '安装 '+candidate.package.version+' 并重启？仅检查了兼容性和完整性，请确认来源可信并保持供电。' :
      recovery ? '备份、更新 Recovery 并重启？请保持供电。' : '确定重启音箱？播放和计时会中断。'
    if (!confirm(question)) return
    panel.save(async()=>{
      const payload=install?{id:candidate.id}:recovery?{confirm:'CMCC-S1-REC-v3'}:{}
      staged.value=null
      message.value='等待设备确认，请保持供电…'
      try {
        await api(action,payload,180000)
        message.value='已提交。请保持供电，等待重启完成后重新连接。'
      } catch(e) {
        message.value='未确认结果，请重新连接并检查系统版本。'
        throw e
      }
    },'')
  }
  const timeServer=()=>panel.save(()=>api('set-receiver',{id:'ntp.server',name:ntp.value}))
  return {...panel,progress,staged,message,stage,select,file,restart,ntp,timeServer,reload:()=>location.reload()}
}}

export const Debug = {render:debug,setup() {
  const panel=usePanel(()=>api('telemetry',{}))
  const secure=ref(null)
  const loadSSH=()=>panel.save(async()=>{secure.value=await api('security')},'')
  function ssh() {
    const s=secure.value
    if (!confirm('应用 SSH 设置并重启 SSH 服务？请确认公钥归属和访问范围。')) return
    panel.save(async()=>{secure.value=await api('security',{mode:s.ssh,keys:s.keys})})
  }

  const log=ref(''), files=ref([]), selected=ref('log')
  function read() {
    panel.save(async()=>{
      log.value=''
      const name=selected.value
      log.value=await api(name.startsWith('/')?'file':'diag',{name})
      if (!log.value) log.value='暂无内容'
    },'')
  }
  const list=()=>panel.save(async()=>{files.value=await api('file',{})},'')
  function report(save) {
    if (save && !confirm('将当前诊断快照保存到设备？')) return
    panel.save(async()=>{
      if (save) await api('diagnostics-save',{},35000)
      else download(await api('diagnostics',{},35000),'cmcc-diagnostics.txt')
    },save?'快照已保存':'')
  }
  return {...panel,log,files,selected,list,read,report,secure,loadSSH,ssh}
}}

export const Storage = {render:storage,setup() {
  const panel=usePanel(async()=>{
    const [a,r]=await Promise.all([api('v1/audio'),api('ring-settings')])
    return {device:'CMCC-S1',version:2,level:a.level,rgb:r.idle}
  })
  const backup=()=>download(new Blob([JSON.stringify(panel.data.value)],{type:'application/json'}),'cmcc-s1-panel.json')
  function restore(e) {
    const file=e.target.files[0]
    e.target.value=''
    if (!file) return
    panel.save(async()=>{
      const b=file.size<=1024 && JSON.parse(await file.text())
      if (b?.device!=='CMCC-S1' || ![1,2].includes(b.version) || !Number.isInteger(b.level) || b.level<0 ||
          b.level>(b.version===1?11:100) || !Array.isArray(b.rgb) || b.rgb.length!==3 ||
          !b.rgb.every(n=>Number.isInteger(n)&&n>=0&&n<=255)) throw Error('无效的 S1 备份')
      if (!confirm('恢复待机灯颜色，并将媒体音量设为 '+b.level+(b.version===1?' 档':'%')+'？')) return
      if (b.version===1) await api('volume',{value:b.level})
      else await api('v1/audio/volume',{percent:b.level})
      try {await api('rgb',{rgb:b.rgb})}
      finally {await panel.refresh()}
    },'')
  }
  return {...panel,backup,restore}
}}
