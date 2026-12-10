import { Activity, Bot, Boxes, Clock3, FileText, Gauge, Info, Server, Settings2 } from "lucide-react"

export const menuGroups = [
  { label: "工作台", items: [{ path: "/", label: "仪表盘", icon: Gauge }] },
  { label: "部署管理", items: [
    { path: "/service-config", label: "服务配置", icon: Boxes },
    { path: "/deploy", label: "部署列表", icon: Server },
    { path: "/history", label: "部署历史", icon: Clock3 },
    { path: "/agent-update", label: "代理管理", icon: Bot },
    { path: "/server-management", label: "服务器管理", icon: Activity },
  ] },
  { label: "系统", items: [{ path: "/about", label: "关于", icon: Info }, { path: "/docs", label: "文档中心", icon: FileText }] },
]

export const menuIcon = Settings2
