<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import {
  UsersRound,
  Radio,
  Ticket,
  ScanLine,
  ArrowRight,
  Plus,
  ArrowUpRight,
  Boxes,
  Wallet,
  Banknote,
  CalendarDays,
} from '@lucide/vue'
import { useConsole, showError, type Model, type Query, type Row, get, list } from './api'
import { integer, money, dayRange, dates, label, dateTime } from './format'
import Chart from './Chart.vue'

defineEmits<{ issue: [] }>()
const state = useConsole()
const router = useRouter()
const report = ref<Model['Report']>()
const recent = ref<Row[]>([])
const days = ref(7)
const range = ref<Date[]>(dayRange(7))
const busy = ref(false)
const agent = ref<number>()
const tree = ref(false)
const agents = ref<Row[]>([])
const query = computed(() => ({
  agent_id: agent.value,
  tree: tree.value ? '1' : undefined,
  ...dates(range.value),
}))
const filters = computed(() => ({ app_id: state.app, ...query.value }))

let serial = 0
async function refresh() {
  if (!range.value?.length) return
  const seq = ++serial
  busy.value = true
  try {
    const [data, records] = await Promise.all([
      get<Model['Report']>('/reports', filters.value),
      state.can('issue') ? list('batches', { ...filters.value, size: 6 }) : Promise.resolve({ items: [] }),
    ])
    if (seq !== serial) return
    report.value = data
    recent.value = records.items
  } catch (error) {
    if (seq === serial) showError(error)
  } finally {
    if (seq === serial) busy.value = false
  }
}
async function findAgents(q = '') {
  if (!state.can('agents')) return
  agents.value = (await list('agents', { q, size: 100 })).items
}
watch([filters, () => state.refresh], refresh, { immediate: true })
watch(
  () => state.refresh,
  () => findAgents(),
  { immediate: true }
)
function go(resource: string, extra: Query = {}, current = false) {
  if (
    !state.can(
      ['batches', 'cards', 'redemptions'].includes(resource)
        ? 'issue'
        : resource === 'ledger'
          ? 'login'
          : 'users'
    )
  )
    return
  const f = current ? { agent_id: agent.value, tree: query.value.tree } : query.value
  router.push({ path: '/' + resource, query: { ...f, ...extra } })
}
const stats = computed(() => {
  const r = report.value
  return r
    ? [
        {
          name: '用户总数',
          number: r.users,
          icon: UsersRound,
          tone: 'blue',
          extra: '新增用户',
          sub: r.registrations,
          click: () => go('users', {}, true),
        },
        {
          name: '当前在线',
          number: r.online,
          icon: Radio,
          tone: 'green',
          extra: '7 天内到期',
          sub: r.expiring,
          click: () => go('users', { status: 'online' }, true),
        },
        {
          name: '提卡数量',
          number: r.issued,
          icon: Ticket,
          tone: 'purple',
          extra: '可交付库存',
          sub: r.available,
          click: () => go('batches'),
        },
        {
          name: '激活与核销',
          number: r.used,
          icon: ScanLine,
          tone: 'amber',
          extra: '登录卡激活',
          sub: r.activations,
          click: () => go('redemptions'),
        },
      ]
    : []
})
const series = [
  { key: 'issued', name: '提卡数量', color: '#3859ed', resource: 'batches' },
  { key: 'used', name: '激活与核销', color: '#18ae94', resource: 'redemptions' },
  { key: 'registrations', name: '新增用户', color: '#f6a545', resource: 'users' },
] as const
const trend = computed(() => {
  const points = report.value?.trend ?? []
  return {
    tooltip: { trigger: 'axis', confine: true },
    grid: { left: 42, top: 40, right: 22, bottom: 34 },
    legend: {
      top: 0,
      right: 8,
      itemGap: 20,
      icon: 'circle',
      itemWidth: 8,
      itemHeight: 8,
      textStyle: { color: '#627088' },
    },
    xAxis: {
      type: 'category',
      boundaryGap: false,
      data: points.map((item) => item.day.slice(5).replace('-', '/')),
      axisLine: { show: false },
      axisTick: { show: false },
      axisLabel: { color: '#79849a', margin: 14, hideOverlap: true },
    },
    yAxis: {
      type: 'value',
      minInterval: 1,
      axisLabel: { color: '#79849a' },
      splitLine: { lineStyle: { type: 'dashed', color: '#e6eaf1' } },
    },
    series: series.map((s, index) => ({
      type: 'line',
      name: s.name,
      data: points.map((p) => p[s.key]),
      smooth: 0.25,
      showSymbol: points.length <= 14,
      symbolSize: 6,
      symbol: 'circle',
      lineStyle: { width: 2.5 },
      color: s.color,
      emphasis: { focus: 'series' },
      areaStyle:
        index === 0
          ? {
              color: {
                type: 'linear',
                x: 0,
                y: 0,
                x2: 0,
                y2: 1,
                colorStops: [
                  { offset: 0, color: '#dae2ff' },
                  { offset: 1, color: 'rgba(232,237,255,0)' },
                ],
              },
            }
          : undefined,
    })),
  }
})
function openPoint(index: number, line: number) {
  const point = report.value?.trend[index]
  if (!point) return
  const date = new Date(point.day + 'T00:00:00')
  go(series[line].resource, dates([date, date]))
}
const groups = computed(() =>
  [
    { name: '有效期超过 7 天', value: report.value?.long_term || 0, color: '#3859ed', status: 'long_term' },
    { name: '7 天内到期', value: report.value?.expiring || 0, color: '#ffaf45', status: 'expiring' },
    { name: '在线时长可用', value: report.value?.online_time || 0, color: '#05b49b', status: 'online_time' },
    { name: '纯点数授权', value: report.value?.points_only || 0, color: '#8861ef', status: 'points_only' },
    { name: '免费运营', value: report.value?.free || 0, color: '#78bbfc', status: 'free' },
    { name: '已到期或未授权', value: report.value?.expired || 0, color: '#cad2e1', status: 'expired' },
  ].filter((item) => item.value || ['expiring', 'long_term', 'expired'].includes(item.status))
)
const pie = computed(() => ({
  tooltip: { trigger: 'item', confine: true, formatter: '{b} · {c}' },
  series: [
    {
      type: 'pie',
      radius: ['70%', '92%'],
      label: { show: false },
      stillShowZeroSum: false,
      data: report.value?.users
        ? groups.value.map((g) => ({
            ...g,
            itemStyle: { color: g.color, borderWidth: 2, borderColor: '#fff', borderRadius: 5 },
          }))
        : [{ value: 1, itemStyle: { color: '#edf0f6' }, tooltip: { show: false }, silent: true }],
    },
  ],
}))
function openGroup(i: number) {
  if (report.value?.users) go('users', { status: groups.value[i].status }, true)
}
</script>

