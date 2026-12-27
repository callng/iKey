export const money = (value: number) =>
  new Intl.NumberFormat('zh-CN', { style: 'currency', currency: 'CNY' }).format(value / 100)
export const dateTime = (value?: string | null) =>
  value ? new Date(value).toLocaleString('sv-SE').slice(0, 16) : '—'
export const integer = (v: number) => v.toLocaleString('zh-CN')
export const units = [
  { name: '天', seconds: 86400 },
  { name: '小时', seconds: 3600 },
  { name: '分钟', seconds: 60 },
  { name: '秒', seconds: 1 },
]
export function duration(seconds: number) {
  if (!seconds) return '0 秒'
  const unit = units.find((u) => seconds % u.seconds === 0)!
  return seconds / unit.seconds + ' ' + unit.name
}
export function timeBalance(seconds: number, calendar = false) {
  if (!seconds) return '0 秒'
  const hundredths = Math.round(Math.abs(seconds) * 100)
  if (!hundredths) return '不足 0.01 秒'
  const days = calendar ? Math.floor(hundredths / 8640000) : 0
  const hours = Math.floor(hundredths / 360000) - days * 24
  const minutes = Math.floor((hundredths % 360000) / 6000)
  const rest = (hundredths % 6000) / 100
  return [days && days + ' 天', hours && hours + ' 小时', minutes && minutes + ' 分', rest && rest + ' 秒']
    .filter(Boolean)
    .join(' ')
}
export function benefits(value: {
  features?: Record<string, number>
  points?: number
  online_seconds?: number
  wallet_value?: number
}) {
  const lines: string[] = []
  const calendar = value.features?.['app.run']
  if (calendar) lines.push('自然时间 ' + duration(calendar))
  if (value.online_seconds) lines.push('在线 ' + timeBalance(value.online_seconds))
  if (value.points) lines.push(integer(value.points) + ' 点')
  if (value.wallet_value) lines.push('代理钱包 ' + money(value.wallet_value))
  for (const [name, seconds] of Object.entries(value.features ?? {})) {
    if (name !== 'app.run') lines.push(name + ' ' + duration(seconds))
  }
  return lines.join(' · ') || '—'
}
export const loginNames: Record<string, string> = {
  card: '仅卡密登录',
  account: '仅账号密码',
  both: '两种任选',
}
export const kinds: Record<string, string> = {
  time: '按时间',
  points: '按点数',
  mixed: '时间＋点数',
  calendar: '自然时间',
  online_time: '在线时长可用',
  points_only: '纯点数授权',
  draft: '草稿',
  current: '当前生效',
  history: '历史版本',
  single: '登录卡',
  recharge: '账号充值卡',
  wallet: '代理充值卡',
  new: '未使用',
  used: '已使用',
  void: '作废',
  copy: '复制',
  delete: '删除',
  replace: '作废并补发',
  normal: '运营中',
  stopped: '已停运',
  free: '免费运营',
  account: '账号',
  ip: 'IP 地址',
  device: '设备',
  long_term: '有效期超过 7 天',
  expiring: '7 天内到期',
  expired: '已到期或未授权',
  online: '在线',
  offline: '离线',
  valid: '授权有效',
  frozen: '已冻结',
  self: '本人',
  direct: '本人及直属',
  tree: '整棵子树',
  deposit: '平台入账',
  transfer_in: '划入',
  transfer_out: '划出',
  opening_bonus: '开户赠金',
  opening_fee: '开户扣款',
  subsidy: '划拨补贴',
  issue: '提卡扣款',
  wallet_card: '卡密充值',
  margin: '进价差额',
  reversal: '冲正',
  freeze: '冻结',
  unfreeze: '解冻',
  kick: '强制下线',
  unbind: '解除绑定',
  export: '导出',
  users: '用户',
  agents: '代理',
  batches: '提卡批次',
  cards: '卡密',
  plans: '卡类',
  redemptions: '激活与核销',
  ledger: '钱包流水',
  audit: '审计日志',
  'batch.reverse': '整单冲正',
  'batch.issue': '生成卡密',
  'batch.download': '下载卡密',
  'card.recharge': '核销充值卡',
  'card.single': '激活登录卡',
  'card.void': '作废卡密',
  'card.copy': '提取卡密',
  'card.freeze': '冻结卡密',
  'card.unfreeze': '解冻卡密',
  'card.delete': '删除卡密',
  'card.replace': '作废并补发',
  'user.create': '开通用户',
  'user.grant': '调整授权',
  'user.revoke': '撤销授权',
  'user.note': '修改备注',
  'user.transfer': '转交用户',
  'user.reset': '重置密码',
  'user.points': '调整点数',
  'user.calendar_time': '调整自然时间',
  'user.online_time': '调整在线时长',
  'user.freeze': '冻结账号',
  'user.unfreeze': '解冻账号',
  'user.kick': '强制下线',
  'user.unbind': '后台解绑',
  'account.register': '注册账号',
  'account.trial': '领取试用',
  'account.unbind': '自助解绑',
  'account.debit': '扣除点数',
  'account.password': '修改用户密码',
  'session.login': '客户端登录',
  'session.kick': '结束会话',
  'agent.save': '配置代理',
  'agent.bulletin': '代理公告',
  'plan.save': '保存卡类',
  'app.save': '保存应用',
  'release.draft': '保存版本草稿',
  'release.publish': '发布新版',
  'release.rollback': '回退版本',
  'wallet.fund': '钱包入账',
  'wallet.reverse': '冲正',
  'wallet.redeem': '代理卡充值',
  'ledger.reconcile': '对账',
  'console.login': '后台登录',
  'console.password': '修改登录密码',
  'deny.add': '加入黑名单',
  'deny.remove': '解除限制',
  'job.create': '创建批量任务',
  'job.retry': '重试任务',
  'job.download': '导出记录',
}
export function label(key: string) {
  return kinds[key] ?? key ?? '—'
}
export function dayRange(days: number): [Date, Date] {
  const today = new Date()
  today.setHours(0, 0, 0, 0)
  const start = new Date(today)
  start.setDate(today.getDate() - days + 1)
  return [start, today]
}
export function localISO(date: Date) {
  const minutes = -date.getTimezoneOffset()
  const wall = new Date(date.getTime() + minutes * 60000)
  const offset = new Date(Math.abs(minutes) * 60000).toISOString().slice(11, 16)
  return wall.toISOString().slice(0, 19) + (minutes >= 0 ? '+' : '-') + offset
}
export function dates(range: Date[] | null) {
  if (!range?.length) return {}
  const end = new Date(range[1])
  end.setDate(end.getDate() + 1)
  return { from: localISO(range[0]), to: localISO(end) }
}
export function restoreDates(from: string, to: string): Date[] | null {
  if (!from || !to) return null
  const end = new Date(to)
  end.setDate(end.getDate() - 1)
  return [new Date(from), end]
}
