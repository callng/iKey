import { createApp, h } from 'vue'
import { createPinia } from 'pinia'
import { createRouter, createWebHistory, RouterView } from 'vue-router'
import { ElConfigProvider, ElLoading } from 'element-plus'
import zhCn from 'element-plus/es/locale/lang/zh-cn'
import 'element-plus/es/components/message/style/css'
import 'element-plus/es/components/message-box/style/css'
import 'element-plus/es/components/loading/style/css'
import '@fontsource-variable/geist'
import './theme.css'
import App from './App.vue'
import { pages } from './nav'
import { showError, useConsole } from './api'

const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/docs/:operation?', name: 'docs', component: () => import('./ApiDocs.vue') },
    {
      path: '/',
      component: App,
      redirect: '/overview',
      children: pages.map((page) => ({
        name: page.key,
        path: page.key,
        component:
          page.key === 'overview'
            ? () => import('./Overview.vue')
            : page.key === 'cards'
              ? () => import('./CardInventory.vue')
              : () => import('./Records.vue'),
      })),
    },
    { path: '/:pathMatch(.*)*', redirect: '/overview' },
  ],
})
// Keep the selected application when following links, including report drill-downs.
router.beforeEach((to, from) => {
  const selected = from.query.app_id
  if (Number(selected) > 0 && to.query.app_id === undefined && useConsole().actor) {
    return { path: to.path, hash: to.hash, query: { ...to.query, app_id: selected } }
  }
})

const app = createApp({ render: () => h(ElConfigProvider, { locale: zhCn }, () => h(RouterView)) })
app.config.errorHandler = (err) => {
  console.error(err)
  showError(err)
}
app.use(createPinia()).use(router).use(ElLoading).mount('#app')
