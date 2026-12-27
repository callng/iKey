<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  Plus,
  Copy,
  Download,
  ChevronDown,
  ArrowDownUp,
  ArrowDown,
  ArrowUp,
  Snowflake,
  Trash2,
  RotateCcw,
} from '@lucide/vue'
import { useConsole, params, showError, write, type Model, type Page, type Row } from './api'
import { copyCards } from './clipboard'
import { dateTime, integer, label, benefits, timeBalance } from './format'
import CardFilters from './CardFilters.vue'
import CardOperations from './CardOperations.vue'
import UserDetail from './UserDetail.vue'
import './cards.css'

defineEmits<{ issue: [] }>()
const state = useConsole()
const route = useRoute()
const router = useRouter()
const actions = ref<InstanceType<typeof CardOperations>>()
const cardList = ref<HTMLElement>()
const rows = ref<Row[]>([])
const total = ref(0)
const busy = ref(false)
const failed = ref(false)
const copying = ref(new Set<number>())
const user = ref<{ id: number; tab: 'grants' | 'sessions' }>()
const page = computed(() => Number(route.query.page || 1))
const size = computed(() => Number(route.query.size || 20))
const deleted = computed(() => route.query.deleted === '1')
const sortField = computed(() => route.query.sort || 'id')
const ascending = computed(() => route.query.order === 'asc')
const headings = [
  { label: '卡密 / 编号', sort: 'id' },
  { label: '卡类 / 应用' },
  { label: '使用状态', sort: 'used_at' },
  { label: '卡内权益 / 到期情况' },
  { label: '最近取出', sort: 'taken_at' },
  { label: '提卡批次', sort: 'created_at' },
  { label: '操作' },
]
const filters = computed(() => {
  const result: Record<string, string> = {}
  for (const [key, value] of Object.entries(route.query)) {
    if (
      typeof value === 'string' &&
      value &&
      !['q', 'app_id', 'page', 'size', 'before', 'sort', 'order', 'new'].includes(key)
    ) {
      result[key] = value
    }
  }
  if (state.app) result.app_id = String(state.app)
  return result
})
// Complete codes and free text stay in memory and travel only in POST bodies.
const keyword = ref('')
const exact = ref<string[]>([])
const selection = ref(new Set<number>())
const whole = ref(false)
const selected = computed(() =>
  whole.value ? Math.max(0, total.value - selection.value.size) : selection.value.size
)
const checked = (id: number) => whole.value !== selection.value.has(id)
const onPage = computed(() => rows.value.filter((row) => checked(row.id)).length)
const canPerform = computed(() => selected.value > 0 && !busy.value && !actions.value?.pending)
const bulkActions = computed(() => {
  const options: string[] = []
  if (deleted.value) return options
  if (state.can('card_freeze')) options.push('freeze', 'unfreeze')
  if (state.can('cards') && state.can('issue')) options.push('replace')
  if (state.can('cards') || state.can('card_void_active')) options.push('void')
  if (state.can('card_delete')) options.push('delete')
  return options
})
function selectAll(all: boolean) {
  selection.value.clear()
  whole.value = all
}
function choose(id: number, selected: boolean) {
  if (whole.value !== selected) selection.value.add(id)
  else selection.value.delete(id)
}
function selectPage(value: boolean) {
  rows.value.forEach((row) => choose(row.id, value))
}
function perform(action: string, row?: Row) {
  const all = whole.value || (action === 'export' && !selected.value)
  const targets: Model['CardSelection'] = row
    ? { ids: [row.id], expected: 1 }
    : {
        all,
        expected: all && !selected.value ? total.value : selected.value,
        ids: all ? [] : Array.from(selection.value),
        exclude: whole.value && selected.value ? Array.from(selection.value) : [],
        filters: { ...filters.value, q: keyword.value },
        codes: exact.value,
      }
  actions.value?.open(action, targets, row)
}

