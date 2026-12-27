<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { confirmAction, showError, useConsole, write, type Model, type Row } from './api'
import { benefits, label } from './format'
import Features from './Features.vue'
import DurationInput from './DurationInput.vue'

const props = defineProps<{ type: 'plans' | 'users'; row?: Row }>()
const emit = defineEmits<{ close: []; saved: [appID: number]; issue: [plan: Model['Plan']] }>()
const state = useConsole()
const visible = ref(true)
const busy = ref(false)
const forPlan = props.type === 'plans'
const apps = computed(() => state.apps.filter((item) => forPlan || item.login_mode !== 'card'))
const row = props.row
const title = forPlan ? (row ? '编辑卡类' : '创建卡类') : '开通用户'
const appID = ref<number | undefined>(
  row?.app_id || state.app || (apps.value.length === 1 ? apps.value[0].id : undefined)
)
const app = computed(() => apps.value.find((item) => item.id === appID.value))
const kind = ref<Model['Plan']['kind']>(
  row?.kind || (forPlan && app.value?.login_mode !== 'account' ? 'single' : 'recharge')
)
const wallet = computed(() => forPlan && kind.value === 'wallet')
const name = ref<string>(row?.name || '')
const prefix = ref<string>(row?.prefix || '')
const enabled = ref<boolean>(row?.enabled ?? true)
const price = ref<number>((row?.price ?? 3000) / 100)
const faceValue = ref<number>((row?.wallet_value ?? 10000) / 100)
const password = ref('')
const note = ref('')
const mode = computed(() => app.value?.billing_mode)
const canCalendar = computed(() => mode.value !== 'points' && app.value?.time_cards !== 'online')
const canOnline = computed(() => mode.value !== 'points' && app.value?.time_cards !== 'calendar')
const showPoints = computed(() => mode.value !== 'time')
const calendar = ref<number>(row?.features?.['app.run'] || 0)
const online = ref<number>(row?.online_seconds || 0)
const points = ref<number>(row?.points || 0)
const choices = computed(() => {
  const options = []
  if (canCalendar.value) options.push({ key: 'calendar', text: '自然时间' })
  if (canOnline.value) options.push({ key: 'online', text: '在线时长' })
  if (canCalendar.value && canOnline.value) options.push({ key: 'both', text: '两种时间' })
  if (mode.value === 'mixed' && kind.value === 'recharge') options.push({ key: 'points', text: '仅点数' })
  return options
})
function initialChoice() {
  if (online.value) return calendar.value ? 'both' : 'online'
  if (points.value && !calendar.value) return 'points'
  return choices.value[0]?.key
}
const choice = ref(initialChoice())
const showCalendar = computed(
  () => canCalendar.value && (!forPlan || choice.value === 'calendar' || choice.value === 'both')
)
const showOnline = computed(
  () => canOnline.value && (!forPlan || choice.value === 'online' || choice.value === 'both')
)
const calendarInput = ref<InstanceType<typeof DurationInput>>()
const onlineInput = ref<InstanceType<typeof DurationInput>>()
const fields = ref<InstanceType<typeof Features>>()
const advanced = ref<string[]>([])
const extras = ref<Record<string, number>>({ ...row?.features })
delete extras.value['app.run']
if (Object.keys(extras.value).length) advanced.value = ['features']

const presets = [
  { text: '小时卡', seconds: 3600 },
  { text: '日卡', seconds: 86400 },
  { text: '周卡', seconds: 7 * 86400 },
  { text: '月卡', seconds: 30 * 86400 },
  { text: '季卡', seconds: 90 * 86400 },
  { text: '年卡', seconds: 365 * 86400 },
]
const custom = ref(false)
function defaults() {
  choice.value = choices.value[0]?.key
  calendar.value = canCalendar.value ? 30 * 86400 : 0
  online.value = canOnline.value && (forPlan || !canCalendar.value) ? 10 * 3600 : 0
  points.value = mode.value === 'points' && forPlan ? 100 : 0
  custom.value = false
  extras.value = {}
}
if (!row) defaults()
watch(appID, () => {
  if (forPlan && !row) kind.value = app.value?.login_mode === 'account' ? 'recharge' : 'single'
  defaults()
})
watch(
  choices,
  (options) => {
    if (!options.some((item) => item.key === choice.value)) choice.value = options[0]?.key
  },
  { immediate: true }
)
watch(choice, (value) => {
  custom.value = false
  if (value === 'points' && !points.value) points.value = 100
})