<template>
  <div class="page-head">
    <div><h1>运营概览</h1></div>
    <div class="actions">
      <el-select
        v-if="state.can('agents') && (state.admin || state.actor?.scope !== 'self')"
        v-model="agent"
        clearable
        placeholder="全部代理"
        filterable
        remote
        :remote-method="findAgents"
        style="width: 142px"
      >
        <el-option v-for="a in agents" :key="a.id" :value="a.id" :label="a.username" />
      </el-select>
      <el-checkbox v-if="agent" v-model="tree">含下级</el-checkbox>
      <el-select
        v-model="days"
        @change="
          (v: number) => {
            if (v) range = dayRange(v)
          }
        "
        style="width: 138px"
      >
        <template #prefix><CalendarDays :size="16" /></template>
        <el-option v-for="d in [7, 30, 90]" :key="d" :value="d" :label="'近 ' + d + ' 天'" />
        <el-option :value="0" label="自定义" />
      </el-select>
      <el-date-picker
        v-if="!days"
        v-model="range"
        type="daterange"
        range-separator="至"
        :clearable="false"
        style="width: 252px"
      />
      <el-button v-if="state.can('issue') && state.apps.length" type="primary" @click="$emit('issue')">
        <Plus :size="17" />
        提卡
      </el-button>
      <el-button v-else-if="state.admin" type="primary" @click="router.push('/apps?new=1')">
        <Boxes :size="17" />
        创建应用
      </el-button>
    </div>
  </div>
  <section v-loading="busy" class="dashboard">
    <div v-if="report" class="metrics">
      <button v-for="stat in stats" :key="stat.name" class="panel metric" @click="stat.click">
        <span>{{ stat.name }}</span>
        <div class="metric-icon" :class="stat.tone"><component :is="stat.icon" :size="21" /></div>
        <strong>{{ integer(stat.number) }}</strong>
        <div>
          {{ stat.extra }}
          <b>{{ integer(stat.sub) }}</b>
        </div>
      </button>
    </div>
    <div class="insights" v-if="report">
      <article class="panel trend">
        <h2>业务趋势</h2>
        <Chart :options="trend" @select="openPoint" />
      </article>
      <article class="panel distribution">
        <h2>启动授权分布</h2>
        <div class="pie">
          <Chart :options="pie" @select="openGroup" />
          <div>
            <strong>{{ integer(report.users) }}</strong>
            <span>全部用户</span>
          </div>
        </div>
        <button v-for="(g, i) in groups" :key="g.name" @click="openGroup(i)">
          <i :style="{ background: g.color }"></i>
          {{ g.name }}
          <b class="push">{{ integer(g.value) }}</b>
        </button>
      </article>
    </div>
    <div class="insights secondary" v-if="report">
      <article class="panel" v-if="state.can('issue')">
        <div class="panel-head">
          <h2>最近提卡</h2>
          <button v-if="report.frozen_cards" class="push" @click="go('cards', { frozen: '1' }, true)">
            已冻结 {{ integer(report.frozen_cards) }} 张
          </button>
          <button @click="go('batches')">
            查看全部
            <ArrowRight :size="15" />
          </button>
        </div>
        <el-table
          :data="recent"
          @row-click="(row: Row) => go('cards', { batch_id: row.id }, true)"
          class="click-rows"
        >
          <el-table-column label="卡类" min-width="145" show-overflow-tooltip>
            <template #default="{ row }">
              <strong>{{ row.name }}</strong>
            </template>
          </el-table-column>
          <el-table-column label="用途" min-width="108">
            <template #default="{ row }">{{ label(row.kind) }}</template>
          </el-table-column>
          <el-table-column label="提卡人" prop="issuer" min-width="90" />
          <el-table-column label="数量" prop="quantity" align="right" width="70" />
          <el-table-column label="时间" min-width="150" align="right">
            <template #default="{ row }">{{ dateTime(row.created_at) }}</template>
          </el-table-column>
          <template #empty><el-empty description="该时段暂无提卡记录" :image-size="58" /></template>
        </el-table>
      </article>
      <article class="panel finance">
        <div class="panel-head">
          <h2>资金概况</h2>
          <Wallet :size="19" />
        </div>
        <button class="cash" @click="go('batches')">
          <span>
            提卡扣款
            <ArrowUpRight :size="15" />
          </span>
          <strong>{{ money(report.spent) }}</strong>
        </button>
        <button class="money-row" @click="go('ledger')">
          <Banknote :size="18" />
          钱包入账
          <b class="push">{{ money(report.income) }}</b>
        </button>
        <button class="money-row" @click="go('ledger')">
          <Wallet :size="18" />
          钱包支出
          <b class="push">{{ money(report.outgoing) }}</b>
        </button>
        <p v-if="state.app" class="muted">钱包流水包含所选代理的全部应用。</p>
      </article>
    </div>
  </section>
</template>