let serial = 0
let previous = ''
async function load() {
  if (route.name !== 'cards') return
  const seq = ++serial
  const key = JSON.stringify([filters.value, keyword.value, exact.value])
  if (key !== previous) {
    previous = key
    selectAll(false)
  }
  busy.value = true
  failed.value = false
  try {
    const query = params({
      ...filters.value,
      page: page.value,
      size: size.value,
      sort: String(route.query.sort || ''),
      order: String(route.query.order || ''),
      before: String(route.query.before || ''),
    })
    const result = await write<Page>('/cards/search?' + query, { q: keyword.value, codes: exact.value })
    if (seq !== serial) return
    total.value = result.total
    rows.value = result.items
    if (!rows.value.length && page.value > 1) {
      paging({ page: Math.max(1, Math.ceil(total.value / size.value)) })
    }
  } catch (err) {
    if (seq === serial) {
      failed.value = true
      rows.value = []
      total.value = 0
      selectAll(false)
      showError(err)
    }
  } finally {
    if (seq === serial) busy.value = false
  }
}
function apply(values: Record<string, string>, term: string, codes: string[]) {
  keyword.value = term
  exact.value = codes
  const query = {
    ...values,
    app_id: state.app || 0,
    size: size.value,
    sort: route.query.sort,
    order: route.query.order,
  }
  const path = { path: '/cards', query }
  if (router.resolve(path).fullPath === route.fullPath) load()
  else router.replace(path)
}
function paging(change: { page: number; size?: number; sort?: string; order?: string }) {
  const forward = change.page === page.value + 1 && !change.size
  const cursor = forward && sortField.value === 'id' && !ascending.value ? rows.value.at(-1)?.id : undefined
  router.replace({ path: '/cards', query: { ...route.query, ...change, before: cursor } }).then(() => {
    cardList.value?.scrollIntoView({ block: 'start' })
  })
}
function setSort(name: string) {
  paging({
    page: 1,
    sort: name,
    order: sortField.value === name && !ascending.value ? 'asc' : 'desc',
  })
}
function focusFilter(field: 'batch_id' | 'agent_id', id: number) {
  const filter: Record<string, string> = { [field]: String(id) }
  if (deleted.value) filter.deleted = '1'
  apply(filter, '', [])
}
function toggleRemoved() {
  router.push({ path: '/cards', query: { deleted: deleted.value ? undefined : 1 } })
}
watch([() => state.app, deleted], () => {
  keyword.value = ''
  exact.value = []
})
watch(
  () => route.query.batch_id,
  (id) => {
    if (id && !route.query.size) {
      keyword.value = ''
      exact.value = []
    }
  }
)
watch([() => route.fullPath, () => state.refresh], load, { immediate: true })
onBeforeUnmount(() => {
  serial++
})
function changed() {
  selectAll(false)
  load()
}
async function copyOne(row: Row) {
  if (copying.value.has(row.id)) return
  copying.value.add(row.id)
  try {
    await copyCards(row.id)
    if (filters.value.taken) selectAll(false)
    await load()
  } catch (error) {
    showError(error)
  } finally {
    copying.value.delete(row.id)
  }
}

function copyHint(row: Row) {
  if (!row.delivery_access) return '仅限管理员或有交付权限的原提卡人'
  if (row.deleted_at) return '已删除'
  if (row.status === 'void') return '已作废'
  if (row.frozen) return '卡密已冻结'
  if (!row.login_allowed) return '已暂停该登录方式'
  if (row.status === 'used') return row.kind === 'single' ? '已激活，继续使用原卡登录' : '已核销'
  if (!row.has_delivery) return '原交付文件已清理，完整卡密无法恢复'
  return ''
}
function status(row: Row) {
  if (row.status === 'void') return '已作废'
  if (row.kind === 'single') return row.status === 'new' ? '未激活' : '已激活'
  return row.status === 'new' ? '未核销' : '已核销'
}
function expiry(row: Row) {
  if (row.access_kind === 'expired') return row.expires_at ? dateTime(row.expires_at) + ' 已到期' : '已到期'
  if (row.access_kind === 'online_time') return '剩余在线 ' + timeBalance(row.remaining_online_seconds)
  if (row.access_kind === 'free' || row.access_kind === 'points_only') return label(row.access_kind)
  if (row.expires_at) return dateTime(row.expires_at) + ' 到期'
  return ''
}
function availableActions(row: Row) {
  if (row.deleted_at || !row.in_scope) return []
  const unused = row.status === 'new'
  const active = row.kind === 'single' && row.status === 'used'
  const canVoid = (unused && state.can('cards')) || (active && state.can('card_void_active'))
  const operations: string[] = []
  if (
    unused &&
    !row.frozen &&
    row.login_allowed &&
    row.issuer_id === state.actor?.id &&
    state.can('cards') &&
    state.can('issue')
  )
    operations.push('replace')
  if (canVoid) operations.push('void')
  if (state.can('card_delete') && (canVoid || !(unused || active))) operations.push('delete')
  return operations
}
function canFreeze(row: Row) {
  return (
    !row.deleted_at &&
    row.in_scope &&
    state.can('card_freeze') &&
    (row.status === 'new' || (row.status === 'used' && row.kind === 'single'))
  )
}
</script>

