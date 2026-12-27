<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { ArrowRight, ArrowUpRight, History, Plus, Rocket } from '@lucide/vue'
import { get, requestID, showError, write, type Model, type Row } from './api'
import { dateTime, label } from './format'

const props = defineProps<{ app: Row; history: boolean }>()
const emit = defineEmits<{ close: []; saved: [] }>()
const path = '/apps/' + props.app.id + '/releases'
const visible = ref(true)
const busy = ref(false)
const step = ref<'history' | 'edit' | 'preview'>(props.history ? 'history' : 'edit')
const records = ref<Model['Releases']>([])
const draft = ref<Model['ReleaseRecord']>()
const preview = ref<Model['ReleasePreview']>()
const rollback = ref<number>()
const current = ref<string>(props.app.policy.version)
const form = reactive<Model['ReleaseInfo']>({
  version: current.value ? '' : '1.0.0',
  update_url: '',
  force_update: false,
  release_notes: '',
})
let key = requestID()
watch(form, () => (key = requestID()))
const title = computed(() => {
  if (step.value === 'history') return '版本历史'
  if (step.value === 'preview') return rollback.value ? '预览回退' : '预览发布'
  return draft.value ? '编辑草稿' : '发布新版'
})

async function loadHistory() {
  busy.value = true
  try {
    records.value = await get<Model['Releases']>(path)
    current.value = records.value.find((v) => v.status === 'current')?.version ?? ''
    step.value = 'history'
  } catch (err) {
    showError(err)
  } finally {
    busy.value = false
  }
}
if (props.history) loadHistory()

function edit(item?: Model['ReleaseRecord']) {
  draft.value = item
  form.version = item?.version ?? (current.value ? '' : '1.0.0')
  form.update_url = item?.update_url ?? ''
  form.force_update = item?.force_update ?? false
  form.release_notes = item?.release_notes ?? ''
  key = requestID()
  step.value = 'edit'
}

function input() {
  return { ...form, draft_id: draft.value?.id, revision: draft.value?.revision }
}
async function saveDraft() {
  if (busy.value) return
  busy.value = true
  try {
    const url = draft.value ? path + '/' + draft.value.id : path
    await write(url, input(), draft.value ? 'PUT' : 'POST', key)
    ElMessage.success('已保存版本草稿')
    await loadHistory()
  } catch (e) {
    showError(e)
  } finally {
    busy.value = false
  }
}

async function review(rollbackID?: number) {
  if (busy.value) return
  busy.value = true
  try {
    preview.value = await write<Model['ReleasePreview']>(
      path + '/preview',
      rollbackID ? { rollback_id: rollbackID } : input()
    )
    rollback.value = rollbackID
    key = requestID()
    step.value = 'preview'
  } catch (e) {
    showError(e)
  } finally {
    busy.value = false
  }
}

