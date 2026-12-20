// SPDX-License-Identifier: GPL-2.0-only
import { Sound, Ring, Voice, Alarms } from './speaker.js'
import { Wifi, Bluetooth, Home } from './connections.js'
import { Security, System, Debug, Storage } from './device.js'
import { Music } from './music.js'

export const pages = {
  music: ['音乐',Music],
  ring: ['灯环',Ring,'M2 12a10 6 0 1 0 20 0a10 6 0 1 0-20 0M6 12a6 3 0 1 0 12 0a6 3 0 1 0-12 0'],
  sound: ['声音与均衡器',Sound,'M4 7h4m4 0h8M4 17h8m4 0h4M8 7a2 2 0 1 0 4 0a2 2 0 1 0-4 0m4 10a2 2 0 1 0 4 0a2 2 0 1 0-4 0'],
  alarms: ['闹钟与计时器',Alarms,'M4 13a8 8 0 1 0 16 0a8 8 0 1 0-16 0M12 9v4l3 2M3 6l3-3m12 0 3 3'],
  voice: ['语音助手',Voice,'M9 5a3 3 0 0 1 6 0v7a3 3 0 0 1-6 0zM5 11v1a7 7 0 0 0 14 0v-1M12 19v3'],
  wifi: ['Wi-Fi',Wifi,'M2 8q10-8 20 0M5 12q7-6 14 0m-11 4q4-3 8 0m-4 3v1'],
  bluetooth: ['蓝牙',Bluetooth,'M6 7l12 10-6 5V2l6 5L6 17'],
  home: ['智能家居与投放',Home,'M2 11 12 3l10 8m-17-1v11h14V10m-9 11v-7h4v7'],
  security: ['网页登录',Security,'M5 10h14v11H5zM8 10V7a4 4 0 1 1 8 0v3M12 15v2'],
  system: ['系统与升级',System,'M4 15v5h16v-5M12 16V3M7 8l5-5 5 5'],
  storage: ['备份与恢复',Storage,'M4 7h16v14H4zM3 3h18v4H3zM10 12h4'],
  debug: ['诊断与日志',Debug,'M2 12h5l3-8 4 16 3-8h5']
}
export const groups = {'音箱':['voice','sound','ring','alarms'],'连接':['wifi','bluetooth','home'],'设备':['security','system','storage','debug']}
export function route() {
  const name = location.hash.slice(1)
  if (name === 'files') return 'debug'
  if (name === 'setup') return 'settings'
  return name === 'settings' || Object.hasOwnProperty.call(pages,name) ? name : 'overview'
}
