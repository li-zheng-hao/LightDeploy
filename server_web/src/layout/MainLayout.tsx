import { useState } from "react"
import { NavLink, Outlet, useLocation } from "react-router-dom"
import { ChevronLeft, ChevronRight, Rocket } from "lucide-react"
import { menuGroups } from "@/config/menuConfig"
import { Button } from "@/components/ui/button"
import { Separator } from "@/components/ui/separator"

export default function MainLayout() {
  const [collapsed, setCollapsed] = useState(false)
  const location = useLocation()
  const activeLabel = menuGroups.flatMap((group) => group.items).find((item) => item.path === location.pathname)?.label ?? "LightDeploy"
  return <div className="flex min-h-screen bg-background">
    <aside className={`${collapsed ? "w-[72px]" : "w-60"} relative hidden shrink-0 border-r bg-card transition-[width] duration-200 md:block`}>
      <div className="flex h-16 items-center gap-3 px-4"><div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg bg-primary text-primary-foreground"><Rocket className="h-5 w-5" /></div>{!collapsed && <div><div className="font-semibold">LightDeploy</div><div className="text-[11px] text-muted-foreground">轻量级部署平台</div></div>}</div>
      <Separator />
      <nav className="space-y-5 p-3">{menuGroups.map((group) => <div key={group.label}>{!collapsed && <div className="mb-2 px-3 text-[11px] font-semibold uppercase tracking-wider text-muted-foreground">{group.label}</div>}<div className="space-y-1">{group.items.map((item) => { const Icon = item.icon; return <NavLink key={item.path} to={item.path} title={collapsed ? item.label : undefined} className={({ isActive }) => `flex items-center gap-3 rounded-md px-3 py-2 text-sm transition ${isActive ? "bg-accent font-medium text-accent-foreground" : "text-muted-foreground hover:bg-accent hover:text-accent-foreground"}`}><Icon className="h-4 w-4 shrink-0" />{!collapsed && item.label}</NavLink> })}</div></div>)}</nav>
      <div className="absolute bottom-4 left-3"><Button variant="ghost" size="icon" onClick={() => setCollapsed((value) => !value)} aria-label={collapsed ? "展开菜单" : "收起菜单"}>{collapsed ? <ChevronRight /> : <ChevronLeft />}</Button></div>
    </aside>
    <main className="min-w-0 flex-1"><header className="flex h-16 items-center justify-between border-b bg-card px-5 md:px-8"><div><div className="text-sm font-semibold">{activeLabel}</div><div className="text-xs text-muted-foreground">LightDeploy 轻量级部署平台</div></div><div className="text-xs text-muted-foreground">服务部署与运行管理</div></header><div className="p-4 md:p-8"><Outlet /></div><footer className="border-t px-8 py-5 text-center text-xs text-muted-foreground">LightDeploy © 2025</footer></main>
  </div>
}
