<script setup lang="ts">
import { ref, onMounted, watch, onBeforeUnmount } from 'vue'
import { use, init, type ECharts, type EChartsCoreOption } from 'echarts/core'
import { LineChart, PieChart } from 'echarts/charts'
import { GridComponent, TooltipComponent, LegendComponent, GraphicComponent } from 'echarts/components'
import { CanvasRenderer } from 'echarts/renderers'
use([LineChart, PieChart, GridComponent, TooltipComponent, LegendComponent, GraphicComponent, CanvasRenderer])
const props = defineProps<{ options: EChartsCoreOption }>()
const emit = defineEmits<{ select: [index: number, series: number] }>()
const node = ref<HTMLDivElement>()
let chart: ECharts | undefined
const resize = new ResizeObserver(() => chart?.resize())
onMounted(() => {
  chart = init(node.value!)
  chart.setOption(props.options)
  resize.observe(node.value!)
  chart.on('click', (params) => emit('select', params.dataIndex, params.seriesIndex || 0))
})
watch(
  () => props.options,
  (opts) => chart?.setOption(opts, true)
)
onBeforeUnmount(() => {
  resize.disconnect()
  chart?.dispose()
})
</script>
<template><div class="chart" ref="node"></div></template>
