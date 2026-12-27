import {
  LayoutDashboard,
  Boxes,
  UsersRound,
  MonitorDot,
  Tickets,
  Layers,
  PackageCheck,
  ScanLine,
  Network,
  Wallet,
  ShieldBan,
  ListChecks,
  FileClock,
} from '@lucide/vue'

export const sections = [
  {
    name: '工作台',
    links: [
      { key: 'overview', name: '运营概览', icon: LayoutDashboard, access: 'reports' },
      { key: 'apps', name: '应用管理', icon: Boxes, access: 'admin' },
      { key: 'users', name: '用户授权', icon: UsersRound, access: 'users' },
      { key: 'sessions', name: '在线会话', icon: MonitorDot, access: 'users' },
    ],
  },
  {
    name: '卡密与渠道',
    links: [
      { key: 'plans', name: '卡类配置', icon: Layers, access: 'issue' },
      { key: 'cards', name: '卡密管理', icon: Tickets, access: 'card_access' },
      { key: 'batches', name: '提卡批次', icon: PackageCheck, access: 'issue' },
      { key: 'redemptions', name: '激活与核销', icon: ScanLine, access: 'issue' },
      { key: 'agents', name: '代理管理', icon: Network, access: 'agents' },
      { key: 'ledger', name: '钱包流水', icon: Wallet, access: 'login' },
    ],
  },
  {
    name: '系统',
    links: [
      { key: 'denylist', name: '黑名单', icon: ShieldBan, access: 'admin' },
      { key: 'jobs', name: '批量任务', icon: ListChecks, access: 'login' },
      { key: 'audit', name: '审计日志', icon: FileClock, access: 'audit' },
    ],
  },
]
export const pages = sections.flatMap((s) => s.links)
