// SPDX-License-Identifier: GPL-2.0-only
import { ref, onMounted, onUnmounted } from 'vue'

export const session = ref(null)
export const locked = ref(false)
export const notice = ref('')
export const warning = ref('')
let timer
export function notify(text, failure = false) {
  clearTimeout(timer)
  notice.value = failure ? '' : text
  warning.value = failure ? text : ''
  if (!failure) timer = setTimeout(() => { notice.value = '' }, 2800)
}
export function expired() {
  if (session.value?.admin) {
    session.value = {admin:false}
    notify('登录已过期，请重新登录', true)
  }
}
export const bytes = n => Number.isFinite(n) ? (n / 1048576).toFixed(1) + ' MiB' : '—'
export const clock = s => [Math.floor(s / 60), Math.floor(s % 60)].map(i=>String(i).padStart(2,'0')).join(':')
export function download(blob, name) {
  const a = document.createElement('a')
  a.download = name
  a.href = URL.createObjectURL(blob)
  a.click()
  setTimeout(() => URL.revokeObjectURL(a.href), 3000)
}
export async function api(path, data, timeout = 16000) {
  const abort = new AbortController()
  const deadline = setTimeout(() => abort.abort(), timeout)
  try {
    const response = await fetch('/api/' + path, {
      signal: abort.signal, cache: 'no-store', redirect: 'error',
      ...(data !== undefined && {method:path.startsWith('v1/') ? 'PUT' : 'POST',
        headers:{'Content-Type':'application/json','X-CMCC-Request':'1'},body:JSON.stringify(data)})
    })
    if (response.status === 401 && path !== 'login') expired()
    if (!response.ok) {
      const body = await response.json().catch(()=>null)
      const message = response.status === 429 ? '尝试次数过多，请稍后再试' :
        response.status === 401 ? '请检查登录信息' : body?.error || '音箱未确认操作'
      throw Object.assign(Error(message),{status:response.status})
    }
    return path === 'diagnostics' ? response.blob() : await response.json()
  } finally { clearTimeout(deadline) }
}

export function failure(e) {
  return e.name === 'AbortError' ? '请求超时，请刷新确认状态' :
    e instanceof TypeError ? '无法连接音箱，请检查网络' : e.message
}

// A write runs once, followed only by the reads requested by its caller.
export async function run(fn, success) {
  if (locked.value) return
  locked.value = true
  notify('')
  try {
    await fn()
    if (success) notify(success)
  } catch (e) { notify(failure(e),true) }
  finally { locked.value = false }
}

// Each panel owns its snapshot. A late or hidden poll must never overwrite an edit.
export function usePanel(load, poll, interval = 5000) {
  const data = ref(null), loading = ref(false), error = ref('')
  let revision = 0, ticker
  async function refresh() {
    const id = ++revision
    loading.value = true
    try {
      const result = await load()
      if (revision === id) {data.value = result; error.value = ''}
    } catch (e) {
      if (revision === id) {error.value = failure(e); data.value = null}
    } finally { if (revision === id) loading.value = false }
  }
  function save(fn, text = '已保存') {
    if (!loading.value && !locked.value) {
      ++revision
      return run(fn,text)
    }
  }
  let polling = false
  async function tick() {
    if (!poll || !data.value || document.hidden || loading.value || locked.value || polling) return
    const id = revision
    polling = true
    try {
      const update = await poll(data.value)
      if (update && revision === id && !document.hidden) {
        Object.assign(data.value,update)
        error.value = ''
      }
    } catch (e) {
      if (revision === id) error.value = failure(e)
    } finally { polling = false }
  }
  onMounted(()=>{
    refresh()
    if (poll) {
      ticker = setInterval(tick,interval)
      document.addEventListener('visibilitychange',tick)
    }
  })
  onUnmounted(()=>{
    ++revision
    clearInterval(ticker)
    document.removeEventListener('visibilitychange',tick)
  })
  return { data, loading, error, refresh, save, locked, session, bytes, clock }
}
