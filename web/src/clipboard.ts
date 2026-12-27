import { h } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { write, type Model } from './api'

export async function copyText(value: string, success = '已复制', manual = '请手动复制，点击内容可全选') {
  try {
    await navigator.clipboard.writeText(value)
    ElMessage.success(success)
  } catch {
    // Some browsers require a fresh user gesture after a network request.
    // WebKit can collapse an existing selection at the end of a click.
    const select = (input: HTMLTextAreaElement) =>
      requestAnimationFrame(() => {
        if (!input.isConnected) return
        input.focus()
        input.select()
      })
    await ElMessageBox.alert(
      h('textarea', {
        class: 'manual-copy',
        'aria-label': '待复制内容',
        rows: Math.min(10, value.split('\n').length + 1),
        value,
        readonly: true,
        spellcheck: false,
        onClick: (event: MouseEvent) => select(event.currentTarget as HTMLTextAreaElement),
        onVnodeMounted: (node) => select(node.el as HTMLTextAreaElement),
      }),
      manual,
      { confirmButtonText: '关闭', closeOnPressEscape: true }
    ).catch(() => {})
  }
}

export function skipReasons(skipped: Record<string, number>) {
  return Object.entries(skipped)
    .map(([reason, count]) => reason + ' ' + count + ' 张')
    .join('，')
}

export async function copyCards(selection: Model['CardSelection'] | number) {
  const result =
    typeof selection === 'number'
      ? await write<Model['CardDelivery']>('/cards/' + selection + '/copy')
      : await write<Model['CardDelivery']>('/cards/copy', selection)
  const skipped = skipReasons(result.skipped)
  if (result.codes.length) {
    const count = result.codes.length + ' 张卡密'
    await copyText(result.codes.join('\n'), '已复制 ' + count, '已取出 ' + count + '，点击全选后复制')
  }
  if (skipped) ElMessage.warning('已跳过 · ' + skipped)
}
