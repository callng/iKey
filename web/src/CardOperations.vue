<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { X } from '@lucide/vue'
import {
  ApiError,
  confirmAction,
  download,
  get,
  list,
  requestID,
  showError,
  write,
  type Model,
  type Row,
} from './api'
import { integer, label } from './format'
import { copyCards, skipReasons } from './clipboard'

const emit = defineEmits<{ changed: [] }>()
const router = useRouter()
const dialog = ref(false)
const pending = ref(false)
const preview = ref<Model['CardOperationPreview']>()
const operation = ref<Model['Job']>()
const single = ref<Row>()
const replacement = ref<number>()
const reason = ref('')
const job = ref<Row>()
const progress = ref<HTMLElement>()
const progressError = ref(false)
const failures = ref<Model['Failures']>([])
const showingFailures = ref(false)
let requestKey = ''
let timer: number | undefined
let closed = false
const notes: Record<string, string> = {
  freeze: '冻结会结束在线会话并暂停交付、登录和核销。在线时长停止扣除，自然时间和功能有效期照常计算。',
  unfreeze: '恢复卡密使用资格。已下线的用户需重新登录。',
  void: '原卡将永久失效，保留原提卡扣款及历史记录。',
  replace: '原卡将永久失效，按原权益免费补发新卡，每张新卡独立成批。',
  delete: '有效卡将永久失效，记录移到「已删除」。已到账的充值权益和资金流水保留。',
  export: 'CSV 使用脱敏卡号，导出完成后可在本页下载。',
  copy: '每行一张完整卡密，取出后仍可再次复制。',
}
watch(reason, () => {
  requestKey = requestID()
})
watch(
  () => job.value?.id,
  () => progress.value?.scrollIntoView({ block: 'nearest' }),
  { flush: 'post' }
)

async function open(action: string, selection: Model['CardSelection'], row?: Row) {
  if (pending.value) return
  pending.value = true
  requestKey = requestID()
  reason.value = ''
  single.value = row
  const body = { resource: 'cards', action, ...selection }
  try {
    const result = await write<Model['CardOperationPreview']>('/cards/preview', body)
    operation.value = { ...body, version: result.version }
    preview.value = result
    dialog.value = true
  } catch (error) {
    showError(error)
    if (error instanceof ApiError && error.code === 'SELECTION_CHANGED') emit('changed')
  } finally {
    pending.value = false
  }
}
function close() {
  dialog.value = false
  operation.value = undefined
  preview.value = undefined
  single.value = undefined
}

async function poll(id: number) {
  window.clearTimeout(timer)
  progressError.value = false
  try {
    const rows = await list('jobs', { id })
    if (closed || job.value?.id !== id) return
    job.value = rows.items[0]
    if (job.value?.finished_at) emit('changed')
    else if (job.value) timer = window.setTimeout(() => poll(id), 1100)
  } catch (error) {
    if (closed || job.value?.id !== id) return
    progressError.value = true
    showError(error)
  }
}

async function submit() {
  const op = operation.value
  if (!op || pending.value || !preview.value?.eligible) return
  pending.value = true
  try {
    const row = single.value
    const { resource, action, ...selection } = op
    if (action === 'copy') {
      await copyCards(selection)
      emit('changed')
    } else if (row) {
      const replace = action === 'replace'
      const path = '/cards/' + row.id + '/' + (replace ? 'void' : action)
      const result = await write<Model['VoidResult']>(
        path,
        { reason: reason.value, revision: row.revision, version: op.version, replace: replace || undefined },
        'POST',
        requestKey
      )
      if ('batch_id' in result) replacement.value = result.batch_id
      else ElMessage.success('已' + label(action) + '卡密')
      emit('changed')
    } else {
      const jobRequest = { resource, action, ...selection, reason: reason.value }
      const result = await write<Model['JobID']>('/jobs', jobRequest, 'POST', requestKey)
      job.value = { ...result, action, done: 0, failed: 0 }
      emit('changed')
      poll(result.id)
    }
    close()
  } catch (error) {
    showError(error)
    if (error instanceof ApiError && error.code === 'SELECTION_CHANGED') {
      close()
      emit('changed')
    }
  } finally {
    pending.value = false
  }
}

async function retry() {
  if (!job.value || pending.value) return
  const id = job.value.id
  pending.value = true
  try {
    await confirmAction('仅重试失败的 ' + job.value.failed + ' 张卡密？')
    await write('/jobs/' + id + '/retry')
    await poll(id)
  } catch (error) {
    showError(error)
  } finally {
    pending.value = false
  }
}
async function seeFailures(id: number) {
  failures.value = await get<Model['Failures']>('/jobs/' + id + '/failures')
  showingFailures.value = true
}
function openReplacement() {
  router.push({ path: '/cards', query: { batch_id: replacement.value } })
  replacement.value = undefined
}
async function copyReplacement() {
  if (pending.value || !replacement.value) return
  pending.value = true
  try {
    await copyCards({ all: true, filters: { batch_id: String(replacement.value) } })
    emit('changed')
  } finally {
    pending.value = false
  }
}
onBeforeUnmount(() => {
  closed = true
  window.clearTimeout(timer)
})
defineExpose({ open, pending })
</script>

