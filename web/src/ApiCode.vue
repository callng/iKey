<script setup lang="ts">
import { computed } from 'vue'
import ApiCopy from './ApiCopy.vue'

const props = defineProps<{ text: string; label: string; json?: boolean }>()
// Render response values as text nodes, including any HTML returned by the application.
const tokens = computed(() => {
  if (!props.json) return [{ value: props.text, kind: '' }]
  return props.text
    .split(/("(?:\\.|[^"\\])*":?|\b(?:true|false|null)\b|-?\d+(?:\.\d+)?)/g)
    .map((value, i) => {
      let kind = ''
      if (i % 2) {
        if (value.endsWith(':')) kind = 'property'
        else if (value.startsWith('"')) kind = 'string'
        else kind = 'literal'
      }
      return { value, kind }
    })
})
</script>

<template>
  <div class="api-code">
    <div class="api-code-title">
      <slot>{{ label }}</slot>
      <ApiCopy :text="text" :label="'复制' + label" />
    </div>
    <pre
      tabindex="0"
    ><code><span v-for="(token, index) in tokens" :key="index" :class="token.kind">{{ token.value }}</span></code></pre>
  </div>
</template>
