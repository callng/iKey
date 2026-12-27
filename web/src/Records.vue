<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage, ElMessageBox, type TableInstance } from 'element-plus'
import {
  Plus,
  Search,
  SlidersHorizontal,
  Download,
  CheckCheck,
  ChevronRight,
  Wallet,
  FolderTree,
} from '@lucide/vue'
import {
  useConsole,
  list,
  get,
  write,
  showError,
  confirmAction,
  params,
  download,
  requestID,
  type Model,
  type Row,
} from './api'
import { benefits, dateTime, money, integer, label, dates, timeBalance, restoreDates } from './format'
import { pages } from './nav'
import { columns, options, primary, searchHints, type Column } from './columns'
import Editor from './Editor.vue'
import AppEditor from './AppEditor.vue'
import ApplicationList from './ApplicationList.vue'
import ReleaseDialog from './ReleaseDialog.vue'
import BenefitEditor from './BenefitEditor.vue'
import UserDetail from './UserDetail.vue'

defineEmits<{ issue: [plan?: Row] }>()
const state = useConsole()
const router = useRouter()
const route = useRoute()
const res = String(route.name)
const pageTitle = pages.find((p) => p.key === res)?.name
const visibleCols = computed(() =>
  columns[res].filter((col) => {
    if (col.key === 'cost') return !state.admin
    if (col.key === 'recipient') return state.admin
    return true
  })
)
const canCreate = computed(() => {
  if (
    res === 'users' &&
    !state.apps.some((a) => (!state.app || a.id === state.app) && a.login_mode !== 'card')
  )
    return false
  return Boolean(primary[res]) && (state.admin || (res === 'agents' && !state.actor?.parent_id))
})
const table = ref<TableInstance>()
const rows = ref<Row[]>([])
const branch = ref<Row>()
const actionWidth = computed(() => {
  if (res === 'batches') return 242
  if (res === 'plans') return 140
  return ['agents', 'jobs'].includes(res) ? 168 : 114
})
const total = ref(0)
const busy = ref(false)
const edit = ref<{ type: string; row?: Row }>()
const user = ref<number>()
const filters = ref<Record<string, string>>({})
const search = ref('')
const advanced = ref(false)
const range = ref<Date[] | null>(null)
const expiry = ref<Date[] | null>(null)
const selected = ref(new Set<number>())
const allRows = ref(false)
const selectedCount = computed(() =>
  allRows.value ? Math.max(0, total.value - selected.value.size) : selected.value.size
)
const selectable = ['users', 'plans', 'agents', 'ledger', 'redemptions', 'batches', 'audit'].includes(res)
const jobs = ref<Model['Failures']>([])
const failuresVisible = ref(false)
const submitting = ref(false)
const hasActions = computed(
  () =>
    !['audit', 'redemptions'].includes(res) &&
    !(res === 'sessions' && !state.can('kick')) &&
    !(res === 'ledger' && !state.admin)
)
const page = computed(() => Number(route.query.page || 1))
const size = computed(() => Number(route.query.size || 20))
const before = ref<number>()
const appFilter = computed(() => (['agents', 'jobs', 'ledger'].includes(res) ? undefined : state.app))
let serial = 0
let timer: number | undefined
let currentFilters = ''
let jobKey = requestID()
let restoring = false
function selectionChanged(group: Row[]) {
  if (restoring) return
  const checked = new Set(group.map((r) => r.id))
  for (const row of rows.value) {
    if (checked.has(row.id) !== allRows.value) selected.value.add(row.id)
    else selected.value.delete(row.id)
  }
  jobKey = requestID()
}
function selectAll(value: boolean) {
  selected.value.clear()
  allRows.value = value
  jobKey = requestID()
  restoreSelection()
}
async function restoreSelection() {
  restoring = true
  await nextTick()
  table.value?.clearSelection()
  rows.value.forEach((row) => {
    if (allRows.value !== selected.value.has(row.id)) table.value?.toggleRowSelection(row, true)
  })
  restoring = false
}
function queryFilter() {
  const out: Record<string, string> = {}
  for (const [key, value] of Object.entries(route.query)) {
    if (
      value &&
      typeof value === 'string' &&
      !['app_id', 'page', 'size', 'sort', 'order', 'new', 'before'].includes(key)
    )
      out[key] = value
  }
  if (appFilter.value) out.app_id = String(appFilter.value)
  return out
}
async function load(silent = false) {
  const seq = ++serial
  window.clearTimeout(timer)
  const active = queryFilter()
  if (params(active) !== currentFilters) {
    selected.value.clear()
    allRows.value = false
    currentFilters = params(active)
    jobKey = requestID()
  }
  if (!silent) busy.value = true
  try {
    const [result, profile] = await Promise.all([
      list(res, {
        ...active,
        page: page.value,
        size: size.value,
        before: before.value,
        sort: String(route.query.sort || ''),
        order: String(route.query.order || ''),
      }),
      res === 'agents' && Number(active.parent_id) > 0
        ? list('agents', { id: active.parent_id, size: 1 })
        : undefined,
    ])
    if (seq !== serial) return
    restoring = true
    branch.value = profile?.items[0]
    rows.value = result.items
    total.value = result.total
    await restoreSelection()
    if (res === 'jobs' && rows.value.some((row) => !row.finished_at))
      timer = window.setTimeout(() => load(true), 1300)
  } catch (error) {
    if (seq === serial) showError(error)
  } finally {
    if (seq === serial) busy.value = false
  }
}
function sync() {
  if (route.name !== res) return
  before.value = Number(route.query.before) || undefined
  filters.value = queryFilter()
  delete filters.value.app_id
  search.value = filters.value.q || ''
  range.value = restoreDates(filters.value.from, filters.value.to)
  expiry.value = restoreDates(filters.value.expiry_from, filters.value.expiry_to)
  if (route.query.new && canCreate.value) {
    edit.value = { type: res }
    router.replace({ path: route.path, query: { ...route.query, new: undefined } })
  }
  load()
}
watch([() => route.fullPath, () => state.refresh], sync, { immediate: true })
onBeforeUnmount(() => {
  serial++
  window.clearTimeout(timer)
})
function apply() {
  const q = { ...filters.value, q: search.value.trim() }
  const period = dates(range.value)
  const end = dates(expiry.value)
  const query = Object.fromEntries(
    new URLSearchParams(
      params({
        ...q,
        from: period.from,
        to: period.to,
        expiry_from: end.from,
        expiry_to: end.to,
        size: size.value,
      })
    )
  )
  if (router.resolve({ path: route.path, query }).fullPath === route.fullPath) load()
  else router.replace({ path: route.path, query })
}
function reset() {
  filters.value = {}
  search.value = ''
  range.value = expiry.value = null
  advanced.value = false
  apply()
}
function paging(change: Record<string, number | string | undefined>) {
  const forward = change.page === page.value + 1 && !change.size
  const useCursor =
    ['audit', 'ledger'].includes(res) &&
    (!route.query.sort || route.query.sort === 'id') &&
    route.query.order !== 'asc'
  const cursor = useCursor && forward ? rows.value.at(-1)?.id : undefined
  router.replace({ path: route.path, query: { ...route.query, ...change, before: cursor } })
}
function sort({ prop, order }: { prop: string; order: string }) {
  paging({ sort: order ? prop : undefined, order: order === 'ascending' ? 'asc' : undefined, page: 1 })
}
function saved() {
  state.reload()
}
function appSaved(app: Model['App']) {
  const entry = {
    ...app,
    billing_mode: app.policy.billing_mode,
    time_cards: app.policy.time_cards,
    login_mode: app.policy.login_mode,
  }
  const index = state.apps.findIndex((item) => item.id === app.id)
  if (index >= 0) state.apps[index] = entry
  else {
    state.apps.push(entry)
    if (state.app || Object.keys(route.query).length) {
      router.replace({ path: '/apps', query: { app_id: state.app ? app.id : 0 } })
    }
  }
  saved()
}
function benefitSaved(appID: number) {
  if (state.app && state.app !== appID) {
    router.replace({ path: route.path, query: { app_id: appID } })
  }
  saved()
}
function openAppAction(type: string, row?: Row) {
  if (type === 'plans' || type === 'users') {
    router.push({ path: '/' + type, query: { app_id: row?.id, new: 1 } })
  } else {
    edit.value = { type, row }
  }
}
async function command(row: Row, path: string, msg: string) {
  try {
    await confirmAction(msg + ' #' + row.id + '？')
    await write('/' + path + '/' + row.id, undefined, 'DELETE')
    saved()
    ElMessage.success('操作成功')
  } catch (error) {
    showError(error)
  }
}
async function submitJob(action: string, whole = false) {
  const count = whole ? total.value : selectedCount.value
  if (!count || submitting.value) return
  const all = whole || allRows.value
  const body: Model['Job'] = {
    resource: res,
    action,
    all,
    expected: count,
    filters: queryFilter(),
    ids: all ? [] : [...selected.value],
    exclude: all && !whole ? [...selected.value] : [],
  }
  try {
    submitting.value = true
    await confirmAction(
      label(action) + '，范围为' + (all ? '全部筛选结果' : '已勾选记录') + '，共 ' + count + ' 条。',
      '确认批量操作'
    )
    await write('/jobs', body, 'POST', jobKey + '-' + action + (whole ? '-whole' : ''))
    selectAll(false)
    ElMessage.success('任务已提交')
    router.push('/jobs')
  } catch (e) {
    showError(e)
  } finally {
    submitting.value = false
  }
}
async function failures(id: number) {
  jobs.value = await get<Model['Failures']>('/jobs/' + id + '/failures')
  failuresVisible.value = true
}
async function retry(id: number) {
  await confirmAction('重试此任务的失败项目？')
  await write('/jobs/' + id + '/retry')
  load()
}
async function reconcile() {
  const check = await write<Model['Check']>('/funds/reconcile')
  const issues = [
    ['钱包', check.wallet_errors],
    ['批次', check.batch_errors],
    ['卡密', check.card_errors],
  ] as const
  const problems = issues.filter(([, ids]) => ids.length).map(([name, ids]) => name + ' #' + ids.join('、'))
  await ElMessageBox.alert(
    '共核对 ' +
      check.wallets +
      ' 个钱包，余额合计 ' +
      money(check.balance) +
      '。' +
      (problems.length ? '差异记录为 ' + problems.join('，') : '钱包余额、批次和卡密核对一致。'),
    '对账结果',
    { type: problems.length ? 'warning' : 'success' }
  )
}
function display(col: Column, row: Row) {
  const v = row[col.key]
  if (col.key === 'price' && row.kind === 'wallet') return money(row.wallet_value)
  if (col.key === 'cost' && row.kind === 'wallet') return '—'
  if (col.key === 'result' && v === 'OK') return '成功'
  if (col.key === 'tail') return '•••• ' + v
  if (col.key === 'rate_bp') return v / 100 + '%'
  if (col.key === 'success') return row.done - row.failed
  if (col.key === 'benefits') return benefits(row)
  if (col.key === 'online_seconds') return timeBalance(v)
  if (col.key === 'owner' || col.key === 'parent_name') return v || '平台'
  if (col.key === 'username' && res === 'audit') return v || '客户端'
  if (col.key === 'app_name') return v || '平台钱包'
  if (col.key === 'expires_at' && !v) return res === 'users' ? '—' : '长期'
  if (v === null || v === undefined || v === '') return '—'
  if (col.format === 'money') return money(v)
  if (col.format === 'number') return integer(v)
  if (col.format === 'time') return dateTime(v)
  if (col.format === 'label') return label(v)
  return v
}
function flag(row: Row) {
  if (row.login_allowed === false) return '登录方式已暂停'
  if (row.card_status === 'void') return '卡密已作废'
  if (row.card_status === 'frozen') return '卡密已冻结'
  if (res === 'users') return row.frozen ? '已冻结' : row.online ? '在线' : '离线'
  if (res === 'agents') return row.disabled ? '已冻结' : '正常'
  return row.enabled ? '启用' : '已停用'
}
function tone(row: Row) {
  if (row.login_allowed === false || ['void', 'frozen'].includes(row.card_status)) return 'danger'
  if (row.frozen || row.disabled || row.status === 'stopped' || row.status === 'void') return 'danger'
  if (row.enabled === false || row.status === 'used' || (res === 'users' && !row.online)) return 'info'
  if (row.status === 'new' || row.status === 'free') return 'primary'
  return 'success'
}
function byAgent(id?: number) {
  if (id !== undefined) filters.value.parent_id = String(id)
  else delete filters.value.parent_id
  apply()
}
async function treeLoad(node: Row, resolve: (nodes: Row[]) => void) {
  try {
    const id = node.data?.id || (state.admin ? 0 : state.actor!.id)
    const agents = await get<Model['Nodes']>('/agents/tree', { parent_id: id })
    resolve(agents.map(({ children, ...agent }) => ({ ...agent, leaf: !children })))
  } catch (error) {
    resolve([])
    showError(error)
  }
}
const openBatch = (batch: number) => router.push({ path: '/cards', query: { batch_id: batch } })
function replacements(job: number) {
  router.push({ path: '/batches', query: { job_id: job, app_id: 0 } })
}
const recentEnough = (value: string) => Date.now() - Date.parse(value) < 7 * 86400000
</script>
<template>
  <div class="page-head">
    <h1>{{ pageTitle }}</h1>
    <div class="actions">
      <el-button
        v-if="selectable"
        @click="submitJob('export', !selectedCount)"
        :disabled="!total || submitting"
      >
        <Download :size="16" />
        {{ selectedCount ? '导出所选' : '导出 CSV' }}
      </el-button>
      <el-button v-if="res === 'agents' && state.admin" @click="edit = { type: 'bulletin' }">
        代理公告
      </el-button>
      <el-button v-if="canCreate" type="primary" @click="edit = { type: res }">
        <Plus :size="16" />
        {{ primary[res] }}
      </el-button>
      <el-button v-if="['batches', 'plans'].includes(res)" type="primary" @click="$emit('issue')">
        <Plus :size="16" />
        提卡
      </el-button>
      <el-button v-if="res === 'ledger' && state.admin" type="primary" @click="reconcile">
        <CheckCheck :size="17" />
        核对账目
      </el-button>
      <el-button v-else-if="res === 'ledger'" type="primary" @click="edit = { type: 'redeem' }">
        <Wallet :size="16" />
        代理卡充值
      </el-button>
    </div>
  </div>
  <div v-if="res === 'ledger' && !state.admin" class="panel balance">
    我的可用余额
    <b>{{ money(state.actor!.balance) }}</b>
  </div>
  <div :class="{ 'agent-layout': res === 'agents' && state.admin }">
    <section class="panel tree" v-if="res === 'agents' && state.admin">
      <h2>
        <FolderTree :size="18" />
        代理层级
      </h2>
      <button @click="byAgent()" :class="{ active: !filters.parent_id }">全部代理</button>
      <button @click="byAgent(0)" :class="{ active: filters.parent_id === '0' }">平台直属</button>
      <el-tree
        :key="state.refresh"
        lazy
        :load="treeLoad"
        :props="{ label: 'username', isLeaf: 'leaf' }"
        :expand-on-click-node="false"
        node-key="id"
        @node-click="(node: Row) => byAgent(node.id)"
        :highlight-current="!!filters.parent_id"
        :current-node-key="Number(filters.parent_id)"
      >
        <template #default="{ data }">
          <span :title="'查看 ' + data.username + ' 的直属下级'">{{ data.username }}</span>
        </template>
      </el-tree>
    </section>
    <section class="panel record-table">
      <div v-if="branch" class="branch">
        <div class="panel-head">
          <h2>
            {{ branch.username }}
            <span class="muted">#{{ branch.id }}</span>
          </h2>
          <div class="actions">
            <el-button type="primary" link @click="edit = { type: 'agents', row: branch }">
              代理设置
            </el-button>
            <el-button type="primary" link @click="router.push('/batches?agent_id=' + branch.id)">
              提卡批次
            </el-button>
            <el-button type="primary" link @click="router.push('/ledger?agent_id=' + branch.id)">
              钱包流水
            </el-button>
            <el-button type="primary" @click="edit = { type: 'funds', row: branch }">充值</el-button>
          </div>
        </div>
        <div class="actions">
          余额
          <strong>{{ money(branch.balance) }}</strong>
          提卡费率
          <strong>{{ branch.rate_bp / 100 }}%</strong>
          授权应用
          <strong>{{ branch.apps.length }}</strong>
          直属下级
          <strong>{{ total }}</strong>
        </div>
      </div>
      <div class="toolbar">
        <el-input
          v-model="search"
          clearable
          :placeholder="searchHints[res]"
          @clear="apply"
          @keyup.enter="apply"
          class="search"
        >
          <template #prefix><Search :size="16" /></template>
        </el-input>
        <el-select
          v-if="options[res]"
          v-model="filters.status"
          :placeholder="
            ['plans', 'redemptions', 'batches', 'ledger', 'denylist'].includes(res) ? '全部类型' : '全部状态'
          "
          clearable
          @change="apply"
        >
          <el-option v-for="opt in options[res]" :key="opt" :label="label(opt)" :value="opt" />
        </el-select>
        <el-date-picker
          v-if="res !== 'plans'"
          type="daterange"
          v-model="range"
          start-placeholder="开始日期"
          end-placeholder="结束日期"
          range-separator="至"
          format="YYYY/MM/DD"
          @change="apply"
        />
        <el-button @click="apply" type="primary" plain>查询</el-button>
        <el-button
          v-if="['users', 'redemptions', 'ledger', 'batches'].includes(res)"
          @click="advanced = !advanced"
        >
          <SlidersHorizontal :size="15" />
          筛选
        </el-button>
        <el-button text @click="reset">重置</el-button>
      </div>
      <div v-if="advanced" class="toolbar">
        <el-input v-model="filters.id" placeholder="记录编号" clearable @keyup.enter="apply" />
        <el-input
          v-if="['redemptions', 'ledger'].includes(res)"
          v-model="filters.batch_id"
          placeholder="批次编号"
          clearable
          @keyup.enter="apply"
        />
        <template v-if="res === 'users'">
          <el-input v-model="filters.device" placeholder="绑定设备标识" clearable @keyup.enter="apply" />
          <el-date-picker
            type="daterange"
            v-model="expiry"
            start-placeholder="到期时间从"
            end-placeholder="到期时间至"
            range-separator="至"
            @change="apply"
          />
        </template>
        <template v-if="state.admin || state.actor?.scope !== 'self'">
          <el-input v-model="filters.agent_id" placeholder="代理编号" clearable @keyup.enter="apply" />
          <el-checkbox v-model="filters.tree" true-value="1" false-value="">包含下级</el-checkbox>
        </template>
        <el-button @click="apply">应用筛选</el-button>
      </div>
      <div
        class="toolbar chips"
        v-if="route.query.agent_id || route.query.batch_id || route.query.parent_id || route.query.job_id"
      >
        <span v-if="route.query.job_id">补发任务 #{{ route.query.job_id }}</span>
        <span v-if="route.query.agent_id">
          代理 #{{ route.query.agent_id }}{{ route.query.tree ? ' 及下级' : '' }}
        </span>
        <span v-if="route.query.batch_id">批次 #{{ route.query.batch_id }}</span>
        <span v-if="route.query.parent_id && !branch">
          上级 {{ route.query.parent_id === '0' ? '平台' : '#' + route.query.parent_id }}
        </span>
      </div>
      <div class="toolbar checked" v-if="selectedCount">
        <b>已选 {{ integer(selectedCount) }} 条</b>
        <el-button link type="primary" v-if="!allRows && selectedCount < total" @click="selectAll(true)">
          选择全部 {{ integer(total) }} 条筛选结果
        </el-button>
        <el-button link @click="selectAll(false)">取消选择</el-button>
        <div class="actions push" v-if="res === 'users'">
          <el-button
            v-for="key in ['freeze', 'unfreeze', 'kick', 'unbind'].filter((k) =>
              state.can(k === 'unfreeze' ? 'freeze' : k)
            )"
            :key="key"
            size="small"
            @click="submitJob(key)"
          >
            {{ label(key) }}
          </el-button>
        </div>
      </div>
      <ApplicationList v-if="res === 'apps'" :rows="rows" :loading="busy" @open="openAppAction" />
      <el-table
        v-else
        ref="table"
        v-loading="busy"
        :data="rows"
        row-key="id"
        @selection-change="selectionChanged"
        @sort-change="sort"
        :default-sort="{
          prop: String(route.query.sort || 'id'),
          order: route.query.order === 'asc' ? 'ascending' : 'descending',
        }"
      >
        <el-table-column v-if="selectable" type="selection" width="44" />
        <el-table-column
          v-for="col in visibleCols"
          :key="col.key"
          :prop="col.key"
          :label="col.text"
          :min-width="col.width || 102"
          :sortable="col.sortable ? 'custom' : false"
          :align="['number', 'money'].includes(col.format || '') ? 'right' : 'left'"
          show-overflow-tooltip
        >
          <template #default="{ row }">
            <span v-if="col.format === 'flag' || col.format === 'tag'" class="tag" :class="tone(row)">
              {{ col.format === 'flag' ? flag(row) : label(row[col.key]) }}
            </span>
            <button
              class="text-button"
              v-else-if="col.key === 'batch_id' && row.batch_id && state.can('card_access')"
              @click="openBatch(row.batch_id)"
            >
              #{{ row.batch_id }}
            </button>
            <template v-else-if="col.key === 'progress'">
              <span>{{ row.finished_at ? '已完成' : '处理中' }} · {{ row.done }} / {{ row.total }}</span>
              <el-progress
                :percentage="Math.round((row.done / row.total) * 100)"
                :show-text="false"
                :stroke-width="4"
              />
            </template>
            <strong v-else-if="['username', 'name'].includes(col.key)">{{ display(col, row) }}</strong>
            <span
              v-else
              :class="{
                negative: col.key === 'amount' && row.amount < 0,
                positive: col.key === 'amount' && row.amount > 0,
              }"
            >
              {{ display(col, row) }}
            </span>
          </template>
        </el-table-column>
        <el-table-column v-if="hasActions" label="操作" fixed="right" :width="actionWidth" align="right">
          <template #default="{ row }">
            <el-button
              v-if="['plans', 'agents'].includes(res) && state.admin && row.login_allowed !== false"
              link
              type="primary"
              @click="edit = { type: res, row }"
            >
              设置
            </el-button>
            <el-button
              v-if="res === 'plans' && row.enabled && row.login_allowed"
              link
              type="primary"
              @click="$emit('issue', row)"
            >
              提卡
            </el-button>
            <el-button
              v-if="res === 'agents' && state.can('funds')"
              link
              type="primary"
              @click="edit = { type: 'funds', row }"
            >
              {{ state.admin ? '充值' : '划拨' }}
            </el-button>
            <el-button
              v-if="res === 'agents' && (state.admin || state.actor?.scope !== 'self')"
              link
              type="primary"
              @click="router.push('/ledger?agent_id=' + row.id)"
            >
              流水
            </el-button>
            <el-button v-if="res === 'users'" link type="primary" @click="user = row.id">
              详情
              <ChevronRight :size="14" />
            </el-button>
            <el-button
              v-if="res === 'sessions'"
              link
              type="danger"
              @click="command(row, 'sessions', '结束会话')"
            >
              下线
            </el-button>
            <el-button
              v-if="res === 'denylist'"
              link
              type="primary"
              @click="command(row, 'denylist', '解除限制')"
            >
              移除
            </el-button>
            <template v-if="res === 'batches'">
              <el-button link type="primary" @click="openBatch(row.id)">明细</el-button>
              <span v-if="row.reversed_at" class="muted">已冲正</span>
              <el-button
                v-if="state.admin && row.total && !row.used && !row.void_count"
                link
                type="danger"
                @click="edit = { type: 'refund', row }"
              >
                冲正
              </el-button>
              <el-button
                v-if="!row.reversed_at && (state.admin || row.issuer_id === state.actor?.id)"
                link
                type="primary"
                :disabled="!row.deliverable"
                @click="download('/batches/' + row.id + '/download')"
              >
                {{ row.deliverable ? '下载 ' + row.deliverable + ' 张' : '暂无可交付' }}
              </el-button>
            </template>
            <template v-if="res === 'ledger'">
              <el-button
                v-if="!row.reversed_by && ['deposit', 'transfer_in', 'transfer_out'].includes(row.kind)"
                link
                type="primary"
                @click="edit = { type: 'reverse', row }"
              >
                冲正
              </el-button>
              <span class="muted" v-if="row.reversed_by">已冲正</span>
            </template>
            <template v-if="res === 'jobs'">
              <el-button
                v-if="row.action === 'replace' && row.done > row.failed"
                link
                type="primary"
                @click="replacements(row.id)"
                >补发批次</el-button
              >
              <el-button v-if="row.failed" link type="danger" @click="failures(row.id)">失败项</el-button>
              <el-button
                v-if="row.finished_at && row.failed && recentEnough(row.finished_at)"
                link
                type="primary"
                @click="retry(row.id)"
              >
                重试
              </el-button>
              <el-button
                v-if="row.finished_at && row.action === 'export'"
                link
                type="primary"
                :disabled="!recentEnough(row.finished_at)"
                @click="download('/jobs/' + row.id + '/download')"
              >
                {{ recentEnough(row.finished_at) ? '下载' : '已过期' }}
              </el-button>
            </template>
          </template>
        </el-table-column>
        <template #empty>
          <el-empty
            :description="branch ? '该代理暂无符合筛选条件的直属下级' : '暂无符合筛选条件的记录'"
            :image-size="84"
          />
        </template>
      </el-table>
      <footer class="page-footer">
        <span>共 {{ integer(total) }} 条</span>
        <el-pagination
          background
          layout="sizes, prev, pager, next"
          :pager-count="5"
          :total="total"
          :current-page="page"
          :page-size="size"
          :page-sizes="[10, 20, 50, 100]"
          @current-change="(v: number) => paging({ page: v })"
          @size-change="(v: number) => paging({ size: v, page: 1 })"
        />
      </footer>
    </section>
  </div>
  <AppEditor
    v-if="edit?.type === 'apps'"
    :row="edit.row"
    @close="edit = undefined"
    @saved="appSaved"
    @open="openAppAction"
  />
  <ReleaseDialog
    v-else-if="edit?.row && (edit.type === 'history' || edit.type === 'publish')"
    :app="edit.row"
    :history="edit.type === 'history'"
    @close="edit = undefined"
    @saved="saved"
  />
  <BenefitEditor
    v-else-if="edit?.type === 'plans' || edit?.type === 'users'"
    :type="edit.type"
    :row="edit.row"
    @close="edit = undefined"
    @saved="benefitSaved"
    @issue="(plan) => $emit('issue', plan)"
  />
  <Editor v-else-if="edit" :type="edit.type" :row="edit.row" @close="edit = undefined" @saved="saved" />
  <UserDetail v-if="user" :id="user" @close="user = undefined" @changed="saved" />
  <el-dialog v-model="failuresVisible" title="失败项目（前 200 条）" width="500px">
    <el-table :data="jobs" max-height="420">
      <el-table-column prop="target_id" label="目标编号" width="110" />
      <el-table-column prop="error" label="原因" />
    </el-table>
  </el-dialog>
</template>
