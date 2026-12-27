<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { ClipboardList, Search, SlidersHorizontal } from '@lucide/vue'
import { all, useConsole, showError, type Row } from './api'
import { dates, label, restoreDates } from './format'

const props = defineProps<{ filters: Record<string, string>; keyword: string; exact: string[] }>()
const emit = defineEmits<{ apply: [values: Record<string, string>, keyword: string, codes: string[]] }>()
const state = useConsole()
const route = useRoute()
const filters = ref<Record<string, string>>({})
const search = ref(props.keyword)
const codes = ref<string[]>(props.exact)
watch(
  () => props.exact,
  (value) => {
    codes.value = value
    search.value = props.keyword
  }
)
const paste = ref('')
const pastedCodes = computed(() =>
  Array.from(
    new Set(
      paste.value
        .toUpperCase()
        .split(/[\s,，;；]+/)
        .filter(Boolean)
    )
  )
)
const pasting = ref(false)
const advanced = ref(false)
const created = ref<Date[] | null>(null)
const used = ref<Date[] | null>(null)
const plans = ref<Row[]>([])
const planChoices = computed(() =>
  plans.value.filter(
    (p) => (!state.app || p.app_id === state.app) && (!filters.value.kind || p.kind === filters.value.kind)
  )
)
const kinds = computed(() =>
  state.admin && !state.app ? ['single', 'recharge', 'wallet'] : ['single', 'recharge']
)
const statuses = computed(() => {
  const kind = filters.value.kind
  if (!kind) return { new: '未使用', used: '已使用', void: '已作废' }
  return {
    new: kind === 'single' ? '未激活' : '未核销',
    used: kind === 'single' ? '已激活' : '已核销',
    void: '已作废',
  }
})
const advancedKeys = ['id', 'agent_id', 'tree', 'taken', 'used_from', 'used_to']
const hasAdvanced = computed(() => advancedKeys.some((key) => props.filters[key]))

watch(
  () => state.refresh,
  async () => {
    if (!state.can('issue')) return
    try {
      plans.value = await all('plans')
    } catch (err) {
      showError(err)
    }
  },
  { immediate: true }
)

watch(
  () => props.filters,
  (query) => {
    filters.value = { ...query }
    created.value = restoreDates(query.from, query.to)
    used.value = restoreDates(query.used_from, query.used_to)
    if (hasAdvanced.value) advanced.value = true
  },
  { immediate: true }
)

function apply() {
  const range = dates(created.value)
  const usage = dates(used.value)
  const params: Record<string, string | undefined> = {
    ...filters.value,
    from: range.from,
    to: range.to,
    used_from: usage.from,
    used_to: usage.to,
  }
  const values: Record<string, string> = {}
  for (const [key, value] of Object.entries(params)) {
    if (value && key !== 'app_id' && (key !== 'tree' || params.agent_id)) values[key] = value
  }
  const term = search.value.trim()
  if (/^[A-Za-z0-9-]{0,12}[A-Z2-7]{26}$/i.test(term)) {
    codes.value = [term]
    search.value = ''
  }
  emit('apply', values, search.value.trim(), codes.value)
}
function changeKind() {
  delete filters.value.plan_id
  apply()
}
function pasteCodes() {
  codes.value = pastedCodes.value
  search.value = ''
  pasting.value = false
  paste.value = ''
  apply()
}
function interceptPaste(event: ClipboardEvent) {
  const input = event.clipboardData?.getData('text').trim()
  if (!input || !/[\r\n,，;；]/.test(input)) return
  event.preventDefault()
  paste.value = input
  pasting.value = true
}
function clearCodes() {
  codes.value = []
  apply()
}
function clearBatch() {
  delete filters.value.batch_id
  apply()
}
function reset() {
  filters.value = route.query.deleted === '1' ? { deleted: '1' } : {}
  created.value = used.value = null
  advanced.value = false
  search.value = ''
  codes.value = []
  apply()
}
</script>

