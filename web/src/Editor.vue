<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { Plus, X } from '@lucide/vue'
import { all, confirmAction, requestID, showError, useConsole, write, type Model, type Row } from './api'
import { money } from './format'
import Features from './Features.vue'

const props = defineProps<{ type: string; row?: Row }>()
const emit = defineEmits<{ close: []; saved: [] }>()
const state = useConsole()
const visible = ref(true)
const busy = ref(false)
const fields = ref<InstanceType<typeof Features>>()
const requestKey = requestID()
const titles: Record<string, string> = {
  apps: props.row ? '应用设置' : '创建应用',
  users: '开通用户',
  plans: props.row ? '编辑卡类' : '创建卡类',
  agents: props.row ? '代理设置' : '开通代理',
  bulletin: '代理公告',
  denylist: '加入黑名单',
  funds: state.admin ? '平台入账' : '划拨给下级',
  redeem: '代理卡充值',
  refund: '冲正提卡单',
  reverse: '冲正流水',
  void: '作废卡密',
}
const title = titles[props.type]
const submitLabel = computed(() => {
  if (props.type === 'bulletin') return '保存公告'
  if (props.row && ['agents', 'plans', 'apps'].includes(props.type)) return '保存修改'
  return '确认' + title
})

const row = props.row ?? {}
const selected = state.app ?? (state.apps.length === 1 ? state.apps[0].id : undefined)
const application = reactive<Model['App']>({
  code: row.code || '',
  name: row.name || '',
  status: row.status || 'normal',
  policy: row.policy
    ? JSON.parse(JSON.stringify(row.policy))
    : {
        version: '1.0.0',
        force_update: false,
        update_url: '',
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
        register: false,
        reg_limit: 3,
        reg_hours: 24,
        gift_seconds: 0,
        gift_points: 0,
        trial_seconds: 0,
        trial_hours: 24,
        costs: {},
      },
})
const p = application.policy
const user = reactive<Model['NewUser']>({
  app_id: selected,
  username: '',
  password: '',
  note: '',
  features: { 'app.run': 2592000 },
  points: 0,
})
const plan = reactive<Model['Plan']>({
  app_id: row.app_id ?? selected,
  kind: row.kind || 'recharge',
  name: row.name || '',
  enabled: row.enabled ?? true,
  prefix: row.prefix || '',
  price: row.price ?? 3000,
  wallet_value: row.wallet_value || 0,
  points: row.points || 0,
  features: { ...(row.features ?? { 'app.run': 2592000 }) },
})
const availablePermissions = [
  { value: 'issue', name: '提卡与交付' },
  { value: 'cards', name: '作废和补发' },
  { value: 'users', name: '用户与会话管理' },
  { value: 'grants', name: '调整授权和点数' },
  { value: 'freeze', name: '冻结和解冻' },
  { value: 'kick', name: '强制下线' },
  { value: 'unbind', name: '清除设备绑定' },
  { value: 'agents', name: '下级管理' },
  { value: 'funds', name: '下级划拨' },
  { value: 'reports', name: '查看统计' },
  { value: 'audit', name: '查看审计日志' },
].filter((entry) => state.can(entry.value))
const agent = reactive<Model['Agent']>({
  username: row.username || '',
  password: '',
  parent_id: row.parent_id || (state.admin ? 0 : state.actor!.id),
  permissions: row.permissions?.slice() || ['issue', 'users', 'reports'].filter(state.can),
  scope: row.scope || 'self',
  disabled: row.disabled || false,
  rate_bp: row.rate_bp ?? (state.admin ? 10000 : Math.max(state.actor!.rate_bp, state.actor!.child_rate_bp)),
  share_margin: row.share_margin || false,
  opening_fee: row.opening_fee ?? 0,
  opening_bonus: row.opening_bonus ?? 0,
  child_rate_bp: row.child_rate_bp ?? 10000,
  transfer_bp: row.transfer_bp ?? 10000,
  expected_fee: state.admin ? 0 : state.actor!.opening_fee,
  apps: row.apps?.slice() || (state.app ? [state.app] : []),
  prices: row.prices?.map((rule: Model['Price']) => ({ ...rule })) || [],
  note: row.note || '',
})
const parents = ref<Row[]>([])
const plans = ref<Row[]>([])
const loadingOptions = ref(props.type === 'agents' && state.admin)
if (loadingOptions.value) {
  Promise.all([all('agents', { parent_id: 0 }), all('plans')])
    .then(([agents, catalog]) => {
      parents.value = agents.filter((a) => a.id !== row.id)
      plans.value = catalog.filter((p) => p.kind !== 'wallet')
      loadingOptions.value = false
    })
    .catch((error) => {
      showError(error)
      visible.value = false
    })
}
const allowedApps = computed(() => {
  const parent = parents.value.find((a) => a.id === agent.parent_id)
  return state.apps.filter((a) => !parent || parent.apps.includes(a.id))
})
const deny = reactive({ app_id: selected, kind: 'device', value: '', expires_at: '', reason: '' })
const bulletin = ref(state.bulletin)
const reason = ref('')
const amount = ref(0)
const cost = computed(() =>
  Math.max(1, Math.round((Math.round(amount.value * 100) * state.actor!.transfer_bp) / 10000))
)
const card = ref('')
const replace = ref(false)
function validate() {
  if (
    (props.type === 'users' && !user.app_id) ||
    (props.type === 'plans' && plan.kind !== 'wallet' && !plan.app_id) ||
    (props.type === 'denylist' && !deny.app_id)
  ) {
    ElMessage.warning('请选择所属应用')
    return false
  }
  if (fields.value && !fields.value.valid()) {
    ElMessage.warning('请填写有效的功能标识和正整数，标识须唯一')
    return false
  }
  if (props.type === 'agents' && agent.prices.some((p) => !p.plan_id || (!p.disabled && !p.price))) {
    ElMessage.warning('请选择卡类并填写独立进价或禁售')
    return false
  }
  return true
}
async function save() {
  if (busy.value || loadingOptions.value || !validate()) return
  busy.value = true
  try {
    const updating = !!props.row
    const path = '/' + props.type + (updating ? '/' + row.id : '')
    const method = updating ? 'PUT' : 'POST'
    switch (props.type) {
      case 'apps':
        if (updating) {
          const impact = ['新策略将在保存后生效。']
          if (application.status === 'stopped') {
            impact.push('停运会结束所有在线会话。')
          } else {
            const old = row.policy
            if (p.devices > 0 && (!old.devices || p.devices < old.devices)) {
              impact.push('按绑定先后保留前 ' + p.devices + ' 台设备的使用权，未绑定及超限设备将下线。')
            }
            if (p.sessions < old.sessions) {
              impact.push('每位用户仅保留' + (p.replace ? '最新' : '最早') + '的 ' + p.sessions + ' 个会话。')
            }
          }
          await confirmAction(impact.join(''), '保存应用设置')
        }
        await write(path, application, method)
        break
      case 'plans': {
        const data =
          plan.kind === 'wallet'
            ? { ...plan, app_id: 0, features: {}, points: 0, price: 0 }
            : { ...plan, wallet_value: 0 }
        if (updating) await confirmAction('修改将用于后续提卡，已生成卡密按原权益兑换。', '保存卡类')
        await write(path, data, method)
        break
      }
      case 'users':
        await write(path, user)
        break
      case 'agents':
        if (!state.admin && state.actor?.opening_fee)
          await confirmAction('开户将扣除 ' + money(state.actor.opening_fee) + '，继续开通？')
        await write(
          path,
          {
            ...agent,
            prices: agent.prices.filter((rule) =>
              agent.apps.includes(plans.value.find((p) => p.id === rule.plan_id)?.app_id)
            ),
          },
          method,
          requestKey
        )
        break
      case 'bulletin':
        await write('/agent-bulletin', { body: bulletin.value }, 'PUT')
        state.bulletin = bulletin.value.trim()
        break
      case 'denylist':
        await write(path, {
          ...deny,
          expires_at: deny.expires_at ? new Date(deny.expires_at).toISOString() : null,
        })
        break
      case 'funds':
        await confirmAction(
          '给 ' +
            row.username +
            ' 入账 ' +
            money(Math.round(amount.value * 100)) +
            (state.admin ? '' : '，我的钱包扣除 ' + money(cost.value)) +
            '？'
        )
        await write(
          '/funds',
          {
            agent_id: row.id,
            amount: Math.round(amount.value * 100),
            reason: reason.value,
            expected_cost: cost.value,
          },
          'POST',
          requestKey
        )
        break
      case 'redeem':
        await write('/funds/redeem', { card: card.value.trim() }, 'POST', requestKey)
        break
      case 'refund':
        await write('/batches/' + row.id + '/reverse', { reason: reason.value }, 'POST', requestKey)
        break
      case 'reverse':
        await write('/funds/reverse', { ref: row.ref, reason: reason.value }, 'POST', requestKey)
        break
      case 'void': {
        const result = await write<{ batch_id?: number }>(
          '/cards/' + row.id + '/void',
          { reason: reason.value, replace: replace.value },
          'POST',
          requestKey
        )
        if (result.batch_id) ElMessage.success('已补发到提卡批次 #' + result.batch_id)
        break
      }
    }
    ElMessage.success('操作成功')
    emit('saved')
    visible.value = false
  } catch (e) {
    showError(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <el-drawer
    v-model="visible"
    :title="title"
    size="546px"
    @closed="emit('close')"
    :close-on-click-modal="false"
    :show-close="!busy"
  >
    <el-form label-position="top" @submit.prevent="save" :disabled="busy" v-loading="loadingOptions">
      <template v-if="type === 'apps'">
        <div class="columns">
          <el-form-item label="应用名称" required>
            <el-input v-model.trim="application.name" placeholder="软件名称" />
          </el-form-item>
          <el-form-item label="应用编号" required>
            <el-input v-model.trim="application.code" :disabled="!!props.row" placeholder="如 ikey-desktop" />
          </el-form-item>
        </div>
        <el-form-item label="运营状态">
          <el-radio-group v-model="application.status">
            <el-radio-button label="正常运营" value="normal" />
            <el-radio-button label="免费运营" value="free" />
            <el-radio-button label="停止运营" value="stopped" />
          </el-radio-group>
        </el-form-item>
        <h3>版本与公告</h3>
        <div class="columns">
          <el-form-item label="当前版本"><el-input v-model="p.version" /></el-form-item>
          <el-form-item label="强制更新"><el-switch v-model="p.force_update" /></el-form-item>
        </div>
        <el-form-item label="更新地址">
          <el-input v-model="p.update_url" placeholder="https://" />
        </el-form-item>
        <el-form-item label="客户端公告">
          <el-input v-model="p.notice" type="textarea" :rows="3" />
        </el-form-item>
        <el-form-item label="公共配置数据">
          <el-input v-model="p.data" type="textarea" placeholder="下发给客户端的公开信息" />
        </el-form-item>
        <h3>登录与设备</h3>
        <div class="columns">
          <el-form-item label="心跳间隔（秒）">
            <el-input-number v-model="p.heartbeat" :min="5" :max="3600" />
          </el-form-item>
          <el-form-item label="会话有效期（秒）">
            <el-input-number v-model="p.lease" :min="p.heartbeat * 2" :max="86400" />
          </el-form-item>
          <el-form-item label="允许同时在线数">
            <el-input-number v-model="p.sessions" :min="1" :max="100" />
          </el-form-item>
          <el-form-item label="在线数达到上限时">
            <el-select v-model="p.replace">
              <el-option :value="true" label="挤下最早会话" />
              <el-option :value="false" label="拒绝新登录" />
            </el-select>
          </el-form-item>
          <el-form-item label="绑定设备上限（0 关闭）">
            <el-input-number v-model="p.devices" :min="0" :max="100" />
          </el-form-item>
          <el-form-item label="允许自助解绑"><el-switch v-model="p.unbind" /></el-form-item>
          <el-form-item label="解绑扣点"><el-input-number v-model="p.unbind_points" :min="0" /></el-form-item>
          <el-form-item label="解绑扣时（秒）">
            <el-input-number v-model="p.unbind_seconds" :min="0" />
          </el-form-item>
        </div>
        <h3>注册与试用</h3>
        <el-switch v-model="p.register" active-text="开放客户端注册" />
        <div class="columns">
          <el-form-item label="同设备注册次数（0 不限）">
            <el-input-number v-model="p.reg_limit" :min="0" />
          </el-form-item>
          <el-form-item label="注册统计周期（小时）">
            <el-input-number v-model="p.reg_hours" :min="1" />
          </el-form-item>
          <el-form-item label="注册赠送（秒）">
            <el-input-number v-model="p.gift_seconds" :min="0" />
          </el-form-item>
          <el-form-item label="赠送点数"><el-input-number v-model="p.gift_points" :min="0" /></el-form-item>
          <el-form-item label="试用时长（秒，0 关闭）">
            <el-input-number v-model="p.trial_seconds" :min="0" />
          </el-form-item>
          <el-form-item label="试用间隔（小时）">
            <el-input-number v-model="p.trial_hours" :min="1" />
          </el-form-item>
        </div>
        <h3>功能计费</h3>
        <Features ref="fields" v-model="p.costs" cost />
      </template>

      <template
        v-if="type === 'users' || (type === 'plans' && plan.kind !== 'wallet') || type === 'denylist'"
      >
        <el-form-item label="所属应用" required>
          <el-select
            v-model="(type === 'users' ? user : type === 'plans' ? plan : deny).app_id"
            filterable
            placeholder="选择应用"
            :disabled="!!props.row"
          >
            <el-option v-for="a in state.apps" :key="a.id" :value="a.id" :label="a.name" />
          </el-select>
        </el-form-item>
      </template>
      <template v-if="type === 'users'">
        <div class="columns">
          <el-form-item label="用户名" required><el-input v-model.trim="user.username" /></el-form-item>
          <el-form-item label="登录密码" required>
            <el-input
              v-model="user.password"
              type="password"
              show-password
              placeholder="至少 8 字节"
              autocomplete="new-password"
            />
          </el-form-item>
        </div>
        <el-form-item label="初始点数">
          <el-input-number v-model="user.points" :min="0" :precision="0" />
        </el-form-item>
        <el-form-item label="备注"><el-input v-model="user.note" maxlength="150" /></el-form-item>
        <h3>初始功能授权</h3>
        <p class="muted">app.run 控制启动权限。授权从开户时起算。</p>
        <Features ref="fields" v-model="user.features!" />
      </template>
      <template v-if="type === 'plans'">
        <el-form-item label="卡类名称" required>
          <el-input v-model.trim="plan.name" placeholder="例如 专业版月卡" />
        </el-form-item>
        <el-form-item label="用途">
          <el-radio-group v-model="plan.kind" :disabled="!!props.row">
            <el-radio-button value="recharge" label="用户充值卡" />
            <el-radio-button value="single" label="登录单卡" />
            <el-radio-button value="wallet" label="代理充值卡" />
          </el-radio-group>
        </el-form-item>
        <div class="columns">
          <el-form-item label="卡密前缀">
            <el-input v-model.trim="plan.prefix" placeholder="可选" maxlength="12" />
          </el-form-item>
          <el-form-item label="允许提卡"><el-switch v-model="plan.enabled" /></el-form-item>
        </div>
        <el-form-item v-if="plan.kind === 'wallet'" label="钱包面额（元）" required>
          <el-input-number
            :model-value="plan.wallet_value / 100"
            @update:model-value="(n: number) => (plan.wallet_value = Math.round(n! * 100))"
            :precision="2"
            :min="0.01"
          />
        </el-form-item>
        <template v-else>
          <div class="columns">
            <el-form-item label="标价（元）" required>
              <el-input-number
                :model-value="plan.price / 100"
                @update:model-value="(n: number) => (plan.price = Math.round(n! * 100))"
                :precision="2"
                :min="0.01"
              />
            </el-form-item>
            <el-form-item label="附带点数">
              <el-input-number v-model="plan.points" :min="0" :precision="0" />
            </el-form-item>
          </div>
          <h3>卡内权益</h3>
          <p class="muted">
            app.run 控制启动权限。{{
              plan.kind === 'single' ? '单卡首次登录起算。' : '核销时叠加到已有权益。'
            }}
          </p>
          <Features ref="fields" v-model="plan.features" />
        </template>
      </template>

      <template v-if="type === 'agents'">
        <div class="columns">
          <el-form-item label="代理账号" required>
            <el-input v-model.trim="agent.username" :disabled="!!props.row" />
          </el-form-item>
          <el-form-item label="登录密码" :required="!props.row">
            <el-input
              v-model="agent.password"
              type="password"
              autocomplete="new-password"
              show-password
              :placeholder="props.row ? '留空保留原密码' : '至少 8 字节'"
            />
          </el-form-item>
          <el-form-item v-if="state.admin" label="归属上级">
            <el-select v-model="agent.parent_id" :disabled="!!props.row" filterable @change="agent.apps = []">
              <el-option label="平台直属" :value="0" />
              <el-option v-for="a in parents" :key="a.id" :value="a.id" :label="a.username" />
            </el-select>
          </el-form-item>
          <el-form-item label="默认提卡费率（%）">
            <el-input-number
              :model-value="agent.rate_bp / 100"
              @update:model-value="(n: number) => (agent.rate_bp = Math.round(n! * 100))"
              :precision="2"
              :min="state.admin ? 0.01 : state.actor!.rate_bp / 100"
              :max="100"
            />
          </el-form-item>
          <el-form-item label="数据范围" v-if="state.admin">
            <el-select v-model="agent.scope">
              <el-option label="仅本人" value="self" />
              <el-option label="本人及直属下级" value="direct" />
              <el-option label="整棵子树" value="tree" />
            </el-select>
          </el-form-item>
        </div>
        <el-form-item label="授权应用">
          <el-select v-model="agent.apps" multiple filterable placeholder="选择允许经营的应用">
            <el-option v-for="a in allowedApps" :key="a.id" :label="a.name" :value="a.id" />
          </el-select>
        </el-form-item>
        <el-form-item label="操作权限">
          <el-checkbox-group v-model="agent.permissions">
            <el-checkbox
              v-for="item in availablePermissions"
              :key="item.value"
              :value="item.value"
              :label="item.name"
            />
          </el-checkbox-group>
        </el-form-item>
        <el-form-item label="备注"><el-input v-model="agent.note" maxlength="150" /></el-form-item>
        <template v-if="state.admin && !agent.parent_id">
          <h3>下级代理政策</h3>
          <div class="columns">
            <el-form-item label="开户扣款（元）">
              <el-input-number
                :model-value="agent.opening_fee! / 100"
                @update:model-value="(v: number) => (agent.opening_fee = Math.round(v * 100))"
                :min="0"
                :precision="2"
              />
            </el-form-item>
            <el-form-item label="平台赠金（元）">
              <el-input-number
                :model-value="agent.opening_bonus! / 100"
                @update:model-value="(v: number) => (agent.opening_bonus = Math.round(v * 100))"
                :min="0"
                :precision="2"
              />
            </el-form-item>
            <el-form-item label="划拨扣费比例（%）">
              <el-input-number
                :model-value="agent.transfer_bp! / 100"
                @update:model-value="(v: number) => (agent.transfer_bp = Math.round(v * 100))"
                :min="0.01"
                :max="100"
                :precision="2"
              />
            </el-form-item>
            <el-form-item label="默认下级提卡费率（%）">
              <el-input-number
                :model-value="agent.child_rate_bp! / 100"
                @update:model-value="(v: number) => (agent.child_rate_bp = Math.round(v * 100))"
                :min="agent.rate_bp / 100"
                :max="100"
                :precision="2"
              />
            </el-form-item>
          </div>
          <p v-if="agent.transfer_bp! < 10000" class="muted">
            下级到账 ¥100.00 时，上级扣
            {{ money(agent.transfer_bp!) }}，差额由平台补贴。下级提卡时还会按其费率计算。
          </p>
          <el-switch v-model="agent.share_margin" active-text="下级提卡时给该代理结算进价差额" />
        </template>
        <p v-if="!state.admin" class="muted">
          本次开户扣款 {{ money(state.actor!.opening_fee) }}，下级获赠
          {{ money(state.actor!.opening_bonus) }}。
        </p>
        <el-switch v-if="state.admin" v-model="agent.disabled" active-text="冻结经营权限" />
        <template v-if="state.admin">
          <h3>卡类例外</h3>
          <p class="muted">授权应用下的卡类默认使用提卡费率，单独定价优先。</p>
          <div class="feature price" v-for="(rule, i) in agent.prices" :key="i">
            <el-select v-model="rule.plan_id" filterable placeholder="选择卡类">
              <el-option
                v-for="item in plans.filter((p) => agent.apps.includes(p.app_id))"
                :key="item.id"
                :label="item.app_name + ' · ' + item.name"
                :value="item.id"
              />
            </el-select>
            <el-input-number
              v-if="!rule.disabled"
              :model-value="rule.price ? rule.price / 100 : undefined"
              @update:model-value="(v: number) => (rule.price = v ? Math.round(v * 100) : null)"
              placeholder="进价（元）"
              :controls="false"
              :precision="2"
            />
            <el-checkbox v-model="rule.disabled">禁售</el-checkbox>
            <button type="button" class="icon-btn" @click="agent.prices.splice(i, 1)">
              <X :size="16" />
            </button>
          </div>
          <el-button link type="primary" @click="agent.prices.push({ plan_id: 0, disabled: false })">
            <Plus :size="16" />
            添加卡类例外
          </el-button>
        </template>
      </template>

      <template v-if="type === 'bulletin'">
        <el-form-item label="公告内容">
          <el-input
            v-model="bulletin"
            type="textarea"
            :rows="8"
            maxlength="1000"
            show-word-limit
            placeholder="填写给各级代理的通知"
          />
        </el-form-item>
        <p class="muted">所有代理登录或刷新后可在首页查看。清空内容并保存可撤下公告。</p>
      </template>
      <template v-if="type === 'denylist'">
        <el-form-item label="限制对象">
          <el-radio-group v-model="deny.kind">
            <el-radio value="device">设备标识</el-radio>
            <el-radio value="ip">IP 地址</el-radio>
          </el-radio-group>
        </el-form-item>
        <el-form-item label="限制值" required><el-input v-model.trim="deny.value" /></el-form-item>
        <el-form-item label="截止时间">
          <el-date-picker v-model="deny.expires_at" type="datetime" placeholder="留空长期生效" />
        </el-form-item>
        <el-form-item label="原因" required><el-input v-model="deny.reason" type="textarea" /></el-form-item>
      </template>
      <template v-if="type === 'funds'">
        <div class="quote">
          <div>
            收款代理
            <b>{{ row.username }}</b>
          </div>
          <div>
            当前余额
            <b>{{ money(row.balance) }}</b>
          </div>
          <div v-if="!state.admin">
            我的余额
            <b>{{ money(state.actor!.balance) }}</b>
          </div>
          <div v-if="!state.admin && amount > 0">
            预计扣款
            <b>{{ money(cost) }}</b>
          </div>
        </div>
        <el-form-item label="金额（元）" required>
          <el-input-number :min="0.01" :precision="2" v-model="amount" />
        </el-form-item>
      </template>
      <el-form-item v-if="type === 'redeem'" label="代理充值卡" required>
        <el-input v-model="card" type="password" placeholder="输入卡密" show-password />
      </el-form-item>
      <div v-if="type === 'refund'" class="quote">
        <div>
          提卡单 #{{ row.id }}
          <b>{{ money(row.total) }}</b>
        </div>
        <p>整批 {{ row.quantity }} 张卡密将作废，系统按原单退回扣款并撤销已结算的进价差额。</p>
      </div>
      <div class="quote" v-if="type === 'reverse'">
        <div>
          原流水
          <b>{{ row.ref }}</b>
        </div>
        <div>
          原金额
          <b>{{ money(row.amount) }}</b>
        </div>
        <p>确认后会追加反向流水。划拨将同时撤回收款和付款两侧金额。</p>
      </div>
      <template v-if="type === 'void'">
        <div class="quote">
          <div>
            {{ row.name }}
            <b>•••• {{ row.tail }}</b>
          </div>
          <p>作废后原卡失效，原提卡扣款保留。</p>
        </div>
        <el-checkbox v-model="replace" v-if="row.issuer_id === state.actor?.id">
          按原权益免费补发一张新卡
        </el-checkbox>
      </template>
      <el-form-item v-if="['funds', 'reverse', 'refund', 'void'].includes(type)" label="操作原因" required>
        <el-input v-model.trim="reason" type="textarea" />
      </el-form-item>
    </el-form>
    <template #footer>
      <el-button @click="visible = false" :disabled="busy">取消</el-button>
      <el-button
        :type="['reverse', 'refund', 'void'].includes(type) ? 'danger' : 'primary'"
        :loading="busy || loadingOptions"
        @click="save"
      >
        {{ submitLabel }}
      </el-button>
    </template>
  </el-drawer>
</template>
