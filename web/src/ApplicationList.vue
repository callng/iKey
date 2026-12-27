<script setup lang="ts">
import { useRoute, useRouter } from 'vue-router'
import { ArrowDownUp, ChevronDown, Rocket, Copy, ArrowUpRight } from '@lucide/vue'
import { dateTime, integer, label, loginNames } from './format'
import { copyText } from './clipboard'
import type { Row } from './api'

defineProps<{ rows: Row[]; loading: boolean }>()
const emit = defineEmits<{ open: [type: string, row?: Row] }>()
const route = useRoute()
const router = useRouter()
function sortBy(field: string) {
  const order = route.query.sort === field && route.query.order === 'asc' ? 'desc' : 'asc'
  router.replace({ path: '/apps', query: { ...route.query, sort: field, order, page: 1 } })
}
function visit(path: string, row: Row) {
  router.push({ path, query: { app_id: row.id } })
}
</script>

<template>
  <div v-loading="loading" class="application-list">
    <div class="application-row application-heading">
      <button @click="sortBy('name')">应用名称 <ArrowDownUp :size="13" /></button>
      <span>运营状态</span>
      <span>登录 / 计费方式</span>
      <span>当前版本 / 最近发布</span>
      <span>在线人数</span>
      <el-dropdown trigger="click" @command="sortBy">
        <button>排序 <ChevronDown :size="14" /></button>
        <template #dropdown>
          <el-dropdown-menu>
            <el-dropdown-item command="created_at">按创建时间</el-dropdown-item>
            <el-dropdown-item command="name">按应用名称</el-dropdown-item>
          </el-dropdown-menu>
        </template>
      </el-dropdown>
    </div>
    <div v-for="row in rows" :key="row.id" class="application-row">
      <div class="app-identity">
        <button :title="row.name" @click="emit('open', 'apps', row)">{{ row.name }}</button>
        <button
          class="app-code"
          :title="'复制应用编号 ' + row.code"
          @click="copyText(row.code, '已复制应用编号')"
        >
          <span>{{ row.code }}</span
          ><Copy :size="13" />
        </button>
      </div>
      <span
        class="tag"
        :class="row.status === 'normal' ? 'success' : row.status === 'free' ? 'primary' : 'danger'"
      >
        {{ label(row.status) }}
      </span>
      <div class="app-mode">
        <b>{{ loginNames[row.login_mode] }}</b>
        <small
          >{{ label(row.billing_mode)
          }}<template v-if="row.billing_mode !== 'points'">
            ·
            {{
              row.time_cards === 'both' ? '自然 / 在线' : row.time_cards === 'online' ? '在线' : '自然'
            }}</template
          ></small
        >
      </div>
      <div class="app-version">
        <button v-if="row.policy.version" :title="row.policy.version" @click="emit('open', 'history', row)">
          {{ row.policy.version }}{{ row.policy.force_update ? ' · 强更' : '' }}
        </button>
        <span v-else class="muted">未发布</span>
        <small v-if="row.release_changed_at">{{ dateTime(row.release_changed_at) }}</small>
      </div>
      <button class="app-online text-button" @click="visit('/sessions', row)">
        {{ integer(row.online) }}<span> 人在线</span>
      </button>
      <div class="app-actions">
        <el-button link type="primary" @click="visit('/cards', row)">卡密管理</el-button>
        <a
          :href="'/docs/login?app=' + encodeURIComponent(row.code)"
          target="_blank"
          rel="noopener"
          class="text-button"
          >调试登录 <ArrowUpRight :size="13"
        /></a>
        <el-button link type="primary" @click="emit('open', 'apps', row)">设置</el-button>
        <el-button link type="primary" @click="emit('open', 'publish', row)">
          <Rocket :size="14" />发布新版
        </el-button>
        <el-button link type="primary" @click="emit('open', 'history', row)">版本历史</el-button>
        <el-dropdown trigger="click" @command="(path: string) => visit(path, row)">
          <button>更多 <ChevronDown :size="13" /></button>
          <template #dropdown>
            <el-dropdown-menu>
              <el-dropdown-item command="/plans">卡类配置</el-dropdown-item>
              <el-dropdown-item command="/users">用户授权</el-dropdown-item>
              <el-dropdown-item command="/sessions">在线会话</el-dropdown-item>
            </el-dropdown-menu>
          </template>
        </el-dropdown>
      </div>
    </div>
    <el-empty v-if="!loading && !rows.length" description="暂无符合条件的应用" :image-size="82" />
  </div>
</template>
