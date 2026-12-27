<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { useRoute } from 'vue-router'
import { RefreshCw, Send, SquareTerminal } from '@lucide/vue'
import { requestID } from './api'
import { exampleObject, requestHeaders, requestPath, type Endpoint, type Field } from './clientDocs'
import ApiCode from './ApiCode.vue'
import ApiCopy from './ApiCopy.vue'

const props = defineProps<{ endpoint: Endpoint }>()
const values = defineModel<Record<string, string>>('values', { required: true })
const variant = defineModel<number>('variant', { required: true })
const route = useRoute()
const body = computed(() => props.endpoint.bodies[variant.value])
const path = computed(() => requestPath(props.endpoint, values.value))
const url = computed(() => location.origin + path.value)
const sample = computed(() => JSON.stringify(exampleObject(props.endpoint.result), null, 2))
const raw = ref<string>()
const error = ref('')
const sending = ref(false)
const resultPanel = ref<HTMLElement>()
const view = ref<'example' | 'body' | 'headers'>('example')
const result = shallowRef<{
  status: number
  ok: boolean
  elapsed: number
  size: number
  body: string
  headers: string
  json: boolean
}>()
const displayed = computed(() => {
  if (!result.value || view.value === 'example') return { text: sample.value, label: '响应示例', json: true }
  if (view.value === 'headers') return { text: result.value.headers, label: '响应头', json: false }
  return { text: result.value.body, label: '响应体', json: result.value.json }
})

function placeholder(field: Field) {
  if (field.name === 'Authorization') return '粘贴令牌或先登录'
  if (field.secret) return field.description.split(/[。，]/)[0]
  if (field.name === 'data') return '输入要保存的文本'
  return '例如 ' + field.example
}

function formBody() {
  return Object.fromEntries(
    body.value.fields
      .filter((field) => field.required || values.value[field.name])
      .map((field) => [field.name, values.value[field.name] ?? ''])
  )
}

function readJSON(text: string) {
  try {
    const data = JSON.parse(text)
    if (data && typeof data === 'object' && !Array.isArray(data)) return data
  } catch {
    // Keep the invalid input in the editor so it can be corrected in place.
  }
  error.value = '请求体需要是格式正确的 JSON 对象'
}

function setRaw(enabled: boolean) {
  if (enabled === (raw.value !== undefined)) return
  error.value = ''
  if (enabled) {
    raw.value = JSON.stringify(formBody(), null, 2)
  } else if (raw.value !== undefined) {
    const data = readJSON(raw.value)
    if (!data) return
    const fields = body.value.fields
    if (
      Object.keys(data).some((key) => !fields.some((f) => f.name === key) || typeof data[key] !== 'string')
    ) {
      error.value = '当前 JSON 含有表单无法表示的字段，请在 JSON 模式中编辑或发送'
      return
    }
    for (const field of fields) values.value[field.name] = data[field.name] ?? ''
    raw.value = undefined
  }
}

const lifetime = new AbortController()
onBeforeUnmount(() => lifetime.abort())
watch(variant, () => {
  raw.value = undefined
  error.value = ''
  result.value = undefined
  view.value = 'example'
})

function prepareRequest() {
  const op = props.endpoint
  const fields = [...op.params]
  if (body.value && raw.value === undefined) fields.push(...body.value.fields)
  for (const field of fields) {
    const value = values.value[field.name]
    if (field.name === 'data' && value !== undefined) continue
    if (field.required && !value?.trim()) {
      error.value = '请填写 ' + field.name
      return
    }
    if (field.source === 'path' && ['.', '..'].includes(value?.trim())) {
      error.value = '请检查路径参数 ' + field.name
      return
    }
  }
  let payload = raw.value
  if (payload !== undefined) {
    const data = readJSON(payload)
    if (!data) return
    for (const name of ['app_id', 'device', 'version']) {
      if (typeof data[name] === 'string') values.value[name] = data[name]
    }
  } else if (body.value) {
    payload = JSON.stringify(formBody())
  }
  return { method: op.method, headers: requestHeaders(op, values.value), body: payload }
}

async function send() {
  if (sending.value) return
  error.value = ''
  const request = prepareRequest()
  if (!request) return
  const op = props.endpoint
  if (op.id === 'login') values.value.Authorization = ''
  sending.value = true
  const start = performance.now()
  try {
    const response = await fetch(path.value, {
      ...request,
      credentials: 'omit',
      redirect: 'error',
      signal: AbortSignal.any([lifetime.signal, AbortSignal.timeout(45000)]),
    })
    const text = await response.text()
    if (lifetime.signal.aborted) return
    let data
    try {
      data = JSON.parse(text)
    } catch {
      // Proxies can return a text or HTML error page.
    }
    result.value = {
      status: response.status,
      ok: response.ok,
      elapsed: Math.round(performance.now() - start),
      size: new TextEncoder().encode(text).byteLength,
      json: data !== undefined,
      body: data === undefined ? text : JSON.stringify(data, null, 2),
      headers: [...response.headers].map(([name, value]) => name + ': ' + value).join('\n'),
    }
    if (op.id === 'login' && response.ok && typeof data?.token === 'string') {
      values.value.Authorization = data.token
    }
    if (
      (['logout', 'unbind', 'password'].includes(op.id) && response.ok) ||
      data?.code === 'SESSION_REVOKED'
    ) {
      values.value.Authorization = ''
    }
    view.value = 'body'
    await nextTick()
    if (resultPanel.value && resultPanel.value.getBoundingClientRect().top > window.innerHeight - 200) {
      resultPanel.value.scrollIntoView({ block: 'start' })
    }
  } catch (reason) {
    if (lifetime.signal.aborted) return
    result.value = undefined
    view.value = 'example'
    error.value =
      reason instanceof DOMException && reason.name === 'TimeoutError'
        ? '请求超时，请检查服务状态后重试'
        : '发送失败，请检查服务连接和请求头'
  } finally {
    sending.value = false
  }
}
</script>

