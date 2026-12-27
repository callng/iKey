<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { get, list, requestID, showError, useConsole, write, type Model, type Row } from './api'
import { benefits, dateTime, integer, label, timeBalance } from './format'
import DurationInput from './DurationInput.vue'
import RedemptionDialog from './RedemptionDialog.vue'

const props = defineProps<{ id: number; initialTab?: 'grants' | 'sessions' }>()
const activeTab = ref(props.initialTab || 'grants')
const emit = defineEmits<{ close: []; changed: [] }>()
const visible = ref(true)
const state = useConsole()
const detail = ref<Model['UserDetail']>()
const loginPaused = computed(() => {
  const user = detail.value
  return user?.kind === 'account' ? user.login_mode === 'card' : user?.login_mode === 'account'
})
const redeeming = ref(false)
const historyBusy = ref(false)
const hasEarlier = ref({ time_history: false, points_history: false })
const historyTabs = [
  { key: 'time_history', title: '时长流水' },
  { key: 'points_history', title: '点数流水' },
] as const
function eventAmount(event: Model['BalanceEvent'] & { kind?: 'online' | 'calendar' }, balance = false) {
  const amount = balance ? Math.ceil(event.balance) : Math.abs(event.amount)
  const value = event.kind ? timeBalance(amount, event.kind === 'calendar') : integer(amount) + ' 点'
  if (balance || !event.amount) return value
  return (event.amount > 0 ? '+' : '−') + value
}
const agents = ref<Row[]>([])
const action = ref<Model['Command']['action']>()
const busy = ref(false)
const reason = ref('')
const feature = ref('app.run')
const expires = ref<Date>()
const amount = ref(0)
const seconds = ref(3600)
const direction = ref(1)
const canCalendar = computed(
  () => detail.value?.billing_mode !== 'points' && detail.value?.time_cards !== 'online'
)
const canOnline = computed(
  () => detail.value?.billing_mode !== 'points' && detail.value?.time_cards !== 'calendar'
)
const changingTime = computed(() => action.value === 'online_time' || action.value === 'calendar_time')
const canAddTime = computed(() => (action.value === 'online_time' ? canOnline.value : canCalendar.value))
const password = ref('')
const agent = ref(0)
let key = requestID()
const commands = computed(() => ({
  grant: '调整授权',
  revoke: '撤销授权',
  transfer: '转交用户',
  points: '调整点数',
  online_time: '调整在线时长',
  calendar_time: '调整自然时间',
  freeze: '冻结账号',
  unfreeze: '解冻账号',
  kick: '结束全部会话',
  unbind: '清除设备绑定',
  note: '修改备注',
  reset: '重置密码',
}))
const path = '/users/' + props.id
async function load() {
  const latest = await get<Model['UserDetail']>(path)
  detail.value = latest
  hasEarlier.value = {
    time_history: latest.time_history.length === 50,
    points_history: latest.points_history.length === 50,
  }
}
load().catch(showError)
async function earlier(kind: 'time_history' | 'points_history') {
  const current = detail.value
  const cursor = current?.[kind].at(-1)?.id
  if (!current || !cursor || historyBusy.value) return
  historyBusy.value = true
  try {
    const older = await get<Model['UserDetail']>(
      path,
      kind === 'time_history' ? { time_before: cursor } : { point_before: cursor }
    )
    if (current !== detail.value) return
    if (kind === 'time_history') current.time_history.push(...older.time_history)
    else current.points_history.push(...older.points_history)
    hasEarlier.value[kind] = older[kind].length === 50
  } catch (e) {
    showError(e)
  } finally {
    historyBusy.value = false
  }
}
function changed() {
  emit('changed')
  load().catch(showError)
}
async function agentOptions(q = '') {
  agents.value = (await list('agents', { q, size: 100 })).items.filter(
    (a) => !a.disabled && a.apps.includes(detail.value?.app_id)
  )
}
function open(name: Model['Command']['action'], grant?: Row) {
  action.value = name
  feature.value = grant?.feature || (canCalendar.value ? 'app.run' : '')
  expires.value = grant?.expires_at ? new Date(grant.expires_at) : new Date(Date.now() + 30 * 86400000)
  reason.value = name === 'note' ? (detail.value?.note ?? '') : ''
  amount.value = detail.value?.billing_mode === 'time' ? -1 : 0
  seconds.value = 3600
  direction.value = canAddTime.value ? 1 : -1
  password.value = ''
  agent.value = 0
  key = requestID()
  if (name === 'transfer') agentOptions().catch(showError)
}
watch([amount, reason, seconds, direction], () => {
  key = requestID()
})
async function submit() {
  if (!action.value || busy.value) return
  const request: Model['Command'] = { action: action.value, reason: reason.value }
  if (action.value === 'grant' || action.value === 'revoke') request.feature = feature.value
  if (action.value === 'grant') request.expires_at = expires.value?.toISOString()
  if (action.value === 'transfer') request.agent_id = agent.value
  if (action.value === 'points') request.amount = amount.value
  if (changingTime.value) request.amount = direction.value * seconds.value
  if (action.value === 'reset') request.password = password.value
  busy.value = true
  try {
    await write(path, request, 'POST', key)
    action.value = undefined
    changed()
    ElMessage.success('已更新')
  } catch (e) {
    showError(e)
  } finally {
    busy.value = false
  }
}
</script>
<template>
  <el-drawer v-model="visible" title="用户详情" size="650px" @closed="emit('close')">
    <div v-if="detail" class="user-detail">
      <div class="panel-head">
        <h2>{{ detail.username }}</h2>
        <div class="actions">
          <el-tag v-if="detail.frozen" type="danger">用户已冻结</el-tag>
          <el-tag v-if="detail.card_status === 'frozen'" type="danger">卡密已冻结</el-tag>
          <el-tag v-else-if="detail.card_status === 'void'" type="danger">卡密已作废</el-tag>
          <el-tag v-else-if="loginPaused" type="warning">登录方式已暂停</el-tag>
          <el-tag v-else-if="!detail.frozen" type="success">正常</el-tag>
        </div>
      </div>
      <p class="muted">
        #{{ detail.id }} · {{ label(detail.kind) }} · {{ label(detail.billing_mode) }} ·
        {{ dateTime(detail.created_at) }} {{ detail.kind === 'single' ? '激活' : '注册' }}
      </p>
      <div class="quote">
        <div>
          自然到期时间
          <b>{{ dateTime(detail.calendar_expires_at) }}</b>
        </div>
        <div>
          剩余在线时长
          <b>{{ timeBalance(detail.online_seconds) }}</b>
        </div>
        <div>
          可用点数
          <b>{{ detail.points }}</b>
        </div>
        <div>
          服务代理
          <b>{{ detail.owner_id ? '#' + detail.owner_id : '平台' }}</b>
        </div>
        <div>
          备注
          <b>{{ detail.note || '—' }}</b>
        </div>
      </div>
      <div class="actions">
        <el-button
          v-if="state.admin && detail.kind === 'account' && !loginPaused && !detail.frozen"
          type="primary"
          @click="redeeming = true"
          >核销充值卡</el-button
        >
        <el-button v-if="state.can('grants')" @click="open('grant')">添加授权</el-button>
        <template v-if="state.can('grants')">
          <el-button v-if="canCalendar || detail.calendar_expires_at" @click="open('calendar_time')"
            >调整自然时间</el-button
          >
          <el-button v-if="canOnline || detail.online_seconds" @click="open('online_time')"
            >调整在线时长</el-button
          >
          <el-button v-if="detail.billing_mode !== 'time' || detail.points" @click="open('points')"
            >调整点数</el-button
          >
        </template>
        <el-button @click="open('note')">备注</el-button>
        <el-dropdown
          v-if="
            state.admin || state.can('kick') || state.can('freeze') || (state.can('unbind') && !loginPaused)
          "
          trigger="click"
        >
          <el-button>更多操作</el-button>
          <template #dropdown>
            <el-dropdown-menu>
              <el-dropdown-item
                v-if="state.can('freeze')"
                @click="open(detail.frozen ? 'unfreeze' : 'freeze')"
              >
                {{ detail.frozen ? '解冻' : '冻结' }}
              </el-dropdown-item>
              <el-dropdown-item v-if="state.can('kick')" @click="open('kick')">结束全部会话</el-dropdown-item>
              <el-dropdown-item v-if="state.can('unbind') && !loginPaused" @click="open('unbind')">
                清除设备绑定
              </el-dropdown-item>
              <el-dropdown-item v-if="state.admin" @click="open('transfer')">转交用户</el-dropdown-item>
              <el-dropdown-item
                v-if="state.admin && detail.kind === 'account' && !loginPaused"
                @click="open('reset')"
              >
                重置密码
              </el-dropdown-item>
            </el-dropdown-menu>
          </template>
        </el-dropdown>
      </div>
      <el-tabs v-model="activeTab" class="detail-tabs">
        <el-tab-pane name="grants" label="授权">
          <el-table :data="detail.grants">
            <el-table-column prop="feature" label="授权项目" min-width="130">
              <template #default="{ row }">{{
                row.feature === 'app.run' ? '软件使用期限' : row.feature
              }}</template>
            </el-table-column>
            <el-table-column label="到期时间" min-width="155">
              <template #default="{ row }">
                <span :class="{ negative: new Date(row.expires_at).getTime() <= Date.now() }">
                  {{ dateTime(row.expires_at) }}
                </span>
              </template>
            </el-table-column>
            <el-table-column label="来源" prop="source" min-width="110" show-overflow-tooltip />
            <el-table-column v-if="state.can('grants')" label="操作" width="112" fixed="right">
              <template #default="{ row }">
                <el-button
                  v-if="row.feature !== 'app.run' || canCalendar"
                  link
                  type="primary"
                  @click="open('grant', row)"
                  >调整</el-button
                >
                <el-button link type="danger" @click="open('revoke', row)">撤销</el-button>
              </template>
            </el-table-column>
          </el-table>
        </el-tab-pane>
        <el-tab-pane name="sessions" label="设备与会话">
          <div v-for="device in detail.devices" :key="device.device" class="muted">
            绑定设备 · {{ device.device }} · {{ dateTime(device.bound_at) }}
          </div>
          <el-table :data="detail.sessions">
            <el-table-column prop="device" label="设备" min-width="124" show-overflow-tooltip />
            <el-table-column prop="ip" label="IP" min-width="116" />
            <el-table-column label="最后心跳" width="154">
              <template #default="{ row }">{{ dateTime(row.last_seen) }}</template>
            </el-table-column>
            <el-table-column label="状态" width="90">
              <template #default="{ row }">
                {{
                  row.revoked_at
                    ? '已结束'
                    : new Date(row.valid_until).getTime() > Date.now()
                      ? '在线'
                      : '过期'
                }}
              </template>
            </el-table-column>
          </el-table>
        </el-tab-pane>
        <el-tab-pane :label="detail.kind === 'single' ? '激活记录' : '充值记录'">
          <el-table :data="detail.redemptions">
            <el-table-column label="时间" width="160">
              <template #default="{ row }">{{ dateTime(row.created_at) }}</template>
            </el-table-column>
            <el-table-column prop="name" label="卡类" min-width="105" />
            <el-table-column label="卡内权益" min-width="175" show-overflow-tooltip>
              <template #default="{ row }">{{ benefits(row) }}</template>
            </el-table-column>
            <el-table-column prop="tail" label="卡密尾号" />
          </el-table>
        </el-tab-pane>
        <el-tab-pane v-for="tab in historyTabs" :key="tab.key" :label="tab.title">
          <ul v-if="detail[tab.key].length" class="balance-history" :aria-label="tab.title">
            <li v-for="item in detail[tab.key]" :key="item.id">
              <div>
                <span>{{ item.reason }}</span>
                <small>
                  {{ dateTime(item.created_at) }}
                  <template v-if="'kind' in item">
                    · {{ item.kind === 'online' ? '在线时长' : '自然时间' }}</template
                  >
                </small>
              </div>
              <div>
                <b :class="{ positive: item.amount > 0, negative: item.amount < 0 }">{{
                  eventAmount(item)
                }}</b>
                <small>余额 {{ eventAmount(item, true) }}</small>
              </div>
            </li>
          </ul>
          <el-empty v-else :description="'暂无' + tab.title" :image-size="62" />
          <el-button
            v-if="hasEarlier[tab.key]"
            text
            type="primary"
            :loading="historyBusy"
            @click="earlier(tab.key)"
          >
            加载更早的{{ tab.title }}
          </el-button>
        </el-tab-pane>
        <el-tab-pane label="操作记录">
          <el-table :data="detail.history">
            <el-table-column label="时间" width="160">
              <template #default="{ row }">{{ dateTime(row.created_at) }}</template>
            </el-table-column>
            <el-table-column label="操作" width="114">
              <template #default="{ row }">{{ label(row.action) }}</template>
            </el-table-column>
            <el-table-column prop="details" label="详情" />
          </el-table>
        </el-tab-pane>
      </el-tabs>
    </div>
    <RedemptionDialog
      v-if="detail && redeeming"
      :account="detail"
      @close="redeeming = false"
      @saved="changed"
    />
    <el-dialog
      v-if="action"
      :model-value="true"
      @close="action = undefined"
      :title="commands[action]"
      width="410px"
      align-center
      class="editor-dialog"
      append-to-body
    >
      <el-form label-position="top" @submit.prevent="submit">
        <el-form-item label="授权项目" v-if="['grant', 'revoke'].includes(action)">
          <el-select
            v-model="feature"
            :disabled="action === 'revoke'"
            filterable
            allow-create
            default-first-option
            placeholder="输入功能标识，例如 report.export"
          >
            <el-option v-if="canCalendar || feature === 'app.run'" value="app.run" label="软件使用期限" />
            <el-option
              v-for="item in detail?.grants.filter((g: Row) => g.feature !== 'app.run')"
              :key="item.feature"
              :value="item.feature"
              :label="item.feature"
            />
          </el-select>
        </el-form-item>
        <el-form-item label="到期时间" v-if="action === 'grant'">
          <el-date-picker v-model="expires" type="datetime" />
        </el-form-item>
        <el-form-item label="点数增减（负数为扣除）" v-if="action === 'points'">
          <el-input-number
            v-model="amount"
            :precision="0"
            :max="detail?.billing_mode === 'time' ? -1 : undefined"
          />
        </el-form-item>
        <template v-if="changingTime">
          <el-form-item label="调整方式">
            <el-radio-group v-model="direction">
              <el-radio-button :value="1" label="增加" :disabled="!canAddTime" />
              <el-radio-button :value="-1" label="扣减" />
            </el-radio-group>
          </el-form-item>
          <el-form-item label="调整时长" required>
            <DurationInput v-model="seconds" label="调整时长" />
          </el-form-item>
        </template>
        <el-form-item label="服务代理" v-if="action === 'transfer'">
          <el-select v-model="agent" filterable remote :remote-method="agentOptions">
            <el-option label="平台" :value="0" />
            <el-option v-for="a in agents" :key="a.id" :value="a.id" :label="a.username" />
          </el-select>
        </el-form-item>
        <el-form-item label="新密码" v-if="action === 'reset'">
          <el-input type="password" v-model="password" show-password />
        </el-form-item>
        <el-form-item :label="action === 'note' ? '备注' : '操作原因'" required>
          <el-input type="textarea" v-model.trim="reason" />
        </el-form-item>
        <div class="end">
          <el-button @click="action = undefined">取消</el-button>
          <el-button type="primary" native-type="submit" :loading="busy">
            确认{{ commands[action] }}
          </el-button>
        </div>
      </el-form>
    </el-dialog>
  </el-drawer>
</template>
