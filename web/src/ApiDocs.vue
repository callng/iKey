<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { useRoute } from 'vue-router'
import {
  ArrowUpRight,
  BookOpen,
  Download,
  KeyRound,
  LockKeyhole,
  Menu,
  Search,
  SquareTerminal,
  X,
} from '@lucide/vue'
import { requestID, type Model } from './api'
import { clientEndpoints, curlExample, type Endpoint, type Field } from './clientDocs'
import ApiCode from './ApiCode.vue'
import ApiCopy from './ApiCopy.vue'
import ApiDebugger from './ApiDebugger.vue'
import './api-docs.css'

const route = useRoute()
const origin = location.origin
const specification = shallowRef<Endpoint[]>([])
const mode = ref<Model['LoginMode']>('both')
const endpoints = computed(() =>
  specification.value
    .filter(
      (op) => mode.value !== 'card' || !['register', 'trial', 'password', 'preview', 'redeem'].includes(op.id)
    )
    .map((op) => {
      if (mode.value === 'both' || !['login', 'unbind'].includes(op.id)) return op
      const field = mode.value === 'card' ? 'card' : 'username'
      const bodies = op.bodies.filter((body) => body.fields.some((f) => f.name === field))
      if (op.id === 'unbind') return { ...op, bodies }
      return {
        ...op,
        bodies,
        summary: field === 'card' ? '卡密登录' : '账号密码登录',
        description:
          field === 'card'
            ? '输入登录卡密即可登录。首次成功时自动激活，以后用原卡登录。'
            : '使用当前应用的账号密码登录，成功后用返回的令牌发送心跳。',
      }
    })
)
const loading = ref(true)
const search = ref('')
const menu = ref(false)
const debug = ref(false)
const variant = ref(0)
const current = computed(
  () => endpoints.value.find((op) => op.id === route.params.operation) ?? endpoints.value[0]
)
const groups = computed(() => {
  const query = search.value.trim().toLowerCase()
  const result = new Map<string, Endpoint[]>()
  for (const op of endpoints.value) {
    const terms = [op.summary, op.path, op.method, op.group, op.id].join(' ').toLowerCase()
    if (!terms.includes(query)) continue
    if (!result.has(op.group)) result.set(op.group, [])
    result.get(op.group)!.push(op)
  }
  return result
})

async function load() {
  loading.value = true
  try {
    const response = await fetch('/openapi.yaml', { credentials: 'omit', cache: 'no-cache' })
    if (response.ok) specification.value = clientEndpoints(await response.text())
  } catch {
    specification.value = []
  } finally {
    loading.value = false
  }
}
load()

// Keep only the current client context and retry keys as users switch operations.
const values = ref<Record<string, string>>({
  app_id: typeof route.query.app === 'string' ? route.query.app : '',
  version: '1.0.0',
  device: 'PC-01',
  Authorization: '',
})
const keys = new Map<string, string>()
const keyHeader = 'Idempotency-Key'
watch(
  () => values.value.app_id,
  (id, previous, cleanup) => {
    values.value.Authorization = ''
    if (previous !== undefined) {
      for (const key of ['username', 'card', 'code', 'password', 'new_password']) delete values.value[key]
    }
    if (!/^[a-zA-Z0-9][a-zA-Z0-9_-]{0,47}$/.test(id)) {
      mode.value = 'both'
      return
    }
    const request = new AbortController()
    const timer = window.setTimeout(
      async () => {
        try {
          const res = await fetch('/api/client/v1/apps/' + id + '/config', {
            credentials: 'omit',
            signal: request.signal,
          })
          const config: Model['Config'] | undefined = res.ok ? await res.json() : undefined
          if (!request.signal.aborted) mode.value = config?.login_mode ?? 'both'
        } catch {
          if (!request.signal.aborted) mode.value = 'both'
        }
      },
      previous === undefined ? 0 : 250
    )
    cleanup(() => {
      window.clearTimeout(timer)
      request.abort()
    })
  },
  { flush: 'sync', immediate: true }
)
watch(current, (op, previous) => {
  if (!op) return
  document.title = op.summary + ' · 客户端接口文档 · iKey'
  menu.value = false
  variant.value = 0
  if (previous && values.value[keyHeader]) keys.set(previous.id, values.value[keyHeader])
  const { app_id, version, device, Authorization } = values.value
  const inputs: Record<string, string> = { app_id, version, device, Authorization }
  for (const param of op.params) {
    if (param.name === keyHeader) inputs[keyHeader] = keys.get(op.id) ?? requestID()
    else if (!(param.name in inputs)) inputs[param.name] = String(param.example ?? '')
  }
  values.value = inputs
})

function responseRows(fields: Field[], prefix = ''): Field[] {
  return fields.flatMap((field) => {
    const name = prefix + field.name
    return [{ ...field, name }, ...responseRows(field.children, name + '.')]
  })
}
const tables = computed(() => {
  const op = current.value
  const fields = op.bodies[variant.value]?.fields ?? []
  return [
    { title: '请求参数', rows: [...op.params, ...fields], request: true },
    { title: '响应参数', rows: responseRows(op.result), request: false },
  ]
})
const sample = computed(() => curlExample(current.value, variant.value, values.value.app_id))
</script>

