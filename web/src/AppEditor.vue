<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { ElMessage } from 'element-plus'
import {
  Check,
  Clock3,
  Coins,
  Layers,
  Rocket,
  Tickets,
  UserPlus,
  ChevronRight,
  KeyRound,
  UserRound,
  Split,
} from '@lucide/vue'
import { confirmAction, showError, write, type Model, type Row } from './api'
import { label, loginNames } from './format'
import DurationInput from './DurationInput.vue'
import Features from './Features.vue'

const props = defineProps<{ row?: Row }>()
const emit = defineEmits<{
  close: []
  saved: [app: Model['App']]
  open: [action: string, app: Model['App']]
}>()
const visible = ref(true)
const busy = ref(false)
const tab = ref('basic')
const created = ref<Model['App']>()
const fields = ref<InstanceType<typeof Features>>()
const tabs = [
  { id: 'basic', label: '基本信息' },
  { id: 'billing', label: '计费方式' },
  { id: 'login', label: '登录与设备' },
  { id: 'registration', label: '注册与试用' },
  { id: 'notice', label: '公告与配置' },
]
const modes = [
  { value: 'time', icon: Clock3, description: '按有效期或在线时长使用' },
  { value: 'points', icon: Coins, description: '按功能扣点，零点也可登录' },
  { value: 'mixed', icon: Layers, description: '有效期内按指定功能扣点' },
] as const
const loginModes = [
  { value: 'card', icon: KeyRound, description: '用卡密直接登录，首次登录激活' },
  { value: 'account', icon: UserRound, description: '账号登录，可用充值卡续费' },
  { value: 'both', icon: Split, description: '用户可选卡密或账号密码登录' },
] as const
const application = reactive<Model['App']>({
  name: props.row?.name ?? '',
  code: props.row?.code ?? '',
  status: props.row?.status ?? 'normal',
  policy: {
    login_mode: 'card',
    billing_mode: 'time',
    time_cards: 'both',
    notice: '',
    data: '',
    heartbeat: 60,
    lease: 180,
    sessions: 1,
    replace: true,
    devices: 0,
    unbind: true,
    unbind_points: 0,
    unbind_seconds: 0,
    unbind_online_seconds: 0,
    register: false,
    reg_limit: 3,
    reg_hours: 24,
    gift_seconds: 0,
    gift_online_seconds: 0,
    gift_points: 0,
    trial_seconds: 0,
    trial_online_seconds: 0,
    trial_points: 0,
    trial_hours: 24,
    costs: {},
    cost_requires_grant: {},
    ...JSON.parse(JSON.stringify(props.row?.policy ?? {})),
  },
})
const p = application.policy
const hasAccounts = computed(() => p.login_mode !== 'card')
const visibleTabs = computed(() => tabs.filter((item) => item.id !== 'registration' || hasAccounts.value))
const nextActions = computed(() => [
  { key: 'plans', text: p.login_mode === 'card' ? '创建登录卡类' : '创建卡类', icon: Tickets },
  ...(hasAccounts.value ? [{ key: 'users', text: '开通用户', icon: UserPlus }] : []),
  { key: 'publish', text: '发布首版', icon: Rocket },
])
const calendar = computed(() => p.billing_mode !== 'points' && p.time_cards !== 'online')
const metered = computed(() => p.billing_mode !== 'points' && p.time_cards !== 'calendar')
const points = computed(() => p.billing_mode !== 'time')
const title = computed(() => {
  if (created.value) return '应用已创建'
  return props.row ? '应用设置 · ' + props.row.name : '创建应用'
})

function valid() {
  if (!application.name || !/^[a-zA-Z0-9][a-zA-Z0-9_-]{0,47}$/.test(application.code)) {
    tab.value = 'basic'
    ElMessage.warning('请填写名称和有效的应用编号，编号以字母或数字开头，可包含短横线和下划线')
    return false
  }
  if (points.value && !fields.value?.valid()) {
    tab.value = 'billing'
    ElMessage.warning('请填写唯一的功能标识和每次消费的点数')
    return false
  }
  if (!p.heartbeat || !p.lease || p.lease < p.heartbeat * 2) {
    tab.value = 'login'
    ElMessage.warning('会话有效期至少为心跳间隔的两倍')
    return false
  }
  return true
}