<template>
  <div class="inventory-filters">
    <div class="actions filter-main">
      <el-input
        v-if="!codes.length"
        v-model="search"
        clearable
        placeholder="卡密、尾号、卡类、提卡人或批次备注"
        class="card-search"
        autocomplete="off"
        @clear="apply"
        @keyup.enter="apply"
        @paste="interceptPaste"
      >
        <template #prefix><Search :size="16" /></template>
      </el-input>
      <el-tag v-else closable size="large" @close="clearCodes">精确查找 {{ codes.length }} 张卡密</el-tag>
      <el-button class="bulk-search" @click="pasting = true"><ClipboardList :size="16" />批量查卡</el-button>
      <el-select v-model="filters.kind" placeholder="全部用途" clearable @change="changeKind">
        <el-option v-for="kind in kinds" :key="kind" :value="kind" :label="label(kind)" />
      </el-select>
      <el-select
        v-if="state.can('issue')"
        v-model="filters.plan_id"
        placeholder="全部卡类"
        filterable
        clearable
        @change="apply"
      >
        <el-option
          v-for="plan in planChoices"
          :key="plan.id"
          :value="String(plan.id)"
          :label="(state.app ? '' : (plan.app_name || '平台') + ' · ') + plan.name"
        />
      </el-select>
      <el-input
        v-else
        v-model="filters.plan_id"
        clearable
        placeholder="卡类编号"
        @keyup.enter="apply"
        @clear="apply"
      />
      <el-select v-model="filters.status" placeholder="使用状态" clearable @change="apply">
        <el-option v-for="(name, value) in statuses" :key="value" :label="name" :value="value" />
      </el-select>
      <el-select
        v-if="!filters.deleted"
        v-model="filters.frozen"
        placeholder="冻结状态"
        clearable
        @change="apply"
      >
        <el-option label="未冻结" value="0" />
        <el-option label="已冻结" value="1" />
      </el-select>
      <el-date-picker
        v-model="created"
        type="daterange"
        start-placeholder="提卡日期"
        end-placeholder="结束日期"
        range-separator="至"
        format="YYYY/MM/DD"
        @change="apply"
      />
      <el-button type="primary" plain @click="apply">查询</el-button>
      <el-button
        :type="advanced || hasAdvanced ? 'primary' : 'default'"
        :plain="advanced || hasAdvanced"
        :aria-expanded="advanced"
        @click="advanced = !advanced"
      >
        <SlidersHorizontal :size="15" />{{ advanced ? '收起筛选' : '更多筛选' }}
      </el-button>
      <el-button text @click="reset">重置</el-button>
      <el-tag v-if="props.filters.batch_id && !advanced" closable @close="clearBatch"
        >批次 #{{ props.filters.batch_id }}</el-tag
      >
    </div>
    <div v-if="advanced" class="actions card-advanced">
      <el-input
        v-model.trim="filters.id"
        placeholder="卡密编号"
        clearable
        @keyup.enter="apply"
        @clear="apply"
      />
      <el-input
        v-model.trim="filters.batch_id"
        aria-label="批次编号"
        placeholder="批次编号"
        clearable
        @keyup.enter="apply"
        @clear="apply"
      >
        <template #prepend>批次</template>
      </el-input>
      <template v-if="state.admin || state.actor?.scope !== 'self'">
        <el-input
          v-model.trim="filters.agent_id"
          placeholder="提卡人编号"
          clearable
          @keyup.enter="apply"
          @clear="apply"
        />
        <el-checkbox
          v-model="filters.tree"
          :disabled="!filters.agent_id"
          true-value="1"
          false-value=""
          @change="apply"
          >包含下级</el-checkbox
        >
      </template>
      <el-select v-model="filters.taken" placeholder="交付状态" clearable @change="apply">
        <el-option label="尚未取出" value="new" />
        <el-option label="已取出" value="taken" />
        <el-option label="可交付" value="available" />
        <el-option label="原文件已清理" value="missing" />
      </el-select>
      <el-date-picker
        v-model="used"
        type="daterange"
        start-placeholder="激活 / 核销"
        end-placeholder="结束日期"
        range-separator="至"
        format="YYYY/MM/DD"
        @change="apply"
      />
    </div>
    <el-dialog
      append-to-body
      v-model="pasting"
      title="批量查卡"
      width="500px"
      align-center
      class="editor-dialog"
      :close-on-click-modal="false"
      @closed="paste = ''"
    >
      <el-input
        v-model="paste"
        type="textarea"
        autocomplete="off"
        :rows="7"
        :spellcheck="false"
        placeholder="粘贴完整卡密，每行一张，重复的卡密会自动合并"
      />
      <template #footer>
        <el-button @click="pasting = false">取消</el-button>
        <el-button type="primary" :disabled="!pastedCodes.length" @click="pasteCodes">查找卡密</el-button>
      </template>
    </el-dialog>
  </div>
</template>
