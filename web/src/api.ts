import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import { useRoute } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import type { components } from './openapi'

export type Model = components['schemas']
export type Row = Record<string, any>
export type Query = Record<string, string | number | undefined>
export type Page = Omit<Model['Page'], 'items'> & { items: Row[] }

export class ApiError extends Error {
  constructor(
    public code: string,
    message: string
  ) {
    super(message)
  }
}

export function params(values: Query) {
  const out = new URLSearchParams()
  for (const [key, value] of Object.entries(values)) {
    if (value !== undefined && value !== '') out.set(key, String(value))
  }
  return out.toString()
}
export const requestID = () =>
  Array.from(crypto.getRandomValues(new Uint8Array(16)), (v) => v.toString(16).padStart(2, '0')).join('')
let csrf = ''
async function send(path: string, method: string, body?: unknown, key?: string) {
  const headers: Record<string, string> = {}
  if (method !== 'GET') {
    headers['Content-Type'] = 'application/json'
    headers['X-CSRF-Token'] = csrf
    headers['Idempotency-Key'] = key || requestID()
  }
  const result = await fetch('/api/console/v1' + path, {
    method,
    headers,
    credentials: 'same-origin',
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  if (!result.ok) {
    const error: Model['Error'] = await result
      .json()
      .catch(() => ({ code: 'NETWORK', message: '无法连接服务' }))
    if (error.code === 'LOGIN_REQUIRED') useConsole().clear()
    throw new ApiError(error.code, error.message)
  }
  return result
}
export async function get<T>(path: string, values: Query = {}): Promise<T> {
  return (await send(path + '?' + params(values), 'GET')).json()
}
export async function write<T = Model['OK']>(
  path: string,
  data?: unknown,
  method = 'POST',
  key?: string
): Promise<T> {
  return (await send(path, method, data, key)).json()
}
export const list = (resource: string, filter: Query) => get<Page>('/lists/' + resource, filter)
export async function all(resource: string, filter: Query = {}) {
  const rows: Row[] = []
  for (let page = 1; ; page++) {
    const res = await list(resource, { ...filter, page, size: 200 })
    rows.push(...res.items)
    if (!res.items.length || rows.length >= res.total) return rows
  }
}
export function showError(error: unknown) {
  if (error === 'cancel' || error === 'close') return
  ElMessage.error(error instanceof ApiError ? error.message : '操作未完成，请检查服务连接后重试')
}
export function confirmAction(message: string, title = '确认操作') {
  return ElMessageBox.confirm(message, title, {
    confirmButtonText: '确认',
    cancelButtonText: '取消',
    type: 'warning',
  })
}
export async function download(path: string) {
  try {
    const res = await send(path, 'GET')
    const link = document.createElement('a')
    link.href = URL.createObjectURL(await res.blob())
    link.download = /filename="(.+?)"/.exec(res.headers.get('content-disposition') || '')?.[1] || 'ikey.txt'
    link.click()
    setTimeout(() => URL.revokeObjectURL(link.href), 3000)
  } catch (e) {
    showError(e)
  }
}

export const useConsole = defineStore('console', () => {
  const actor = ref<Model['Actor']>()
  const bulletin = ref('')
  const ready = ref(false)
  const apps = ref<Row[]>([])
  const route = useRoute()
  const app = computed(() => {
    const id = Number(route.query.app_id)
    return Number.isSafeInteger(id) && id > 0 ? id : undefined
  })
  const refresh = ref(0)
  const admin = computed(() => actor.value?.admin === true)
  function can(permission: string): boolean {
    if (permission === 'card_access') {
      return ['issue', 'cards', 'card_freeze', 'card_delete', 'card_void_active'].some(can)
    }
    return admin.value || permission === 'login' || !!actor.value?.permissions.includes(permission)
  }
  const first = computed(() =>
    can('reports') ? 'overview' : can('card_access') ? 'cards' : can('users') ? 'users' : 'ledger'
  )
  function clear() {
    actor.value = undefined
    bulletin.value = ''
    apps.value = []
    csrf = ''
  }
  async function loadApps() {
    apps.value = await all('apps', { order: 'asc' })
  }
  async function identity(login?: Model['Credentials']) {
    const info = login ? await write<Model['Me']>('/login', login) : await get<Model['Me']>('/me')
    csrf = info.csrf
    actor.value = info.actor
    bulletin.value = info.bulletin
    if (login || !ready.value) await loadApps()
  }
  async function restore() {
    try {
      await identity()
    } catch (error) {
      if (!(error instanceof ApiError && error.code === 'LOGIN_REQUIRED')) showError(error)
    } finally {
      ready.value = true
    }
  }
  function reload() {
    refresh.value++
    identity().then(loadApps).catch(showError)
  }
  return {
    actor,
    admin,
    bulletin,
    ready,
    app,
    apps,
    can,
    first,
    refresh,
    identity,
    restore,
    clear,
    reload,
    loadApps,
  }
})