<template>
  <div class="page-head inventory-head">
    <div class="actions">
      <h1>{{ deleted ? '已删除的卡密' : '卡密管理' }}</h1>
      <el-button link :type="deleted ? 'primary' : 'default'" @click="toggleRemoved">
        <component :is="deleted ? RotateCcw : Trash2" :size="14" />{{ deleted ? '返回卡库' : '已删除' }}
      </el-button>
    </div>
    <div class="actions">
      <el-button :disabled="!total || busy || actions?.pending" @click="perform('export')">
        <Download :size="16" />{{ selected ? '导出所选' : '导出 CSV' }}
      </el-button>
      <el-button v-if="state.can('issue') && !deleted" type="primary" @click="$emit('issue')"
        ><Plus :size="16" />提卡</el-button
      >
    </div>
  </div>
  <section class="panel inventory">
    <CardFilters
      :key="String(state.app) + '-' + deleted"
      :filters="filters"
      :keyword="keyword"
      :exact="exact"
      @apply="apply"
    />
    <div class="inventory-bulk" :class="{ chosen: selected }">
      <div class="actions inventory-selection">
        <el-checkbox
          :model-value="!!rows.length && onPage === rows.length"
          :indeterminate="onPage > 0 && onPage < rows.length"
          :disabled="!rows.length || busy"
          @change="selectPage(!!$event)"
          >本页</el-checkbox
        >
        <strong v-if="selected">已选 {{ integer(selected) }} 张</strong>
        <button
          class="text-button"
          v-if="total && selected < total"
          :disabled="busy"
          @click="selectAll(true)"
        >
          全选 {{ integer(total) }} 张筛选结果
        </button>
        <button v-if="selected || whole" class="text-button clear-picks" @click="selectAll(false)">
          取消选择
        </button>
      </div>
      <div class="actions card-commands">
        <el-button
          v-if="state.can('issue') && !deleted"
          size="small"
          :disabled="!canPerform"
          type="primary"
          plain
          @click="perform('copy')"
        >
          <Copy :size="14" />复制所选
        </el-button>
        <el-button
          v-for="op in bulkActions"
          :key="op"
          :disabled="!canPerform"
          size="small"
          :type="['void', 'delete'].includes(op) ? 'danger' : 'default'"
          plain
          @click="perform(op)"
        >
          {{ op === 'replace' ? '补发' : label(op) }}
        </el-button>
      </div>
    </div>
    <CardOperations ref="actions" @changed="changed" />
    <div v-loading="busy" ref="cardList" class="card-list">
      <div class="inventory-row inventory-heading">
        <template v-for="heading in headings" :key="heading.label">
          <button v-if="heading.sort" @click="setSort(heading.sort)">
            {{ heading.label }}
            <ArrowDownUp v-if="sortField !== heading.sort" :size="13" />
            <component
              v-else
              :is="ascending ? ArrowUp : ArrowDown"
              :size="13"
              :aria-label="ascending ? '升序' : '降序'"
            />
          </button>
          <span v-else>{{ heading.label }}</span>
        </template>
      </div>
      <article v-for="row in rows" :key="row.id" class="inventory-row" :class="{ chosen: checked(row.id) }">
        <div class="card-identity">
          <el-checkbox
            :aria-label="'选择卡密 ' + row.tail"
            :model-value="checked(row.id)"
            :disabled="busy"
            @change="choose(row.id, !!$event)"
          />
          <div>
            <div class="card-tail">
              <strong>•••• {{ row.tail }}</strong>
              <el-tooltip :content="copyHint(row) || '复制完整卡密'" placement="top">
                <span>
                  <button
                    class="icon-btn"
                    :disabled="!!copyHint(row) || copying.has(row.id)"
                    :aria-label="'复制卡密 ' + row.tail"
                    @click="copyOne(row)"
                  >
                    <Copy :size="15" />
                  </button>
                </span>
              </el-tooltip>
            </div>
            <small>#{{ row.id }} · {{ label(row.kind) }}</small>
          </div>
        </div>
        <div class="card-plan">
          <strong :title="row.name">{{ row.name }}</strong>
          <small>{{ row.app_name || '平台钱包' }}</small>
        </div>
        <div class="card-state">
          <span
            class="tag"
            :class="
              row.status === 'void' || row.frozen ? 'danger' : row.status === 'new' ? 'primary' : 'success'
            "
          >
            <Snowflake v-if="row.frozen" :size="12" />{{ row.frozen ? '已冻结' : status(row) }}
          </span>
          <small v-if="row.deleted_at">删除于 {{ dateTime(row.deleted_at) }}</small>
          <small v-else-if="row.frozen">{{ status(row) }}</small>
          <small v-else-if="row.void_reason" :title="row.void_reason">{{ row.void_reason }}</small>
          <small v-if="row.used_at" :title="(row.kind === 'single' ? '激活' : '核销') + '时间'">{{
            dateTime(row.used_at)
          }}</small>
          <small v-if="!row.login_allowed" class="negative">登录方式已暂停</small>
        </div>
        <div class="card-benefits">
          <span :title="benefits(row)">{{ benefits(row) }}</span>
          <small v-if="expiry(row)" :class="{ negative: row.access_kind === 'expired' }">{{
            expiry(row)
          }}</small>
        </div>
        <div class="card-taken">
          <template v-if="row.status === 'new' && !row.has_delivery">
            <span class="negative">原文件已清理</span>
            <button
              v-if="availableActions(row).includes('replace')"
              class="text-button"
              @click="perform('replace', row)"
            >
              作废并补发
            </button>
            <small v-else-if="row.login_allowed && !row.frozen">{{
              row.issuer_id === state.actor?.id ? '需获得补发权限' : '请联系原提卡人补发'
            }}</small>
          </template>
          <template v-if="row.taken_at">
            <span class="card-taker">{{ row.taken_by }}</span>
            <small>{{ dateTime(row.taken_at) }}</small>
          </template>
          <span v-else-if="row.status !== 'new' || row.has_delivery" class="muted">{{
            row.status === 'new' ? '尚未取出' : '—'
          }}</span>
        </div>
        <div class="card-batch">
          <button class="text-button" @click="focusFilter('batch_id', row.batch_id)">
            #{{ row.batch_id }}
          </button>
          ·
          <button
            v-if="state.admin || state.actor?.scope !== 'self'"
            class="issuer-filter"
            :title="'按提卡人筛选 · #' + row.issuer_id + ' ' + row.issuer"
            @click="focusFilter('agent_id', row.issuer_id)"
          >
            {{ row.issuer }}
          </button>
          <template v-else>{{ row.issuer }}</template>
          <small>{{ dateTime(row.created_at) }}</small>
        </div>
        <div class="actions card-row-actions">
          <el-button
            v-if="row.subject_id"
            link
            type="primary"
            @click="user = { id: row.subject_id, tab: 'grants' }"
            >授权</el-button
          >
          <el-button
            v-if="canFreeze(row)"
            link
            type="primary"
            @click="perform(row.frozen ? 'unfreeze' : 'freeze', row)"
            >{{ row.frozen ? '解冻' : '冻结' }}</el-button
          >
          <el-dropdown
            v-if="availableActions(row).length || row.subject_id"
            trigger="click"
            @command="
              (op: string) =>
                op === 'sessions' ? (user = { id: row.subject_id, tab: 'sessions' }) : perform(op, row)
            "
          >
            <button class="text-button">更多 <ChevronDown :size="13" /></button>
            <template #dropdown>
              <el-dropdown-menu>
                <el-dropdown-item v-if="row.subject_id" command="sessions">设备与会话</el-dropdown-item>
                <el-dropdown-item v-for="op in availableActions(row)" :key="op" :command="op">
                  <span :class="{ negative: op !== 'replace' }">{{ label(op) }}</span>
                </el-dropdown-item>
              </el-dropdown-menu>
            </template>
          </el-dropdown>
          <span v-else-if="!canFreeze(row)" class="muted">{{ row.in_scope ? '—' : '已转交' }}</span>
        </div>
      </article>
      <el-empty
        v-if="!busy && !rows.length"
        :description="failed ? '卡密加载失败' : deleted ? '没有符合条件的已删除卡密' : '没有符合条件的卡密'"
        :image-size="84"
      >
        <el-button v-if="failed" @click="load">重新加载</el-button>
        <el-button v-else-if="!deleted && state.can('issue')" type="primary" @click="$emit('issue')"
          >提卡</el-button
        >
      </el-empty>
    </div>
    <footer class="page-footer">
      <span>共 {{ integer(total) }} 张</span>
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
  <UserDetail
    v-if="user"
    :id="user.id"
    :initial-tab="user.tab"
    @close="user = undefined"
    @changed="changed"
  />
</template>
