<script setup lang="ts">
import { ref, watch } from 'vue'
import { Plus, X } from '@lucide/vue'
import { units } from './format'
const props = defineProps<{ cost?: boolean }>()
const values = defineModel<Record<string, number>>({ required: true })
const requirements = defineModel<Record<string, boolean>>('requirements')
const rows = ref(
  Object.entries(values.value).map(([name, value]) => {
    const unit = props.cost ? 1 : units.find((u) => value % u.seconds === 0)!.seconds
    return { name, value: value / unit, unit, requiresGrant: requirements.value?.[name] ?? true }
  })
)
watch(
  rows,
  () => {
    values.value = Object.fromEntries(rows.value.map((row) => [row.name.trim(), row.value * row.unit]))
    if (props.cost) {
      requirements.value = Object.fromEntries(rows.value.map((row) => [row.name.trim(), row.requiresGrant]))
    }
  },
  { deep: true }
)
function valid() {
  const keys = rows.value.map((row) => row.name.trim())
  return (
    new Set(keys).size === keys.length &&
    keys.every((k) => (props.cost || k !== 'app.run') && /^[a-zA-Z][a-zA-Z0-9_.-]{0,63}$/.test(k)) &&
    rows.value.every((row) => row.value >= 1)
  )
}
defineExpose({ valid })
</script>
<template>
  <div class="feature-list">
    <div class="feature" :class="{ 'cost-row': cost }" v-for="(row, i) in rows" :key="i">
      <el-input v-model="row.name" placeholder="例如 report.export" maxlength="64" aria-label="功能标识" />
      <el-input-number v-model="row.value" :min="1" :precision="0" :controls="false" aria-label="数值" />
      <small v-if="cost">点 / 次</small>
      <el-select v-else v-model="row.unit" aria-label="单位">
        <el-option v-for="u in units" :key="u.name" :label="u.name" :value="u.seconds" />
      </el-select>
      <el-checkbox v-if="cost" v-model="row.requiresGrant">另需功能授权</el-checkbox>
      <button class="icon-btn" type="button" title="移除" @click="rows.splice(i, 1)"><X :size="16" /></button>
    </div>
    <el-button
      link
      type="primary"
      :disabled="rows.length >= 64"
      @click="rows.push({ name: '', value: cost ? 1 : 30, unit: cost ? 1 : 86400, requiresGrant: false })"
    >
      <Plus :size="15" />
      添加{{ cost ? '计费功能' : '授权' }}
    </el-button>
  </div>
</template>