function chooseDuration(seconds?: number) {
  const field = showCalendar.value ? calendarInput.value : onlineInput.value
  custom.value = !seconds
  if (seconds) field?.preset(seconds)
  else field?.focus()
}

const presetValue = computed(() => (showCalendar.value ? calendar.value : online.value))
const customSelected = computed(
  () => custom.value || !presets.some((preset) => preset.seconds === presetValue.value)
)
const contents = computed(() => {
  const features: Record<string, number> = wallet.value ? {} : { ...extras.value }
  if (showCalendar.value && !wallet.value && calendar.value > 0) features['app.run'] = calendar.value
  return {
    features,
    points: !wallet.value && showPoints.value ? points.value || 0 : 0,
    online_seconds: !wallet.value && showOnline.value ? online.value : 0,
  }
})
const description = computed(() => {
  if (!forPlan) return '从开户时起生效'
  return kind.value === 'single' ? '直接用卡密登录，首次成功时激活' : '核销时叠加到账号'
})

function valid() {
  if (!wallet.value && !app.value) {
    ElMessage.warning('请选择所属应用')
    return false
  }
  if (!name.value || (!forPlan && !password.value)) {
    ElMessage.warning(forPlan ? '请填写卡类名称' : '请填写用户名与密码')
    return false
  }
  if (!wallet.value && fields.value && !fields.value.valid()) {
    advanced.value = ['features']
    ElMessage.warning('请填写唯一的功能标识和时长，软件使用期限请在上方设置')
    return false
  }
  if (forPlan && !wallet.value && benefits(contents.value) === '—') {
    ElMessage.warning('至少选择一项卡内权益')
    return false
  }
  if (
    forPlan &&
    kind.value === 'single' &&
    !(
      contents.value.features['app.run'] ||
      contents.value.online_seconds ||
      (mode.value === 'points' && contents.value.points)
    )
  ) {
    ElMessage.warning(mode.value === 'points' ? '登录卡需包含点数' : '登录卡需包含软件使用期限或在线时长')
    return false
  }
  return true
}