async function publish() {
  if (busy.value || !preview.value) return
  busy.value = true
  try {
    const url = rollback.value ? path + '/' + rollback.value + '/rollback' : path + '/publish'
    const body = rollback.value ? {} : input()
    await write(url, { ...body, current_id: preview.value.current_id }, 'POST', key)
    ElMessage.success((rollback.value ? '已回退至 ' : '已发布 ') + preview.value.release.version)
    emit('saved')
    visible.value = false
  } catch (e) {
    showError(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <el-dialog
    v-model="visible"
    :title="title + ' · ' + app.name"
    class="editor-dialog"
    width="760px"
    align-center
    :close-on-click-modal="false"
    :close-on-press-escape="!busy"
    :show-close="!busy"
    @closed="emit('close')"
  >
    <div v-if="step === 'history'" v-loading="busy" class="release-list">
      <el-empty v-if="!busy && !records.length" description="还没有发布记录" :image-size="84" />
      <article v-for="item in records" :key="item.id">
        <div class="actions">
          <h2>{{ item.version }}</h2>
          <span
            class="tag"
            :class="item.status === 'current' ? 'success' : item.status === 'draft' ? 'primary' : 'info'"
          >
            {{ label(item.status) }}
          </span>
          <span :class="item.force_update ? 'negative' : 'muted'">{{
            item.force_update ? '强制更新' : '提醒更新'
          }}</span>
          <el-button v-if="item.status === 'draft'" class="push" link type="primary" @click="edit(item)"
            >编辑草稿</el-button
          >
          <el-button
            v-else-if="item.status === 'history'"
            class="push"
            link
            type="primary"
            @click="review(item.id)"
          >
            <History :size="15" />回退到此版
          </el-button>
        </div>
        <p class="muted">{{ item.author }} · {{ dateTime(item.published_at || item.updated_at) }}</p>
        <p v-if="item.release_notes" class="release-notes">{{ item.release_notes }}</p>
        <a
          v-if="item.update_url"
          :href="item.update_url"
          target="_blank"
          rel="noopener noreferrer"
          class="release-link"
        >
          {{ item.update_url }} <ArrowUpRight :size="14" />
        </a>
      </article>
    </div>
    <el-form v-else-if="step === 'edit'" label-position="top" :disabled="busy" @submit.prevent="review()">
      <div class="columns">
        <el-form-item label="版本号" required>
          <el-input v-model.trim="form.version" placeholder="如 1.2.0" maxlength="79" autofocus />
          <span class="muted">{{ current ? '当前版本 ' + current : '首次发布' }}</span>
        </el-form-item>
        <el-form-item label="更新方式">
          <el-radio-group v-model="form.force_update">
            <el-radio-button :value="false" label="提醒更新" />
            <el-radio-button :value="true" label="强制更新" />
          </el-radio-group>
        </el-form-item>
      </div>
      <el-form-item label="下载地址" required>
        <el-input v-model.trim="form.update_url" placeholder="https://..." maxlength="4096" />
      </el-form-item>
      <el-form-item label="更新说明" required>
        <el-input
          v-model="form.release_notes"
          type="textarea"
          :rows="6"
          placeholder="告诉用户这一版有哪些改进"
        />
      </el-form-item>
      <el-alert
        v-if="form.force_update"
        type="warning"
        :closable="false"
        show-icon
        title="低版本客户端将在登录或下次心跳时收到强制更新提示，更新后才能继续使用。"
      />
    </el-form>
    <div v-else-if="preview">
      <div class="release-transition">
        <span>{{ preview.current_version || '首次发布' }}</span>
        <ArrowRight :size="18" />
        <strong>{{ preview.release.version }}</strong>
      </div>
      <div class="release-preview">
        <div class="actions">
          <h2>{{ app.name }} {{ preview.release.version }}</h2>
          <span class="tag" :class="preview.release.force_update ? 'danger' : 'primary'">
            {{ preview.release.force_update ? '强制更新' : '提醒更新' }}
          </span>
        </div>
        <p class="release-notes">{{ preview.release.release_notes || '历史版本未填写说明' }}</p>
        <a
          v-if="preview.release.update_url"
          :href="preview.release.update_url"
          target="_blank"
          rel="noopener noreferrer"
          class="release-link"
        >
          {{ preview.release.update_url }} <ArrowUpRight :size="15" />
        </a>
      </div>
      <p class="rule-note">
        目前有 <strong>{{ preview.affected_users }}</strong> 名在线用户使用更低的版本。
        {{ preview.release.force_update ? '下次心跳将要求这些用户更新。' : '用户收到提醒后可以继续使用。' }}
      </p>
    </div>
    <template #footer>
      <div class="actions">
        <template v-if="step === 'edit'">
          <el-button link :disabled="busy" @click="loadHistory"><History :size="16" />版本历史</el-button>
          <el-button class="push" :disabled="busy || !form.version" @click="saveDraft">保存草稿</el-button>
          <el-button type="primary" :loading="busy" @click="review()"
            >预览发布 <ArrowRight :size="16"
          /></el-button>
        </template>
        <template v-else-if="step === 'history'">
          <el-button class="push" :disabled="busy" @click="visible = false">关闭</el-button>
          <el-button type="primary" :disabled="busy" @click="edit()"><Plus :size="16" />发布新版</el-button>
        </template>
        <template v-else>
          <el-button class="push" :disabled="busy" @click="step = rollback ? 'history' : 'edit'"
            >返回</el-button
          >
          <el-button type="primary" :loading="busy" @click="publish">
            <Rocket :size="16" />{{ rollback ? '确认回退' : '确认发布' }}
          </el-button>
        </template>
      </div>
    </template>
  </el-dialog>
</template>
