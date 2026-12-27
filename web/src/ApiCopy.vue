<script setup lang="ts">
import { Copy } from '@lucide/vue'
import { ElMessage } from 'element-plus'

const props = defineProps<{ text: string; label: string }>()

async function copy() {
  try {
    await navigator.clipboard.writeText(props.text)
    ElMessage.success('已复制')
  } catch {
    ElMessage.error('浏览器无法访问剪贴板，请选中文本复制')
  }
}
</script>

<template>
  <button type="button" class="api-copy" :title="label" :aria-label="label" @click="copy">
    <Copy :size="15" />
  </button>
</template>