async function save(issue = false) {
  if (busy.value || !valid()) return
  busy.value = true
  try {
    if (forPlan) {
      const plan: Model['Plan'] = {
        app_id: wallet.value ? 0 : appID.value!,
        name: name.value,
        prefix: prefix.value,
        enabled: enabled.value,
        kind: kind.value,
        price: wallet.value ? 0 : Math.round(price.value * 100),
        wallet_value: wallet.value ? Math.round(faceValue.value * 100) : 0,
        ...contents.value,
      }
      if (row) await confirmAction('修改将用于后续提卡，已生成卡密按原权益兑换。', '保存卡类')
      const saved = await write<Model['Plan']>(
        row ? '/plans/' + row.id : '/plans',
        plan,
        row ? 'PUT' : 'POST'
      )
      if (issue) emit('issue', saved)
    } else {
      const user: Model['NewUser'] = {
        app_id: appID.value!,
        username: name.value,
        password: password.value,
        note: note.value,
        ...contents.value,
      }
      await write('/users', user)
    }
    ElMessage.success(forPlan ? '卡类已保存' : '用户已开通')
    emit('saved', wallet.value ? 0 : appID.value!)
    visible.value = false
  } catch (e) {
    showError(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <el-dialog
    v-model="visible"
    :title="title"
    width="760px"
    align-center
    class="editor-dialog"
    :close-on-click-modal="false"
    :close-on-press-escape="!busy"
    :show-close="!busy"
    @closed="emit('close')"
  >
    <el-form label-position="top" :disabled="busy" @submit.prevent="save()">
      <el-form-item v-if="!wallet" label="所属应用" required>
        <el-select v-model="appID" filterable placeholder="选择应用" :disabled="!!row">
          <el-option
            v-for="a in apps"
            :key="a.id"
            :value="a.id"
            :label="a.name + ' · ' + label(a.billing_mode)"
          />
        </el-select>
      </el-form-item>
      <template v-if="forPlan">
        <el-form-item label="使用方式">
          <el-radio-group v-model="kind" :disabled="!!row">
            <el-radio-button v-if="app?.login_mode !== 'account'" value="single" label="登录卡" />
            <el-radio-button v-if="app?.login_mode !== 'card'" value="recharge" label="账号充值卡" />
            <el-radio-button value="wallet" label="代理充值卡" />
          </el-radio-group>
        </el-form-item>
        <div class="columns">
          <el-form-item label="卡类名称" required>
            <el-input v-model.trim="name" placeholder="如专业版月卡" />
          </el-form-item>
          <el-form-item v-if="wallet" label="代理钱包面额（元）" required>
            <el-input-number v-model="faceValue" :min="0.01" :precision="2" controls-position="right" />
          </el-form-item>
          <el-form-item v-else label="卡类标价（元，计算代理进价）" required>
            <el-input-number v-model="price" :min="0.01" :precision="2" controls-position="right" />
          </el-form-item>
          <el-form-item label="卡密前缀">
            <el-input v-model.trim="prefix" placeholder="可选，字母、数字或短横线" maxlength="12" />
          </el-form-item>
          <el-form-item label="允许提卡"><el-switch v-model="enabled" /></el-form-item>
        </div>
        <p v-if="wallet" class="rule-note">代理兑换后，面额将直接计入代理钱包。</p>
      </template>
      <template v-else>
        <div class="columns">
          <el-form-item label="用户名" required><el-input v-model.trim="name" /></el-form-item>
          <el-form-item label="登录密码" required>
            <el-input
              v-model="password"
              type="password"
              show-password
              placeholder="至少 8 字节"
              autocomplete="new-password"
            />
          </el-form-item>
        </div>
        <el-form-item label="备注"><el-input v-model="note" maxlength="150" /></el-form-item>
      </template>

      <template v-if="app && !wallet">
        <div class="section-title">
          <h3>{{ forPlan ? '卡内权益' : '初始权益' }}</h3>
          <span class="muted">{{ description }}</span>
        </div>
        <el-form-item v-if="forPlan && choices.length > 1" class="benefit-modes">
          <el-radio-group v-model="choice" aria-label="卡内计时方式">
            <el-radio-button v-for="item in choices" :key="item.key" :value="item.key" :label="item.text" />
          </el-radio-group>
        </el-form-item>
        <div v-if="forPlan && (showCalendar || showOnline)" class="presets">
          <button
            v-for="preset in presets"
            :key="preset.text"
            type="button"
            :disabled="busy"
            :aria-pressed="!customSelected && presetValue === preset.seconds"
            @click="chooseDuration(preset.seconds)"
          >
            {{ preset.text }}
          </button>
          <button type="button" :disabled="busy" :aria-pressed="customSelected" @click="chooseDuration()">
            自定义
          </button>
        </div>
        <div class="columns">
          <el-form-item v-if="showCalendar" label="软件使用期限（自然时间）">
            <DurationInput
              :key="appID"
              ref="calendarInput"
              v-model="calendar"
              label="软件使用期限"
              :initial-unit="86400"
            />
          </el-form-item>
          <el-form-item v-if="showOnline" label="累计在线时长">
            <DurationInput :key="appID" ref="onlineInput" v-model="online" label="累计在线时长" />
          </el-form-item>
          <el-form-item v-if="showPoints" :label="forPlan ? '到账点数' : '初始点数'">
            <el-input-number v-model="points" :precision="0" :min="0" controls-position="right" />
          </el-form-item>
        </div>
        <p v-if="showOnline && showCalendar" class="muted">
          填 0 可关闭对应权益。两种时间都有时，先用自然时间，到期后再扣在线时长。
        </p>
        <p v-else-if="forPlan && choice === 'points' && mode === 'mixed'" class="muted">
          这张卡只充值点数，启动软件还需要有效的使用时间。
        </p>
        <p v-else-if="showOnline" class="muted">累计在线时长按账号计时，退出后暂停。</p>
        <el-collapse v-model="advanced" class="advanced-features">
          <el-collapse-item title="高级授权 · 指定功能" name="features">
            <Features :key="appID" ref="fields" v-model="extras" />
          </el-collapse-item>
        </el-collapse>
        <div class="quote benefits-summary">
          <div>
            <span>用户获得</span><b>{{ benefits(contents) }}</b>
          </div>
        </div>
      </template>
    </el-form>
    <template #footer>
      <el-button :disabled="busy" @click="visible = false">取消</el-button>
      <el-button :type="forPlan && !row && enabled ? 'default' : 'primary'" :loading="busy" @click="save()">{{
        row ? '保存修改' : title
      }}</el-button>
      <el-button v-if="forPlan && !row && enabled" type="primary" :loading="busy" @click="save(true)"
        >保存并提卡</el-button
      >
    </template>
  </el-dialog>
</template>