<template>
  <div v-if="job" ref="progress" class="card-job" role="status">
    <div class="actions">
      <strong>{{ label(job.action) }}任务 #{{ job.id }}</strong>
      <span
        >{{ job.finished_at ? '已完成' : '正在处理' }} · {{ integer(job.done) }} /
        {{ integer(job.total) }}</span
      >
      <span class="positive">成功 {{ integer(job.done - job.failed) }} 张</span>
      <el-button v-if="job.failed" link type="danger" @click="seeFailures(job.id)"
        >失败 {{ job.failed }} 张 · 查看原因</el-button
      >
      <el-button v-if="job.failed && job.finished_at" :disabled="pending" link type="primary" @click="retry"
        >重试失败项</el-button
      >
      <el-button
        v-if="job.finished_at && job.action === 'export' && job.done > job.failed"
        link
        type="primary"
        @click="download('/jobs/' + job.id + '/download')"
        >下载 CSV</el-button
      >
      <el-button
        v-if="job.action === 'replace' && job.done > job.failed"
        link
        type="primary"
        @click="router.push({ path: '/batches', query: { job_id: job.id, app_id: 0 } })"
        >查看补发批次</el-button
      >
      <el-button v-if="progressError" link type="primary" @click="poll(job.id)">重新获取进度</el-button>
      <div class="actions push">
        <router-link class="text-button" to="/jobs">全部任务</router-link>
        <button v-if="job.finished_at" class="icon-btn" aria-label="关闭任务提示" @click="job = undefined">
          <X :size="15" />
        </button>
      </div>
    </div>
    <el-progress
      v-if="!job.finished_at"
      :percentage="Math.round((100 * job.done) / job.total)"
      :show-text="false"
      :stroke-width="4"
    />
  </div>
  <el-dialog
    v-model="dialog"
    align-center
    class="editor-dialog"
    width="480px"
    :title="(single ? '' : '批量') + label(operation?.action || '') + '卡密'"
    :show-close="!pending"
    :close-on-click-modal="false"
    :close-on-press-escape="!pending"
    @closed="close"
  >
    <template v-if="operation && preview">
      <p v-if="single">{{ single.app_name || '平台钱包' }} · {{ single.name }} · •••• {{ single.tail }}</p>
      <p v-else>{{ operation.all ? '全部筛选结果（已扣除取消勾选的记录）' : '已勾选的卡密' }}</p>
      <div class="quote card-impact">
        <div>
          所选卡密 <b>{{ integer(preview.total) }} 张</b>
        </div>
        <div>
          可处理 <b>{{ integer(preview.eligible) }} 张</b>
        </div>
        <div v-if="preview.activated">
          影响已激活登录卡 <b>{{ preview.activated }} 张</b>
        </div>
        <div v-if="['void', 'delete', 'freeze'].includes(operation.action)">
          即将下线 <b class="negative">{{ preview.online }} 人</b>
        </div>
        <p v-if="preview.total > preview.eligible" class="negative">
          跳过 {{ preview.total - preview.eligible }} 张 · {{ skipReasons(preview.skipped) }}
        </p>
      </div>
      <p class="muted">{{ notes[operation.action] }}</p>
      <el-form v-if="preview.eligible && !['copy', 'export'].includes(operation.action)" label-position="top">
        <el-form-item label="操作原因" required>
          <el-input
            v-model.trim="reason"
            type="textarea"
            :disabled="pending"
            :rows="2"
            maxlength="120"
            placeholder="填写原因，便于后续核对"
          />
        </el-form-item>
      </el-form>
    </template>
    <template #footer>
      <el-button :disabled="pending" @click="close">取消</el-button>
      <el-button
        v-if="operation && preview?.eligible"
        :type="['void', 'replace', 'delete'].includes(operation.action) ? 'danger' : 'primary'"
        :disabled="!reason && !['copy', 'export'].includes(operation.action)"
        :loading="pending"
        @click="submit"
      >
        确认{{ label(operation.action) }} {{ preview.eligible }} 张
      </el-button>
    </template>
  </el-dialog>
  <el-dialog
    :model-value="!!replacement"
    title="补发成功"
    width="410px"
    align-center
    @close="replacement = undefined"
  >
    <p>已按原权益生成 1 张新卡，批次 #{{ replacement }}。</p>
    <template #footer>
      <el-button @click="openReplacement">查看本批明细</el-button>
      <el-button type="primary" :loading="pending" @click="copyReplacement">复制卡密</el-button>
    </template>
  </el-dialog>
  <el-dialog v-model="showingFailures" title="失败项目（前 200 条）" width="500px" align-center>
    <el-table :data="failures" max-height="420">
      <el-table-column prop="target_id" label="卡密编号" width="110" />
      <el-table-column prop="error" label="原因" />
    </el-table>
  </el-dialog>
</template>
