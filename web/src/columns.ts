export type Column = {
  key: string
  text: string
  width?: number
  format?: 'time' | 'tag' | 'money' | 'label' | 'flag' | 'number'
  sortable?: boolean
}
const id: Column = { key: 'id', text: '编号', width: 80, sortable: true }
const app: Column = { key: 'app_name', text: '所属应用', width: 135 }
const created: Column = { key: 'created_at', text: '创建时间', width: 165, format: 'time', sortable: true }
const name: Column = { key: 'name', text: '卡类', width: 154 }
const issuer: Column = { key: 'issuer', text: '提卡人', width: 106 }
const kind: Column = { key: 'kind', text: '用途', format: 'label', width: 115 }
const user: Column = { key: 'username', text: '用户', width: 132 }
const note: Column = { key: 'note', text: '备注', width: 130 }
const tail: Column = { key: 'tail', text: '卡密尾号', width: 115 }
const batch: Column = { key: 'batch_id', text: '批次', width: 96 }
const unit: Column = { key: 'unit_price', text: '单价', format: 'money', width: 108 }

export const columns: Record<string, Column[]> = {
  apps: [
    id,
    { key: 'name', text: '应用名称', width: 180, sortable: true },
    { key: 'code', text: '应用编号', width: 155 },
    { key: 'status', text: '状态', format: 'tag' },
    { key: 'version', text: '版本' },
    { key: 'heartbeat', text: '心跳间隔' },
    { key: 'sessions', text: '并发上限' },
    created,
  ],
  users: [
    id,
    user,
    app,
    { key: 'state', text: '状态', format: 'flag' },
    { key: 'kind', text: '类型', format: 'label', width: 94 },
    { key: 'expires_at', text: '到期时间', format: 'time', width: 165, sortable: true },
    { key: 'points', text: '点数', sortable: true, format: 'number' },
    { key: 'owner', text: '服务代理' },
    note,
    { ...created, text: '注册时间' },
  ],
  sessions: [
    id,
    user,
    app,
    { key: 'device', text: '设备标识', width: 155 },
    { key: 'ip', text: 'IP 地址', width: 134 },
    { key: 'version', text: '版本' },
    { ...created, text: '登录时间' },
    { key: 'last_seen', text: '最近心跳', width: 164, format: 'time', sortable: true },
    { key: 'valid_until', text: '会话截止', width: 165, format: 'time' },
  ],
  plans: [
    id,
    name,
    app,
    kind,
    { key: 'enabled', text: '状态', format: 'flag' },
    { key: 'price', text: '标价 / 面额', format: 'money', width: 136, sortable: true },
    { key: 'cost', text: '进价', format: 'money' },
    { key: 'benefits', text: '授权内容', width: 175 },
    { key: 'points', text: '点数', format: 'number' },
    { key: 'prefix', text: '前缀' },
  ],
  cards: [
    id,
    tail,
    { key: 'status', text: '使用状态', format: 'tag' },
    name,
    app,
    kind,
    batch,
    issuer,
    { key: 'used_at', text: '核销时间', width: 164, format: 'time' },
    created,
  ],
  batches: [
    { ...id, text: '批次' },
    name,
    kind,
    issuer,
    app,
    { key: 'quantity', text: '张数', format: 'number', width: 78 },
    { key: 'used', text: '核销', format: 'number', width: 74 },
    { key: 'void_count', text: '作废', format: 'number', width: 74 },
    unit,
    { key: 'total', text: '扣款', format: 'money', sortable: true, width: 114 },
    created,
    note,
  ],
  redemptions: [
    { ...created, key: 'used_at', text: '核销时间', sortable: false },
    name,
    kind,
    tail,
    batch,
    issuer,
    app,
    { key: 'recipient', text: '使用人' },
    unit,
  ],
  agents: [
    id,
    { ...user, text: '代理账号' },
    { key: 'parent_name', text: '上级' },
    { key: 'disabled', text: '状态', format: 'flag' },
    { key: 'rate_bp', text: '提卡费率' },
    { key: 'balance', text: '余额', format: 'money', width: 135, sortable: true },
    { key: 'scope', text: '数据范围', format: 'label', width: 135 },
    note,
    created,
  ],
  ledger: [
    id,
    { key: 'ref', text: '交易编号', width: 202 },
    { ...user, text: '代理' },
    { key: 'kind', text: '类型', format: 'label' },
    { key: 'amount', text: '变动金额', format: 'money', width: 130, sortable: true },
    { key: 'balance', text: '交易后余额', format: 'money', width: 135 },
    { key: 'reason', text: '说明', width: 154 },
    { ...created, text: '入账时间' },
  ],
  denylist: [
    id,
    app,
    { key: 'kind', text: '限制类型', format: 'label' },
    { key: 'value', text: '限制值', width: 180 },
    { key: 'reason', text: '原因', width: 180 },
    { key: 'expires_at', text: '到期时间', format: 'time', width: 164 },
    created,
  ],
  audit: [
    { ...created, text: '时间' },
    { key: 'username', text: '操作员', width: 122 },
    { key: 'action', text: '操作', format: 'label', width: 142 },
    { key: 'result', text: '结果', width: 120 },
    { key: 'target', text: '目标', width: 108 },
    { key: 'details', text: '操作详情', width: 245 },
    { key: 'ip', text: 'IP 地址', width: 146 },
    { key: 'request_id', text: '请求编号', width: 175 },
  ],
  jobs: [
    id,
    { key: 'resource', text: '处理对象', format: 'label' },
    { key: 'action', text: '操作', format: 'label' },
    { key: 'progress', text: '任务进度', width: 165 },
    { key: 'success', text: '成功', format: 'number' },
    { key: 'failed', text: '失败', format: 'number' },
    created,
    { key: 'finished_at', text: '完成时间', format: 'time', width: 165 },
  ],
}
export const options: Record<string, string[]> = {
  apps: ['normal', 'free', 'stopped'],
  users: ['valid', 'expiring', 'expired', 'online', 'offline', 'frozen', 'long_term'],
  cards: ['new', 'used', 'void'],
  plans: ['single', 'recharge', 'wallet'],
  batches: ['single', 'recharge', 'wallet'],
  redemptions: ['single', 'recharge', 'wallet'],
  denylist: ['device', 'ip'],
  ledger: [
    'deposit',
    'transfer_in',
    'transfer_out',
    'issue',
    'wallet_card',
    'margin',
    'subsidy',
    'opening_fee',
    'opening_bonus',
    'reversal',
  ],
}
export const primary: Record<string, string> = {
  apps: '创建应用',
  users: '开通用户',
  plans: '创建卡类',
  agents: '开通代理',
  denylist: '加入黑名单',
}
export const searchHints: Record<string, string> = {
  apps: '应用名或编号',
  users: '账号或备注',
  cards: '卡密尾号、卡类、提卡人',
  plans: '卡类名称',
  batches: '卡类、提卡人、备注',
  redemptions: '卡密尾号、卡类、提卡人',
  agents: '代理账号或备注',
  ledger: '交易编号、代理、说明',
  audit: '操作、目标、请求编号',
  sessions: '账号、设备或 IP',
  denylist: '限制值或原因',
  jobs: '任务类型',
}