<template>
  <div class="api-docs" :class="{ debugging: debug }" @keydown.esc="menu = false">
    <header class="api-top">
      <button class="icon-btn api-menu" aria-label="切换接口目录" :aria-expanded="menu" @click="menu = !menu">
        <X v-if="menu" :size="20" />
        <Menu v-else :size="20" />
      </button>
      <a href="/overview" class="brand"
        ><span class="mark"><KeyRound :size="20" /></span>iKey</a
      >
      <strong>客户端接口文档</strong>
      <a href="/openapi.yaml" class="api-export push" download="ikey-openapi.yaml" title="下载 OpenAPI 定义">
        <Download :size="16" /><span>下载 OpenAPI</span>
      </a>
      <a href="/overview" class="api-back" title="返回控制台">
        <span>控制台</span><ArrowUpRight :size="16" />
      </a>
    </header>
    <div v-if="loading" class="api-loading" v-loading="true"></div>
    <div v-else-if="!current" class="api-loading">
      <p>接口定义加载失败，请检查服务连接。</p>
      <el-button type="primary" @click="load">重新加载</el-button>
    </div>
    <template v-else>
      <div class="api-mobile-tabs">
        <button :aria-pressed="!debug" @click="debug = false"><BookOpen :size="16" />接口文档</button>
        <button :aria-pressed="debug" @click="debug = true"><SquareTerminal :size="16" />在线调试</button>
      </div>
      <div v-if="menu" class="api-shade" @click="menu = false"></div>
      <nav class="api-nav" :class="{ expanded: menu }" aria-label="接口目录">
        <label class="api-search">
          <Search :size="16" />
          <input v-model="search" type="search" placeholder="搜索接口名称或路径" aria-label="搜索接口" />
        </label>
        <div class="api-groups">
          <section v-for="[group, items] of groups" :key="group">
            <h4>{{ group }}</h4>
            <router-link
              v-for="op in items"
              :key="op.id"
              :to="{ name: 'docs', params: { operation: op.id }, query: route.query }"
              :class="{ chosen: current.id === op.id }"
              :title="op.method + ' ' + op.path"
              @click="menu = false"
            >
              <span :class="['api-method', op.method]">{{ op.method }}</span
              >{{ op.summary }}
            </router-link>
          </section>
          <p v-if="!groups.size" class="muted">没有匹配的接口</p>
        </div>
      </nav>
      <main :key="current.id" class="api-reference">
        <div class="api-section-head">
          <h1>{{ current.summary }}</h1>
          <span v-if="current.params.some((p) => p.name === 'Authorization')" class="api-auth">
            <LockKeyhole :size="14" />Bearer Token
          </span>
        </div>
        <div class="api-path">
          <span :class="['api-method', current.method]">{{ current.method }}</span>
          <code>{{ current.path }}</code>
          <ApiCopy :text="origin + current.path" label="复制接口地址" />
        </div>
        <p class="api-description">{{ current.description }}</p>
        <section v-for="table in tables" :key="table.title">
          <div class="api-section-head">
            <h2>{{ table.title }}</h2>
            <div v-if="table.request && current.bodies.length > 1" class="api-switch">
              <button
                v-for="(item, i) in current.bodies"
                :key="i"
                :aria-pressed="variant === i"
                @click="variant = i"
              >
                {{ item.title }}
              </button>
            </div>
            <small v-else-if="table.request && current.bodies.length">application/json</small>
            <small v-else-if="!table.request">200 · application/json</small>
          </div>
          <table class="api-fields">
            <thead>
              <tr>
                <th>字段</th>
                <th v-if="table.request">位置</th>
                <th>类型</th>
                <th>说明</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="field of table.rows" :key="field.source + field.name">
                <td>
                  <code>{{ field.name }}</code
                  ><span v-if="table.request && field.required" class="api-required" title="必填">*</span>
                  <small v-if="!field.required">可选</small>
                </td>
                <td v-if="table.request" class="api-in">{{ field.source }}</td>
                <td>
                  <code>{{ field.type }}</code>
                </td>
                <td>{{ field.description }}</td>
              </tr>
            </tbody>
          </table>
          <ApiCode v-if="table.request" :text="sample" label="cURL 请求示例" />
        </section>
        <section>
          <h2>错误响应</h2>
          <dl class="api-errors">
            <template v-for="error in current.errors" :key="error.status">
              <dt>{{ error.status === 'default' ? '其他' : error.status }}</dt>
              <dd>{{ error.description }}</dd>
            </template>
          </dl>
        </section>
      </main>
      <ApiDebugger
        :key="'debug-' + current.id + '-' + mode"
        :endpoint="current"
        v-model:values="values"
        v-model:variant="variant"
      />
    </template>
  </div>
</template>