function policyForSave(): Model['Policy'] {
  const policy = { ...p }
  if (!calendar.value) policy.gift_seconds = policy.trial_seconds = policy.unbind_seconds = 0
  if (!metered.value) {
    policy.gift_online_seconds = policy.trial_online_seconds = policy.unbind_online_seconds = 0
  }
  if (!points.value) {
    policy.gift_points = policy.trial_points = policy.unbind_points = 0
    policy.costs = {}
    policy.cost_requires_grant = {}
  }
  return policy
}

async function previewChanges(row: Row, policy: Model['Policy']) {
  const old = row.policy
  const changes = ['新设置保存后立即生效。']
  const billingChanged = policy.billing_mode !== old.billing_mode || policy.time_cards !== old.time_cards
  const loginChanged = policy.login_mode !== old.login_mode
  if (billingChanged || loginChanged) {
    const impact = await write<Model['BillingImpact']>('/apps/' + row.id + '/billing-preview', {
      login_mode: policy.login_mode,
      billing_mode: policy.billing_mode,
      time_cards: policy.time_cards,
    })
    if (loginChanged) {
      changes.push(loginNames[old.login_mode] + ' → ' + loginNames[policy.login_mode!])
      if (policy.login_mode !== 'both') {
        changes.push(
          '将暂停 ' +
            impact.affected_users +
            ' 名用户登录，结束 ' +
            impact.affected_sessions +
            ' 个在线会话。',
          '暂停 ' +
            impact.affected_cards +
            ' 张未用卡和 ' +
            impact.affected_plans +
            ' 个在售卡类。原有数据和权益保留，切回后可继续使用。'
        )
      } else {
        changes.push('受影响的在线会话 ' + impact.affected_sessions + ' 个。')
      }
      if (
        policy.login_mode === 'both' ||
        impact.resumed_users ||
        impact.resumed_cards ||
        impact.resumed_plans
      ) {
        const method = old.login_mode === 'account' ? '卡密登录' : '账号密码登录'
        changes.push(
          '重新开放' +
            method +
            '，涉及 ' +
            impact.resumed_users +
            ' 名用户、' +
            impact.resumed_cards +
            ' 张未用卡和 ' +
            impact.resumed_plans +
            ' 个卡类。'
        )
      }
    }
    if (billingChanged) {
      changes.push(
        '现有 ' +
          impact.users +
          ' 名用户中，' +
          impact.calendar_users +
          ' 人有自然时间，' +
          impact.online_users +
          ' 人有在线时长，' +
          impact.point_users +
          ' 人有点数。',
        impact.unused_cards + ' 张未用卡按原权益兑现。',
        impact.active_plans + ' 个在售卡类中，' + impact.paused_plans + ' 个与新规则冲突的卡类将暂停提卡。',
        '注册、试用和解绑仅保留所选计费方式下的配置。'
      )
      if (old.billing_mode === 'points' && policy.billing_mode !== 'points') {
        changes.push(
          '原点数用户可登录至原有点数用完。' +
            impact.need_time +
            ' 名用户在正常运营时需要先补充时间才能登录。'
        )
      }
      if (policy.billing_mode === 'points') changes.push('零点用户也可登录，暂停扣在线时长。')
      if (policy.billing_mode === 'time' && old.billing_mode !== 'time')
        changes.push('已售点数仍按切换前的功能价格使用。')
    }
  }
  if (application.status === 'stopped') {
    changes.push('停运会结束所有在线会话。')
  } else {
    if (policy.devices > 0 && (!old.devices || policy.devices < old.devices)) {
      changes.push('按绑定先后保留前 ' + policy.devices + ' 台设备，未绑定及超限设备将下线。')
    }
    if (policy.sessions < old.sessions) {
      changes.push(
        '每位用户仅保留' + (policy.replace ? '最新' : '最早') + '的 ' + policy.sessions + ' 个会话。'
      )
    }
  }
  await confirmAction(changes.join('\n'), '保存应用设置')
}

