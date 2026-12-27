<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { InputNumberInstance } from 'element-plus'
import { units } from './format'

const seconds = defineModel<number>({ required: true })
const props = withDefaults(defineProps<{ initialUnit?: number; label: string }>(), { initialUnit: 3600 })
function bestUnit(value: number) {
  if (!value) return props.initialUnit
  return units.find((u) => value % u.seconds === 0)?.seconds ?? 1
}
const unit = ref(bestUnit(seconds.value))
const input = ref<InputNumberInstance>()
const count = computed({
  get: () => seconds.value / unit.value,
  set: (value) => (seconds.value = (value || 0) * unit.value),
})
watch(seconds, (value) => {
  if (value % unit.value !== 0) unit.value = bestUnit(value)
})
function changeUnit(next: number) {
  const quantity = count.value
  unit.value = next
  count.value = quantity
}
function preset(value: number) {
  unit.value = bestUnit(value)
  seconds.value = value
}
defineExpose({ preset, focus: () => input.value?.focus() })
</script>

<template>
  <div class="duration-input">
    <el-input-number
      ref="input"
      v-model="count"
      :min="0"
      :max="Math.floor(3153600000 / unit)"
      :precision="0"
      controls-position="right"
      :aria-label="label"
    />
    <el-select :model-value="unit" @change="changeUnit" :aria-label="label + '单位'">
      <el-option v-for="u in units" :key="u.name" :label="u.name" :value="u.seconds" />
    </el-select>
  </div>
</template>
