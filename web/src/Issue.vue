<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { Check, Download, Ticket } from '@lucide/vue'
import { all, ApiError, download, requestID, showError, useConsole, write, type Model, type Row } from './api'
import { dateTime, duration, label, money } from './format'
const emit = defineEmits<{ close: [] }>()
const state = useConsole()
const router = useRouter()
const visible = ref(true)
const plans = ref<Row[]>([])
const app = ref<number | undefined>(state.app)
const planID = ref<number>()
const quantity = ref(1)
const note = ref('')
const busy = ref(false)
const loading = ref(true)
const result = ref<Model['Batch']>()
const quote = ref<Model['Quote']>()
const error = ref('')
const choices = computed(() => plans.value.filter((p) => app.value === undefined || p.app_id === app.value))
const plan = computed(() => choices.value.find((p) => p.id === planID.value))
const benefits = computed(() => {
  const current = quote.value?.plan ?? plan.value
  if (!current) return ''
  const lines = Object.entries(current.features as Record<string, number>).map(
    ([key, value]) => key + ' ' + duration(value)
  )
  if (current.points) lines.push(current.points + ' 点')
  if (current.wallet_value) lines.push(money(current.wallet_value))
  return lines.join('，')
})
let requestKey = requestID()
all('plans', { enabled: 1 })
  .then((response) => {
    plans.value = response
    planID.value = choices.value[0]?.id
  })
  .catch(showError)
  .finally(() => (loading.value = false))
watch(app, () => (planID.value = choices.value[0]?.id))
function body() {
  return { plan_id: planID.value, quantity: quantity.value, note: note.value }
}
watch(
  [planID, quantity],
  (_, __, cleanup) => {
    quote.value = undefined
    error.value = ''
    requestKey = requestID()
    if (!planID.value || !quantity.value) return
    let valid = true
    const delay = setTimeout(async () => {
      try {
        const q = await write<Model['Quote']>('/quotes', body())
        if (valid) quote.value = q
      } catch (e) {
        if (valid) showError(e)
      }
    }, 180)
    cleanup(() => {
      valid = false
      clearTimeout(delay)
    })
  },
  { immediate: true }
)
watch(note, () => {
  requestKey = requestID()
})
function openPage(path: '/plans' | '/batches') {
  visible.value = false
  router.push({ path, query: { app_id: app.value ?? 0, new: path === '/plans' ? 1 : undefined } })
}
async function submit() {
  if (!quote.value || busy.value) return
  busy.value = true
  try {
    result.value = await write<Model['Batch']>(
      '/batches',
      { ...body(), version: quote.value.version },
      'POST',
      requestKey
    )
    state.reload()
  } catch (e) {
    if (e instanceof ApiError && ['PRICE_CHANGED', 'INSUFFICIENT_BALANCE'].includes(e.code)) {
      quote.value = await write<Model['Quote']>('/quotes', body())
      error.value = e.message
    } else showError(e)
  } finally {
    busy.value = false
  }
}
</script>
<template>
  <el-dialog
    v-model="visible"
    title="提卡"
    width="500px"
    :close-on-click-modal="false"
    :show-close="!busy"
    :close-on-press-escape="!busy"
    @closed="emit('close')"
  >
    <div v-if="result" class="batch-success">
      <span class="success-mark"><Check :size="30" /></span>
      <h2>成功生成 {{ result.quantity }} 张卡密</h2>
      <p>批次 #{{ result.batch_id }} · {{ dateTime(result.download_until) }} 前可下载</p>
      <el-button type="primary" @click="download('/batches/' + result.batch_id + '/download')">
        <Download :size="16" />
        下载卡密
      </el-button>
      <el-button @click="openPage('/batches')">查看提卡批次</el-button>
    </div>
    <el-form v-else label-position="top" v-loading="loading" :disabled="busy">
      <el-form-item label="应用">
        <el-select v-model="app" clearable filterable placeholder="全部应用">
          <el-option v-for="a in state.apps" :key="a.id" :label="a.name" :value="a.id" />
          <el-option v-if="state.admin" label="平台钱包" :value="0" />
        </el-select>
      </el-form-item>
      <el-form-item label="卡类">
        <el-select v-model="planID" placeholder="选择卡类" filterable>
          <el-option
            v-for="p in choices"
            :key="p.id"
            :value="p.id"
            :label="[p.app_name || '平台', p.name, label(p.kind)].join(' · ')"
          />
        </el-select>
        <span v-if="plan" class="muted">{{ benefits }}</span>
      </el-form-item>
      <el-alert v-if="!loading && !choices.length" type="info" :closable="false" title="当前范围没有可提卡类">
        <el-button v-if="state.admin" link type="primary" @click="openPage('/plans')">
          创建卡类
        </el-button>
      </el-alert>
      <el-form-item label="提卡数量">
        <el-input-number v-model="quantity" :min="1" :max="1000" :precision="0" />
        <small class="muted">每单最多 1,000 张</small>
      </el-form-item>
      <el-form-item label="备注">
        <el-input v-model="note" placeholder="选填，可用于搜索批次" maxlength="150" />
      </el-form-item>
      <div v-if="quote" class="quote">
        <div v-if="!state.admin">
          <span>实际单价</span>
          <b>{{ money(quote.unit_price) }}</b>
        </div>
        <div>
          <span>{{ state.admin ? '平台发卡' : '本次扣款' }}</span>
          <strong>{{ money(quote.total) }}</strong>
        </div>
        <div v-if="!state.admin">
          <span>预计余额</span>
          <b :class="{ negative: quote.remaining < 0 }">
            {{ money(quote.balance) }} → {{ money(quote.remaining) }}
          </b>
        </div>
      </div>
      <el-alert
        v-if="error || (quote && quote.remaining < 0)"
        type="warning"
        :closable="false"
        :title="error || '余额不足，请减少数量或充值'"
      />
    </el-form>
    <template v-if="!result" #footer>
      <el-button @click="visible = false" :disabled="busy">取消</el-button>
      <el-button type="primary" :loading="busy" :disabled="!quote || quote.remaining < 0" @click="submit">
        <Ticket :size="16" />
        确认提卡
      </el-button>
    </template>
  </el-dialog>
</template>