async function save() {
  if (busy.value || created.value || !valid()) return
  busy.value = true
  try {
    const policy = policyForSave()
    const row = props.row
    if (row) await previewChanges(row, policy)
    const result = await write<Model['App']>(
      row ? '/apps/' + row.id : '/apps',
      { ...application, policy },
      row ? 'PUT' : 'POST'
    )
    emit('saved', result)
    if (row) {
      ElMessage.success('应用设置已保存')
      visible.value = false
    } else {
      created.value = result
    }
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
    <div v-if="created" class="app-created">
      <span class="success-mark"><Check :size="26" /></span>
      <h2>{{ created.name }}</h2>
      <p class="muted">
        {{ created.code }} · {{ loginNames[created.policy.login_mode!] }} ·
        {{ label(created.policy.billing_mode) }}
      </p>
      <div class="app-choices">
        <button
          v-for="item in nextActions"
          :key="item.key"
          type="button"
          @click="emit('open', item.key, created)"
        >
          <component :is="item.icon" :size="20" />
          <b>{{ item.text }}</b>
          <ChevronRight :size="16" class="push" />
        </button>
      </div>
    </div>
    <el-form v-else label-position="top" :disabled="busy" @submit.prevent="save">
      <el-tabs v-model="tab" class="app-tabs">
        <el-tab-pane v-for="item in visibleTabs" :key="item.id" :label="item.label" :name="item.id" />
      </el-tabs>
      <div v-show="tab === 'basic'">
        <div class="columns">
          <el-form-item label="应用名称" required>
            <el-input v-model.trim="application.name" placeholder="填写软件名称" autofocus />
          </el-form-item>
          <el-form-item label="应用编号" required>
            <el-input
              v-model.trim="application.code"
              :disabled="!!row"
              placeholder="客户端接入使用，如 desktop"
              maxlength="48"
            />
          </el-form-item>
        </div>
        <el-form-item label="运营状态">
          <el-radio-group v-model="application.status">
            <el-radio-button label="正常运营" value="normal" />
            <el-radio-button label="免费运营" value="free" />
            <el-radio-button label="停止运营" value="stopped" />
          </el-radio-group>
        </el-form-item>
        <div class="section-title"><h3>登录方式</h3></div>
        <div class="app-choices">
          <button
            v-for="mode in loginModes"
            :key="mode.value"
            type="button"
            :disabled="busy"
            :aria-pressed="p.login_mode === mode.value"
            @click="p.login_mode = mode.value"
          >
            <component :is="mode.icon" :size="19" />
            <b>{{ loginNames[mode.value] }}</b>
            <Check v-if="p.login_mode === mode.value" class="push" :size="17" />
            <small>{{ mode.description }}</small>
          </button>
        </div>
      </div>
      <div v-show="tab === 'billing' || tab === 'basic'">
        <div class="section-title">
          <h3>计费方式</h3>
          <el-button v-if="tab === 'basic'" link type="primary" @click="tab = 'billing'">
            计费设置 <ChevronRight :size="15" />
          </el-button>
        </div>
        <div class="app-choices">
          <button
            v-for="mode in modes"
            :key="mode.value"
            type="button"
            :disabled="busy"
            :aria-pressed="p.billing_mode === mode.value"
            @click="p.billing_mode = mode.value"
          >
            <component :is="mode.icon" :size="19" />
            <b>{{ label(mode.value) }}</b>
            <Check v-if="p.billing_mode === mode.value" class="push" :size="17" />
            <small>{{ mode.description }}</small>
          </button>
        </div>
        <el-form-item v-if="p.billing_mode !== 'points'" label="允许销售的时间卡">
          <el-radio-group v-model="p.time_cards">
            <el-radio-button label="自然时间" value="calendar" />
            <el-radio-button label="在线时长" value="online" />
            <el-radio-button label="两种都支持" value="both" />
          </el-radio-group>
        </el-form-item>
        <p v-if="calendar && metered" class="muted">
          优先使用自然时间，到期后再扣在线时长。多台设备同时在线按账号计一次。
        </p>
        <p v-else-if="calendar" class="muted">自然时间从账号开通、充值或登录卡激活时起连续计算。</p>
        <p v-else-if="metered" class="muted">
          在线时长按账号累计，退出后暂停，异常断线计至最后一次许可截止。
        </p>
        <p v-else-if="tab === 'basic'" class="muted">在「计费设置」中添加需扣点的功能和每次的点数。</p>
        <div v-show="points && tab === 'billing'">
          <h3>功能扣点</h3>
          <p class="muted">每次使用按设置扣点。勾选「另需功能授权」后，用户还需持有该功能的有效授权。</p>
          <Features ref="fields" v-model="p.costs" v-model:requirements="p.cost_requires_grant" cost />
        </div>
        <div v-if="metered && tab === 'billing'" class="rule-note">
          主动退出立即停计，异常断线最多计至最后一次取得的
          {{ p.lease }} 秒会话许可截止。免费运营时暂停扣在线时长。
        </div>
      </div>
      <template v-if="tab === 'login'">
        <div class="columns">
          <el-form-item label="心跳间隔（秒）">
            <el-input-number v-model="p.heartbeat" :min="5" :max="3600" :precision="0" />
          </el-form-item>
          <el-form-item label="会话有效期（秒）">
            <el-input-number v-model="p.lease" :min="p.heartbeat * 2" :max="86400" :precision="0" />
          </el-form-item>
          <el-form-item label="允许同时在线数">
            <el-input-number v-model="p.sessions" :min="1" :max="100" :precision="0" />
          </el-form-item>
          <el-form-item label="在线数达到上限时">
            <el-select v-model="p.replace">
              <el-option :value="true" label="挤下最早会话" />
              <el-option :value="false" label="拒绝新登录" />
            </el-select>
          </el-form-item>
          <el-form-item label="绑定设备上限（0 关闭）">
            <el-input-number v-model="p.devices" :min="0" :max="100" :precision="0" />
          </el-form-item>
          <el-form-item label="允许自助解绑"><el-switch v-model="p.unbind" /></el-form-item>
        </div>
        <template v-if="p.unbind">
          <h3>每次解绑扣除</h3>
          <div class="columns">
            <el-form-item v-if="calendar" label="自然时间">
              <DurationInput v-model="p.unbind_seconds" label="解绑扣除自然时间" />
            </el-form-item>
            <el-form-item v-if="metered" label="在线时长">
              <DurationInput v-model="p.unbind_online_seconds" label="解绑扣除在线时长" />
            </el-form-item>
            <el-form-item v-if="points" label="点数"
              ><el-input-number v-model="p.unbind_points" :min="0" :precision="0"
            /></el-form-item>
          </div>
        </template>
      </template>
      <template v-if="tab === 'registration' && hasAccounts">
        <el-switch v-model="p.register" active-text="开放客户端注册" />
        <template v-if="p.register">
          <div class="columns registration-fields">
            <el-form-item label="同设备注册次数（0 不限）">
              <el-input-number v-model="p.reg_limit" :min="0" :max="1000" :precision="0" />
            </el-form-item>
            <el-form-item label="注册统计周期（小时）">
              <el-input-number v-model="p.reg_hours" :min="1" :max="87600" :precision="0" />
            </el-form-item>
            <el-form-item v-if="calendar" label="注册赠送自然时间">
              <DurationInput v-model="p.gift_seconds" label="注册赠送自然时间" />
            </el-form-item>
            <el-form-item v-if="metered" label="注册赠送在线时长">
              <DurationInput v-model="p.gift_online_seconds" label="注册赠送在线时长" />
            </el-form-item>
            <el-form-item v-if="points" label="注册赠送点数"
              ><el-input-number v-model="p.gift_points" :min="0" :precision="0"
            /></el-form-item>
          </div>
        </template>
        <h3>账号试用</h3>
        <div class="columns">
          <el-form-item v-if="calendar" label="试用自然时间">
            <DurationInput v-model="p.trial_seconds" label="试用自然时间" />
          </el-form-item>
          <el-form-item v-if="metered" label="试用在线时长">
            <DurationInput v-model="p.trial_online_seconds" label="试用在线时长" />
          </el-form-item>
          <el-form-item v-if="points" label="试用点数"
            ><el-input-number v-model="p.trial_points" :min="0" :precision="0"
          /></el-form-item>
          <el-form-item label="试用间隔（小时）">
            <el-input-number v-model="p.trial_hours" :min="1" :max="87600" :precision="0" />
          </el-form-item>
        </div>
        <p class="muted">试用权益全部设为 0 时关闭试用。</p>
      </template>
      <template v-if="tab === 'notice'">
        <el-form-item label="客户端公告">
          <el-input v-model="p.notice" type="textarea" :rows="5" placeholder="用户启动软件时看到的公告" />
        </el-form-item>
        <el-form-item label="公共配置数据">
          <el-input v-model="p.data" type="textarea" :rows="5" placeholder="随应用配置下发给客户端" />
        </el-form-item>
      </template>
    </el-form>
    <template #footer>
      <el-button v-if="created" @click="visible = false">完成</el-button>
      <template v-else>
        <el-button :disabled="busy" @click="visible = false">取消</el-button>
        <el-button type="primary" :loading="busy" @click="save">{{
          row ? '保存修改' : '创建应用'
        }}</el-button>
      </template>
    </template>
  </el-dialog>
</template>