<template>
  <aside class="api-debugger" aria-label="在线调试">
    <div class="api-debug-head">
      <SquareTerminal :size="19" />
      <h2>
        <span>在线调试</span><span>{{ endpoint.summary }}</span>
      </h2>
    </div>
    <div class="api-path">
      <span :class="['api-method', endpoint.method]">{{ endpoint.method }}</span>
      <code>{{ url }}</code>
      <ApiCopy :text="url" label="复制请求地址" />
    </div>
    <p class="api-description">{{ endpoint.description }}</p>
    <form autocomplete="off" @submit.prevent="send">
      <fieldset :disabled="sending">
        <div v-for="param in endpoint.params" :key="param.name" class="api-input" :class="param.source">
          <label :for="'api-' + param.name">
            {{ param.name }}<span v-if="param.required" class="api-required">*</span>
          </label>
          <router-link
            v-if="param.name === 'Authorization' && !values.Authorization"
            :to="{ name: 'docs', params: { operation: 'login' }, query: route.query }"
            class="text-button"
            >去登录</router-link
          >
          <button
            v-if="param.name === 'Idempotency-Key'"
            type="button"
            class="text-button"
            @click="values[param.name] = requestID()"
          >
            <RefreshCw :size="13" />换新编号
          </button>
          <el-input
            :id="'api-' + param.name"
            v-model="values[param.name]"
            :placeholder="placeholder(param)"
            :type="param.secret ? 'password' : 'text'"
            :show-password="param.secret"
            autocomplete="off"
            :spellcheck="false"
            clearable
          >
            <template v-if="param.name === 'Authorization'" #prefix>Bearer</template>
          </el-input>
          <small v-if="param.name === 'Idempotency-Key'">重试沿用当前编号，下一笔业务请换新编号。</small>
        </div>
        <template v-if="body">
          <div class="api-section-head">
            <b>请求体</b>
            <div class="api-switch">
              <button type="button" :aria-pressed="raw === undefined" @click="setRaw(false)">表单</button>
              <button type="button" :aria-pressed="raw !== undefined" @click="setRaw(true)">JSON</button>
            </div>
          </div>
          <div v-if="endpoint.bodies.length > 1" class="api-switch api-identities">
            <button
              v-for="(item, i) in endpoint.bodies"
              :key="i"
              type="button"
              :aria-pressed="variant === i"
              @click="variant = i"
            >
              {{ item.title }}
            </button>
          </div>
          <textarea
            v-if="raw !== undefined"
            v-model="raw"
            class="api-editor"
            aria-label="JSON 请求体"
            spellcheck="false"
            :rows="body.fields.length + 3"
          ></textarea>
          <template v-else>
            <div v-for="field in body.fields" :key="field.name" class="api-input">
              <label :for="'api-' + field.name">
                {{ field.name }}<span v-if="field.required" class="api-required">*</span>
              </label>
              <el-input
                :id="'api-' + field.name"
                v-model="values[field.name]"
                :type="field.secret ? 'password' : field.name === 'data' ? 'textarea' : 'text'"
                :placeholder="placeholder(field)"
                :show-password="field.secret"
                :spellcheck="false"
                :rows="4"
                autocomplete="off"
              />
            </div>
          </template>
        </template>
        <p v-if="error" role="alert" class="api-request-error">{{ error }}</p>
        <el-button type="primary" native-type="submit" :loading="sending" class="api-send">
          <Send v-if="!sending" :size="16" />{{ sending ? '请求中…' : '发送请求' }}
        </el-button>
      </fieldset>
    </form>
    <section ref="resultPanel" class="api-output" aria-label="响应">
      <div v-if="result && view !== 'example'" class="api-status" role="status">
        <strong :class="result.ok ? 'positive' : 'negative'">HTTP {{ result.status }}</strong>
        <span>{{ result.elapsed }} ms</span>
        <span>{{ result.size }} B</span>
      </div>
      <p v-if="endpoint.id === 'login' && result?.ok && values.Authorization" class="api-token-note">
        登录令牌已自动带入后续请求，刷新页面会清除令牌。
      </p>
      <ApiCode v-bind="displayed">
        <template v-if="result">
          <button :aria-pressed="view === 'body'" @click="view = 'body'">响应体</button>
          <button :aria-pressed="view === 'headers'" @click="view = 'headers'">响应头</button>
          <button :aria-pressed="view === 'example'" @click="view = 'example'">响应示例</button>
        </template>
        <template v-else>响应示例 <span class="api-sample-status">200</span></template>
      </ApiCode>
    </section>
  </aside>
</template>
