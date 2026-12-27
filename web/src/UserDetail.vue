<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { get, list, requestID, showError, useConsole, write, type Model, type Row } from './api'
import { dateTime, label } from './format'

const props = defineProps<{ id: number }>()
const emit = defineEmits<{ close: []; changed: [] }>()
const visible = ref(true)
const state = useConsole()
const detail = ref<Row>()
const agents = ref<Row[]>([])
const action = ref<Model['Command']['action']>()
const busy = ref(false)
const reason = ref('')
const feature = ref('app.run')
const expires = ref<Date>()
const amount = ref(0)
const password = ref('')
const agent = ref(0)
let key = requestID()
const commands = computed(() => ({
  grant: '调整授权',
  revoke: '撤销授权',
  transfer: '转交用户',
  points: '调整点数',
  freeze: '冻结账号',
  unfreeze: '解冻账号',
  kick: '结束全部会话',
  unbind: '清除设备绑定',
  note: '修改备注',
  reset: '重置密码',
}))
const path = '/users/' + props.id
async function load() {
  detail.value = await get<Row>(path)
}
load().catch(showError)
async function agentOptions(q = '') {
  agents.value = (await list('agents', { q, size: 100 })).items.filter(
    (a) => !a.disabled && a.apps.includes(detail.value?.app_id)
  )
}
function open(name: Model['Command']['action'], grant?: Row) {
  action.value = name
  feature.value = grant?.feature || 'app.run'
  expires.value = grant?.expires_at ? new Date(grant.expires_at) : new Date(Date.now() + 30 * 86400000)
  reason.value = name === 'note' ? detail.value?.note : ''
  amount.value = 0
  password.value = ''
  agent.value = 0
  key = requestID()
  if (name === 'transfer') agentOptions().catch(showError)
}
watch([amount, reason], () => {
  key = requestID()
})
async function submit() {
  if (!action.value || busy.value) return
  const request: Model['Command'] = { action: action.value, reason: reason.value }
  if (action.value === 'grant' || action.value === 'revoke') request.feature = feature.value
  if (action.value === 'grant') request.expires_at = expires.value?.toISOString()
  if (action.value === 'transfer') request.agent_id = agent.value
  if (action.value === 'points') request.amount = amount.value
  if (action.value === 'reset') request.password = password.value
  busy.value = true
  try {
    await write(path, request, 'POST', key)
    action.value = undefined
    emit('changed')
    await load()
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
        <el-tag :type="detail.frozen ? 'danger' : 'success'">{{ detail.frozen ? '已冻结' : '正常' }}</el-tag>
      </div>
      <p class="muted">
        #{{ detail.id }} · {{ label(detail.kind) }} · {{ dateTime(detail.created_at) }} 注册
      </p>
      <div class="quote">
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
        <el-button v-if="state.can('grants')" type="primary" @click="open('grant')">添加授权</el-button>
        <el-button v-if="state.can('grants')" @click="open('points')">调整点数</el-button>
        <el-button @click="open('note')">备注</el-button>
        <el-dropdown
          v-if="state.admin || state.can('kick') || state.can('freeze') || state.can('unbind')"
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
              <el-dropdown-item v-if="state.can('unbind')" @click="open('unbind')">
                清除设备绑定
              </el-dropdown-item>
              <el-dropdown-item v-if="state.admin" @click="open('transfer')">转交用户</el-dropdown-item>
              <el-dropdown-item v-if="state.admin && detail.kind === 'account'" @click="open('reset')">
                重置密码
              </el-dropdown-item>
            </el-dropdown-menu>
          </template>
        </el-dropdown>
      </div>
      <el-tabs class="detail-tabs">
        <el-tab-pane label="授权">
          <el-table :data="detail.grants">
            <el-table-column prop="feature" label="功能标识" min-width="130" />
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
                <el-button link type="primary" @click="open('grant', row)">调整</el-button>
                <el-button link type="danger" @click="open('revoke', row)">撤销</el-button>
              </template>
            </el-table-column>
          </el-table>
        </el-tab-pane>
        <el-tab-pane label="设备与会话">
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
        <el-tab-pane label="充值">
          <el-table :data="detail.redemptions">
            <el-table-column label="时间" width="160">
              <template #default="{ row }">{{ dateTime(row.created_at) }}</template>
            </el-table-column>
            <el-table-column prop="name" label="卡类" />
            <el-table-column prop="tail" label="卡密尾号" />
          </el-table>
        </el-tab-pane>
        <el-tab-pane label="点数流水">
          <el-table :data="detail.points_history">
            <el-table-column label="时间" width="160">
              <template #default="{ row }">{{ dateTime(row.created_at) }}</template>
            </el-table-column>
            <el-table-column prop="reason" label="原因" />
            <el-table-column prop="amount" label="变动" width="72" />
            <el-table-column prop="balance" label="余额" width="72" />
          </el-table>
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
    <el-dialog
      v-if="action"
      :model-value="true"
      @close="action = undefined"
      :title="commands[action]"
      width="410px"
      append-to-body
    >
      <el-form label-position="top" @submit.prevent="submit">
        <el-form-item label="功能标识" v-if="['grant', 'revoke'].includes(action)">
          <el-input v-model="feature" :disabled="action === 'revoke'" />
        </el-form-item>
        <el-form-item label="到期时间" v-if="action === 'grant'">
          <el-date-picker v-model="expires" type="datetime" />
        </el-form-item>
        <el-form-item label="点数增减（负数为扣除）" v-if="action === 'points'">
          <el-input-number v-model="amount" :precision="0" />
        </el-form-item>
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
