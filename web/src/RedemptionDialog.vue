<script setup lang="ts">
import { computed, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { requestID, showError, useConsole, write, type Model } from './api'
import { benefits, dateTime, integer, timeBalance } from './format'

const props = defineProps<{ account: Model['UserDetail'] }>()
const emit = defineEmits<{ close: []; saved: [] }>()
const state = useConsole()
const appName = computed(() => state.apps.find((app) => app.id === props.account.app_id)?.name)
const path = '/users/' + props.account.id + '/redemptions'
const visible = ref(true)
const busy = ref(false)
const code = ref('')
const card = ref<Model['CardPreview']>()
let key = requestID()

async function submit() {
  if (busy.value || !code.value) return
  busy.value = true
  const request: Model['CardCode'] = { code: code.value }
  try {
    if (!card.value) {
      const result = await write<Model['CardPreview']>(path + '/preview', request)
      if (result.status === 'used') {
        ElMessage.warning('这张充值卡已核销')
        return
      }
      card.value = result
      key = requestID()
      return
    }
    await write<Model['Credit']>(path, request, 'POST', key)
    code.value = ''
    ElMessage.success('充值卡已核销，权益已到账')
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
    :title="card ? '确认核销' : '核销充值卡'"
    width="480px"
    align-center
    class="editor-dialog"
    append-to-body
    :close-on-click-modal="false"
    :show-close="!busy"
    :close-on-press-escape="!busy"
    @closed="emit('close')"
  >
    <div class="section-title">
      <h3>{{ account.username }}</h3>
      <span class="muted">{{ appName }} · 账号 #{{ account.id }}</span>
    </div>
    <el-form v-if="!card" label-position="top" :disabled="busy" @submit.prevent="submit">
      <el-form-item label="用户充值卡密" required>
        <el-input
          v-model.trim="code"
          placeholder="粘贴完整卡密"
          maxlength="100"
          type="password"
          autocomplete="off"
          show-password
          autofocus
        />
      </el-form-item>
    </el-form>
    <template v-else>
      <div class="quote benefits-summary">
        <div>
          <span>{{ card.name }}</span
          ><b>尾号 {{ card.tail }}</b>
        </div>
        <div>
          <span>卡内权益</span><b>{{ benefits(card) }}</b>
        </div>
      </div>
      <template v-if="card.calendar_expires_at || card.remaining_online_seconds || card.points_after">
        <h3>核销后预计余额</h3>
        <div class="quote">
          <div v-if="card.calendar_expires_at">
            <span>自然到期时间</span><b>{{ dateTime(card.calendar_expires_at) }}</b>
          </div>
          <div v-if="card.remaining_online_seconds">
            <span>剩余在线时长</span><b>{{ timeBalance(card.remaining_online_seconds) }}</b>
          </div>
          <div v-if="card.points_after">
            <span>可用点数</span><b>{{ integer(card.points_after) }} 点</b>
          </div>
        </div>
      </template>
    </template>
    <template #footer>
      <el-button v-if="card" :disabled="busy" @click="card = undefined">返回</el-button>
      <el-button v-else :disabled="busy" @click="visible = false">取消</el-button>
      <el-button type="primary" :disabled="!code" :loading="busy" @click="submit">{{
        card ? '确认核销' : '预览权益'
      }}</el-button>
    </template>
  </el-dialog>
</template>
