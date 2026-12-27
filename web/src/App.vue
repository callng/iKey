<script setup lang="ts">
import { computed, ref, watchEffect } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import {
  ArrowRight,
  Menu,
  ArrowUpRight,
  ChevronDown,
  KeyRound,
  LogOut,
  Layers,
  RefreshCw,
  FileCode2,
  ShieldCheck,
} from '@lucide/vue'
import { useConsole, write, showError, type Row } from './api'
import { money } from './format'
import { pages, sections } from './nav'
import Issue from './Issue.vue'

const state = useConsole()
const route = useRoute()
const router = useRouter()
const menu = ref(false)
const credentials = ref({ username: '', password: '' })
const password = ref({ old: '', password: '' })
const pending = ref(false)
const editing = ref(false)
const issuing = ref<{ plan?: Row }>()
const page = computed(() => pages.find((p) => p.key === route.name))
const currentSection = computed(() => sections.find((s) => s.links.some((p) => p.key === route.name)))
const docsLink = computed(() => {
  const selected = state.apps.length === 1 ? state.apps[0] : state.apps.find((app) => app.id === state.app)
  return selected ? '/docs?app=' + encodeURIComponent(selected.code) : '/docs'
})
const groups = computed(() =>
  sections
    .map((s) => ({ ...s, links: s.links.filter((p) => state.can(p.access)) }))
    .filter((s) => s.links.length)
)
state.restore()
watchEffect(() => {
  if (!state.ready || !state.actor || !page.value) return
  if (!state.can(page.value.access)) router.replace('/' + state.first)
  document.title = page.value.name + ' · iKey'
})
async function submit() {
  if (pending.value) return
  pending.value = true
  try {
    await state.identity(credentials.value)
    credentials.value = { username: '', password: '' }
  } catch (error) {
    showError(error)
  } finally {
    pending.value = false
  }
}
async function logout() {
  await write('/logout')
  state.clear()
  router.replace('/overview')
}
function editPassword() {
  password.value = { old: '', password: '' }
  editing.value = true
}
async function changePassword() {
  await write('/password', password.value)
  editing.value = false
  state.clear()
  ElMessage.success('密码已修改，请重新登录')
}
function changeApp(id?: number) {
  router.replace({ path: route.path, query: { app_id: id || 0 } })
}
</script>
<template>
  <div v-if="!state.ready" class="loading" v-loading="true"></div>
  <div v-else-if="!state.actor" class="login-screen">
    <div class="login-art" aria-hidden="true">
      <div class="art-grid"></div>
      <div class="key-plate"><ShieldCheck :size="116" :stroke-width="1.25" /></div>
    </div>
    <main class="login-form">
      <div class="brand">
        <span class="mark"><KeyRound :size="22" /></span>
        iKey
      </div>
      <h1>登录控制台</h1>
      <p>使用管理员或代理账号登录</p>
      <el-form label-position="top" size="large" @submit.prevent="submit">
        <el-form-item label="账号">
          <el-input v-model="credentials.username" placeholder="输入账号" autocomplete="username" autofocus />
        </el-form-item>
        <el-form-item label="密码">
          <el-input
            v-model="credentials.password"
            placeholder="输入密码"
            type="password"
            autocomplete="current-password"
            show-password
          />
        </el-form-item>
        <el-button
          native-type="submit"
          type="primary"
          :loading="pending"
          :disabled="!credentials.username || !credentials.password"
        >
          登录
          <ArrowRight :size="17" />
        </el-button>
      </el-form>
    </main>
  </div>
  <div v-else class="shell">
    <div class="scrim" v-if="menu" @click="menu = false"></div>
    <aside class="sidebar" :class="{ open: menu }">
      <router-link :to="'/' + state.first" class="brand" @click="menu = false">
        <span class="mark"><KeyRound :size="22" /></span>
        iKey
      </router-link>
      <nav>
        <div v-for="section in groups" :key="section.name">
          <h4>{{ section.name }}</h4>
          <router-link
            v-for="link in section.links"
            :key="link.key"
            :to="'/' + link.key"
            @click="menu = false"
          >
            <component :is="link.icon" :size="18" />
            {{ link.name }}
          </router-link>
        </div>
      </nav>
      <a class="doc-link" :href="docsLink" target="_blank" rel="noopener" @click="menu = false">
        <FileCode2 :size="17" />
        客户端接口文档
        <ArrowUpRight :size="15" class="push" />
      </a>
    </aside>
    <div class="workspace">
      <header class="top">
        <button class="icon-btn mobile-nav" aria-label="打开导航" @click="menu = true">
          <Menu :size="21" />
        </button>
        <div class="breadcrumb">
          <span>{{ currentSection?.name }}</span>
          <span>/</span>
          {{ page?.name }}
        </div>
        <el-select
          :model-value="state.app"
          @change="changeApp"
          class="app-picker"
          placeholder="全部应用"
          filterable
          clearable
          :disabled="['agents', 'ledger', 'jobs'].includes(String(route.name))"
        >
          <template #prefix><Layers :size="16" /></template>
          <el-option v-for="app in state.apps" :key="app.id" :label="app.name" :value="app.id" />
        </el-select>
        <button class="icon-btn" title="刷新" aria-label="刷新" @click="state.reload">
          <RefreshCw :size="17" />
        </button>
        <el-dropdown trigger="click">
          <button class="profile">
            <span>{{ state.actor.username.slice(0, 1).toUpperCase() }}</span>
            <b>{{ state.actor.username }}</b>
            <ChevronDown :size="15" />
          </button>
          <template #dropdown>
            <el-dropdown-menu>
              <el-dropdown-item disabled>
                {{ state.admin ? '管理员' : '代理 · ' + money(state.actor.balance) }}
              </el-dropdown-item>
              <el-dropdown-item @click="editPassword">
                <KeyRound :size="15" />
                修改密码
              </el-dropdown-item>
              <el-dropdown-item divided @click="logout">
                <LogOut :size="15" />
                退出登录
              </el-dropdown-item>
            </el-dropdown-menu>
          </template>
        </el-dropdown>
      </header>
      <main class="content">
        <el-alert
          v-if="!state.admin && state.bulletin && page?.key === state.first"
          :key="state.bulletin"
          class="agent-bulletin"
          title="代理公告"
          type="info"
          show-icon
        >
          {{ state.bulletin }}
        </el-alert>
        <router-view :key="String(route.name)" @issue="(plan?: Row) => (issuing = { plan })" />
      </main>
    </div>
    <Issue v-if="issuing" :initial="issuing.plan" @close="issuing = undefined" />
    <el-dialog v-model="editing" title="修改登录密码" width="400px">
      <el-form label-position="top" @submit.prevent="changePassword">
        <el-form-item label="原密码">
          <el-input type="password" v-model="password.old" show-password />
        </el-form-item>
        <el-form-item label="新密码">
          <el-input type="password" v-model="password.password" show-password placeholder="至少 8 字节" />
        </el-form-item>
        <div class="end">
          <el-button @click="editing = false">取消</el-button>
          <el-button type="primary" native-type="submit">保存并重新登录</el-button>
        </div>
      </el-form>
    </el-dialog>
  </div>
</template>
